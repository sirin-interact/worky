package orchestration

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/sirin-interact/worky/daemon/internal/project"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// Command deduplicates before checking versions or inspecting Git. Two
// callers can do preflight concurrently, so recheck the receipt at commit.
func (m *Manager) Command(method, client string, p protocol.RunCommand) (protocol.RunReceipt, *protocol.Error) {
	return m.command(method, client, p, nil)
}

func (m *Manager) command(method, client string, p protocol.RunCommand, reply chan string) (protocol.RunReceipt, *protocol.Error) {
	var zero protocol.RunReceipt
	if p.StoreID != m.StoreID() || p.CommandID == "" || len(p.CommandID) > 128 {
		return zero, invalid("matching storeId and commandId required")
	}
	c := command{p.CommandID, fmt.Sprintf("%x", sha256.Sum256(append([]byte(method+"\x00"), encode(p)...)))}
	m.mu.Lock()
	old, err := m.store.receipt(c)
	current := m.runs[p.RunID]
	m.mu.Unlock()
	if !errors.Is(err, sql.ErrNoRows) {
		return old, problem(err)
	}

	if (p.Tasks != nil || p.JoinInto != "") && method != protocol.MethodRunExtend {
		return zero, invalid("unexpected tasks")
	}
	var created, extended *protocol.Run
	var head string
	var changes []string
	var prep *protocol.Error
	switch method {
	case protocol.MethodRunExtend:
		// PATH lookup and graph validation can be slow. Only the version we
		// checked is eligible for the atomic append under mu below.
		if current != nil {
			extended = copyRun(current)
			prep = extend(extended, p, m.capacity)
		}
	case protocol.MethodRunCreate:
		created, prep = m.preparePlan(p.Plan)
		m.resources.RLock()
		defer m.resources.RUnlock()
	case protocol.MethodAttemptReport:
		if current != nil {
			if t := task(current, p.TaskID); matches(t, p) && canReport(t) {
				a := t.Attempt
				head, changes, err = worktree(current, a).Collect(m.ctx, a.InputSHA, "", a.Parents, t.Outputs)
				if err == nil {
					err = checkScope(t, changes)
				}
				if err != nil {
					prep = conflict("%v", err)
				}
			}
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if old, err := m.store.receipt(c); !errors.Is(err, sql.ErrNoRows) {
		return old, problem(err)
	}
	if m.fault != nil {
		return zero, problem(m.fault)
	}
	if m.ctx.Err() != nil {
		return zero, protocol.Errorf(protocol.ErrBusy, "daemon shutting down")
	}
	if prep != nil {
		return zero, prep
	}
	if jsonSize(p.Message) > 1024 || jsonSize(p.Choice) > 1024 {
		return zero, invalid("message exceeds 1024 JSON-encoded bytes")
	}

	ev := protocol.RunEvent{Kind: method, ClientID: client}
	r := created
	if r != nil {
		if m.repo(r.ProjectID) != r.ProjectPath {
			return zero, conflict("project removed while creating plan")
		}
	} else {
		if p.Plan != nil {
			return zero, invalid("unexpected plan")
		}
		prev := m.runs[p.RunID]
		if prev == nil {
			return zero, protocol.Errorf(protocol.ErrNotFound, "no open run %q", p.RunID)
		}
		r = copyRun(prev)
		switch method {
		case protocol.MethodRunExtend:
			if extended == nil || r.Seq != p.ExpectedSeq {
				return zero, conflict("run has changed; reload before extending")
			}
			r = extended
		case protocol.MethodRunStart, protocol.MethodRunCancel, protocol.MethodRunRelease:
			if p.ExpectedSeq != r.Seq {
				return zero, conflict("run has changed; reload before continuing")
			}
			if perr := runAction(r, method); perr != nil {
				return zero, perr
			}
		default:
			t := task(r, p.TaskID)
			if !matches(t, p) || r.Status == "draft" {
				return zero, conflict("stale or missing attempt")
			}
			if method == protocol.MethodAttemptResolveUnknown && t.Status == "unknown" {
				// The daemon may have timed out waiting for a process that
				// it still owns. A client cannot overrule that live handle.
				a := t.Attempt
				key := a.SessionID
				if a.VerifySessionID != "" {
					key = a.VerifySessionID
				}
				if s, ok := m.sessions.Get(key); ok {
					select {
					case <-s.Done():
					default:
						return zero, conflict("the managed process has not exited")
					}
				}
			}
			ev.TaskID = t.ID
			if perr := taskAction(r, t, &ev, p, head, changes); perr != nil {
				return zero, perr
			}
			// A question registered outside the process has no waiting
			// helper. Never imply that resolving it writes to the terminal.
			if method == protocol.MethodAttemptAsk && reply == nil {
				t.Attempt.Decision.Manual = true
			}
			// Persist the answer now, but only unblock the worker when both
			// limits permit. Never interrupt work already using its old slot.
			if method == protocol.MethodDecisionResolve && task(prev, p.TaskID).Status == "waiting_input" && !m.hasRoom(prev) {
				t.Status = "resume_ready"
			}
		}
	}
	if err := m.commit(r, ev, c); err != nil {
		return zero, problem(err)
	}
	// Install and complete waiters in commit order. A second question can
	// replace the decision in the snapshot before the first caller wakes.
	if method == protocol.MethodAttemptAsk {
		delete(m.unheard, p.AttemptID) // the answer to another question
		if reply != nil {
			m.answers[p.AttemptID] = reply
		}
	}
	if method == protocol.MethodDecisionResolve {
		m.deliverAnswer(task(r, p.TaskID))
	}
	if method == protocol.MethodRunCancel {
		for _, t := range r.Tasks {
			if t.Attempt != nil {
				if stop := m.active[t.Attempt.ID]; stop != nil {
					stop()
				}
			}
		}
	}
	return protocol.RunReceipt{RunID: r.ID, Seq: r.Seq}, nil
}

func (m *Manager) repo(key string) string {
	for _, p := range m.projects.List() {
		if p.ID == key {
			return p.Path
		}
	}
	return ""
}

func (m *Manager) preparePlan(p *protocol.RunPlan) (*protocol.Run, *protocol.Error) {
	if err := validate(p, m.capacity); err != nil {
		return nil, err
	}
	repo := m.repo(p.ProjectID)
	if repo == "" {
		return nil, protocol.Errorf(protocol.ErrNotFound, "project not found")
	}
	if jsonSize(repo) > 2048 {
		return nil, invalid("project path too long")
	}
	plan := *p
	if plan.Base == "" {
		plan.Base = "HEAD"
	}
	sha, err := project.ResolveCommit(m.ctx, repo, plan.Base)
	if err != nil {
		return nil, protocol.Errorf(protocol.ErrGitFailed, "resolve base: %v", err)
	}
	return newRun(&plan, repo, sha), nil
}

func runAction(r *protocol.Run, method string) *protocol.Error {
	switch method {
	case protocol.MethodRunStart:
		if r.Status != "draft" {
			return conflict("only drafts can start")
		}
		r.Status = "running"
	case protocol.MethodRunCancel:
		if r.Status == "cancelled" || r.Status == "succeeded" {
			return conflict("already finished")
		}
		r.Status = "cancelled"
		for i := range r.Tasks {
			t := &r.Tasks[i]
			switch t.Status {
			case "passed", "failed", "unknown":
			default:
				if inFlight(t.Status) {
					t.Status = "stopping"
				} else {
					t.Status = "cancelled"
					if t.Attempt != nil {
						t.Attempt.FinishedAt = stamp()
					}
				}
			}
		}
	case protocol.MethodRunRelease:
		if !slices.Contains([]protocol.RunStatus{"succeeded", "failed", "cancelled"}, r.Status) {
			return conflict("finish or cancel before release")
		}
		for _, t := range r.Tasks {
			if inFlight(t.Status) {
				return conflict("resolve all running or unknown attempts first")
			}
		}
		r.Released = true
	}
	return nil
}

func matches(t *protocol.RunTask, p protocol.RunCommand) bool {
	return t != nil && t.Attempt != nil && t.Attempt.ID == p.AttemptID && t.Attempt.Generation == p.Generation
}
func canReport(t *protocol.RunTask) bool {
	return t.Status == "conflict" || t.Mode == "manual" && (t.Status == "running" || t.Status == "awaiting_report")
}

func taskAction(r *protocol.Run, t *protocol.RunTask, ev *protocol.RunEvent, p protocol.RunCommand, head string, changes []string) *protocol.Error {
	a := t.Attempt
	if ev.Kind == protocol.MethodAttemptResolveUnknown {
		if t.Status != "unknown" || strings.TrimSpace(p.Message) == "" {
			return conflict("record evidence of termination for an unknown attempt")
		}
		t.Status = "failed"
		if r.Status == "cancelled" {
			t.Status = "cancelled"
		}
		t.Reason, ev.Message, a.FinishedAt = p.Message, p.Message, stamp()
		return nil
	}
	if r.Status == "cancelled" {
		return conflict("run cancelled")
	}
	switch ev.Kind {
	case "worker.note":
		if t.Status != "running" {
			return conflict("worker no longer running")
		}
		a.Summary, ev.Message = p.Message, p.Message
	case protocol.MethodTaskRetry:
		if t.Status != "failed" {
			return conflict("only a failed task can retry")
		}
		// Leave the history in run.events. Receipts belong to the old
		// attempt and must not suppress new messages on the retry.
		r.Updates = slices.DeleteFunc(r.Updates, func(u protocol.WorkerUpdate) bool {
			return u.From == t.ID || u.To == t.ID
		})
		t.Status, t.Reason = "ready", ""
		// The tasks that were held for the same agent go on as well.
		r.Limited = slices.DeleteFunc(slices.Clone(r.Limited), func(a protocol.Agent) bool { return a == agentOf(t) })
	case protocol.MethodAttemptReport:
		if !canReport(t) || head == "" || pendingQuestion(t) {
			return conflict("task cannot accept a report")
		}
		recordOutput(a, head, changes)
		if p.Message != "" {
			a.Summary = p.Message
		}
		ev.Message = a.Summary
		if t.Status == "running" {
			t.Status = "reported"
		} else {
			t.Status = "verify_ready"
		}
		t.Reason = ""
	case protocol.MethodAttemptAsk, "worker.ask":
		if pendingQuestion(t) {
			return conflict("question %s is still open", a.Decision.ID)
		}
		if t.Status != "running" || strings.TrimSpace(p.Message) == "" {
			return conflict("a running worker and question are required")
		}
		if ev.Kind == "worker.ask" {
			a.Decision = &protocol.Decision{ID: p.DecisionID, Question: p.Message, Async: true}
		} else {
			t.Status = "waiting_input"
			a.Decision = &protocol.Decision{ID: id("d_"), Question: p.Message}
		}
		ev.Message = p.Message
	case protocol.MethodDecisionResolve:
		d := a.Decision
		if d == nil || d.ID != p.DecisionID || d.Answer != "" || d.ArtifactID != p.ArtifactID || strings.TrimSpace(p.Choice) == "" {
			return conflict("stale or answered decision")
		}
		switch t.Status {
		case "running":
			if !d.Async {
				return conflict("decision no longer pending")
			}
			// The worker still owns its slot. It can read the answer on demand.
		case "waiting_input":
			// An arbitrary PTY must never execute a decision as shell input.
			t.Status = "running"
		case "awaiting_approval":
			switch p.Choice {
			case "approve":
				t.Status = "passed"
			case "reject":
				t.Status, t.Reason = "failed", "Result rejected"
			default:
				return invalid("expected approve or reject")
			}
			a.FinishedAt = stamp()
		default:
			return conflict("decision no longer pending")
		}
		d.Answer, d.ClientID, ev.Message = p.Choice, ev.ClientID, p.Choice
	default:
		return invalid("unknown run command")
	}
	return nil
}

func recordOutput(a *protocol.Attempt, head string, changes []string) {
	a.OutputSHA = head
	a.Changes = nil
	a.MoreChanges = false
	size := 0
	for _, path := range changes {
		size += len(encode(path)) + 1
		if size > 2048 || len(a.Changes) >= 64 {
			a.MoreChanges = true
			break
		}
		a.Changes = append(a.Changes, path)
	}
}
