package orchestration

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// Kept in the existing run transaction so a lost HTTP response can be
// retried and a reconnecting desktop sees the same state. A worker gets
// only its own messages and a small directory, never the run snapshot.
const maxUpdates = 32

type peer struct {
	ID     string              `json:"id"`
	Name   string              `json:"name"`
	Status protocol.TaskStatus `json:"status"`
}

// A checkpoint should not send the agent's own text back into its context.
type updateReceipt struct {
	Seq   int64                `json:"seq"`
	To    string               `json:"to"`
	State protocol.UpdateState `json:"state"`
}

type inbox struct {
	Peers   []peer                  `json:"peers"`
	Updates []protocol.WorkerUpdate `json:"updates"`
	Sent    []updateReceipt         `json:"sent"`
}

func canReceive(t *protocol.RunTask) bool {
	if t == nil || (t.Mode != "auto" && t.Mode != "manual") {
		return false
	}
	switch t.Status {
	case "blocked", "ready", "preparing", "launching", "running", "waiting_input", "resume_ready":
		return true
	}
	return false
}

func pendingUpdate(u protocol.WorkerUpdate) bool {
	return u.State == "sent" || u.State == "fetched"
}

// No acknowledgements on behalf of exited processes. A late message is
// visible as expired, and cannot silently become input for a retry.
func expireUpdates(r *protocol.Run) {
	for i, u := range r.Updates {
		if !pendingUpdate(u) {
			continue
		}
		from := task(r, u.From)
		if r.Status == "cancelled" || !canReceive(task(r, u.To)) || from == nil || from.Status == "failed" || from.Status == "unknown" {
			r.Updates[i].State = "expired"
		}
	}
}

func (m *Manager) collaborate(ctx context.Context, token string, g *grant, p protocol.WorkerRequest) (string, *protocol.Error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j := g.job
	r := m.runs[j.run.ID]
	if m.grants[token] != g || ctx.Err() != nil || j.ctx.Err() != nil || r == nil || r.Status == "cancelled" {
		return "", conflict("attempt ended")
	}
	self := j.task.ID
	t := task(r, self)
	if t == nil || t.Status != "running" || t.Attempt == nil || t.Attempt.ID != j.task.Attempt.ID {
		return "", conflict("not an active worker")
	}
	ev := protocol.RunEvent{Kind: "worker." + p.Kind, TaskID: self}
	switch p.Kind {
	case "share":
		if p.Seq != 0 || p.To == self || !canReceive(task(r, p.To)) {
			return "", invalid("choose another available worker in this run")
		}
		switch p.Topic {
		case protocol.TopicInterface, protocol.TopicChange, protocol.TopicDecision, protocol.TopicResult, protocol.TopicBlocker:
		default:
			return "", invalid("expected interface, change, decision, result or blocker")
		}
		message := strings.TrimSpace(p.Message)
		if message == "" || jsonSize(message) > 512 || strings.IndexFunc(message, unicode.IsControl) >= 0 {
			return "", invalid("send one line of up to 512 JSON-encoded bytes")
		}
		// Deduplicate retries of the latest fact, but allow A -> B -> A.
		for i := len(r.Updates) - 1; i >= 0; i-- {
			u := r.Updates[i]
			if u.From == self && u.To == p.To && u.Topic == p.Topic {
				if u.Message == message && u.State != "expired" {
					return strconv.FormatInt(u.Seq, 10), nil
				}
				break
			}
		}
		next := copyRun(r)
		if len(next.Updates) >= maxUpdates {
			i := slices.IndexFunc(next.Updates, func(u protocol.WorkerUpdate) bool { return !pendingUpdate(u) })
			if i < 0 {
				return "", conflict("too many outstanding updates")
			}
			next.Updates = slices.Delete(next.Updates, i, i+1)
		}
		u := protocol.WorkerUpdate{Seq: r.Seq + 1, From: self, To: p.To, Topic: p.Topic, Message: message, State: "sent"}
		next.Updates = append(next.Updates, u)
		ev.Message = fmt.Sprintf("%s [%s] %s", u.To, u.Topic, u.Message)
		if err := m.commit(next, ev, command{}); err != nil {
			return "", problem(err)
		}
		return strconv.FormatInt(u.Seq, 10), nil
	case "inbox":
		if p.To != "" || p.Topic != "" || p.Seq != 0 || p.Message != "" {
			return "", invalid("inbox takes no arguments")
		}
		box := inbox{Peers: []peer{}, Updates: []protocol.WorkerUpdate{}, Sent: []updateReceipt{}}
		for i := range r.Tasks {
			other := &r.Tasks[i]
			if other.ID != self && canReceive(other) {
				box.Peers = append(box.Peers, peer{other.ID, other.Name, other.Status})
			}
		}
		// Empty and repeated checks don't write, wake the scheduler or
		// change the run version. An interrupted read is replayable.
		var next *protocol.Run
		for i, u := range r.Updates {
			if u.From == self {
				box.Sent = append(box.Sent, updateReceipt{Seq: u.Seq, To: u.To, State: u.State})
			}
			if u.To != self || !pendingUpdate(u) {
				continue
			}
			if u.State == "sent" {
				if next == nil {
					next = copyRun(r)
				}
				u.State = "fetched"
				next.Updates[i] = u
			}
			box.Updates = append(box.Updates, u)
		}
		if next != nil {
			if err := m.commit(next, ev, command{}); err != nil {
				return "", problem(err)
			}
		}
		return string(encode(box)), nil
	case "ack":
		if p.To != "" || p.Topic != "" || p.Seq < 1 || (p.Message != "applied" && p.Message != "skipped") {
			return "", invalid("expected ack SEQ applied|skipped")
		}
		for i, u := range r.Updates {
			if u.To != self || u.Seq != p.Seq {
				continue
			}
			if u.State == protocol.UpdateState(p.Message) {
				return "ok", nil
			}
			if u.State != "fetched" {
				break
			}
			next := copyRun(r)
			next.Updates[i].State = protocol.UpdateState(p.Message)
			ev.Message = fmt.Sprintf("%d %s", p.Seq, p.Message)
			if err := m.commit(next, ev, command{}); err != nil {
				return "", problem(err)
			}
			return "ok", nil
		}
		return "", conflict("no such fetched update for this worker")
	}
	return "", invalid("unsupported worker action")
}
