package orchestration

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"
	"testing"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// Use the real store, scheduler and per-attempt grants. No subprocesses or
// timers are needed to place a delivery precisely between two checkpoints.
func mailboxRun(t *testing.T) (*Manager, string) {
	t.Helper()
	m, err := Open(t.TempDir(), nil, nil, 3)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := m.Close(); err != nil {
			t.Error(err)
		}
	})
	m.BindWorkerAPI(&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 7433})
	r := newRun(&protocol.RunPlan{ProjectID: "p", Title: "test", Limit: 3, Tasks: []protocol.TaskSpec{
		{ID: "api", Name: "API", Mode: "auto", Spec: "private instructions"},
		{ID: "app", Name: "App", Mode: "auto"},
		{ID: "docs", Name: "Docs", Mode: "auto"},
		{ID: "verify", Name: "Verify", Mode: "check", After: []string{"app"}},
	}}, t.TempDir(), "base")
	r.Status = "running"
	if err := m.commit(r, protocol.RunEvent{Kind: "run.start"}, command{}); err != nil {
		t.Fatal(err)
	}
	return m, r.ID
}

func mailboxWorker(t *testing.T, m *Manager) (*job, string) {
	t.Helper()
	j := m.claim()
	if j == nil || j.verify {
		t.Fatal("worker not scheduled")
	}
	env := map[string]string{}
	ready, release := m.register(j, env)
	t.Cleanup(release)
	if !m.change(j, "spawned", func(t *protocol.RunTask) { t.Status = "running" }) {
		t.Fatal("spawn")
	}
	ready()
	return j, env["WORKY_WORKER_TOKEN"]
}

func TestWorkerMailboxCheckpoints(t *testing.T) {
	m, key := mailboxRun(t)
	workers := map[string]string{}
	for range 3 {
		j, token := mailboxWorker(t, m)
		workers[j.task.ID] = token
	}
	call := func(who string, p protocol.WorkerRequest) string {
		t.Helper()
		out, e := m.Worker(t.Context(), workers[who], p)
		if e != nil {
			t.Fatal(who, p.Kind, e)
		}
		return out
	}
	deny := func(who string, p protocol.WorkerRequest) {
		t.Helper()
		if _, e := m.Worker(t.Context(), workers[who], p); e == nil {
			t.Fatal("unexpected access", who, p)
		}
	}
	read := protocol.WorkerRequest{Kind: "inbox"}
	share := protocol.WorkerRequest{Kind: "share", To: "app", Topic: "interface", Message: "GET /v2/사례"}
	for _, p := range []protocol.WorkerRequest{
		{Kind: "share", To: "api", Topic: "change", Message: "self"},
		{Kind: "share", To: "verify", Topic: "change", Message: "check"},
		{Kind: "share", To: "missing", Topic: "result", Message: "outside"},
		{Kind: "share", To: "app", Topic: "approval", Message: "approve"},
		{Kind: "share", To: "app", Topic: "decision", Message: "  "},
		{Kind: "share", To: "app", Topic: "change", Message: "a\x1bb"},
		{Kind: "share", To: "app", Topic: "result", Message: strings.Repeat("가", 171)},
		{Kind: "inbox", To: "api"},
	} {
		deny("api", p)
	}
	question := call("api", protocol.WorkerRequest{Kind: "ask-async", Message: "private question"})
	original := m.runs[key]
	var hints []int64
	defer m.Subscribe(func(h protocol.RunReceipt) { hints = append(hints, h.Seq) })()
	if got := call("app", read); strings.Contains(got, "private") || len(hints) != 0 {
		t.Fatal(got, hints)
	}
	id := call("api", share)
	seq, err := strconv.ParseInt(id, 10, 64)
	if err != nil || seq != original.Seq+1 || call("api", share) != id || len(hints) != 1 || len(original.Updates) != 0 {
		t.Fatal(id, hints)
	}
	for _, word := range []string{"private", share.Message, question} {
		if strings.Contains(call("docs", read), word) {
			t.Fatal("third party received", word)
		}
	}
	ack := protocol.WorkerRequest{Kind: "ack", Seq: seq, Message: "applied"}
	deny("app", ack) // a guessed sequence cannot acknowledge an unfetched message
	sent := m.runs[key]
	first := call("app", read)
	var box inbox
	if err := json.Unmarshal([]byte(first), &box); err != nil || len(box.Peers) != 2 || len(box.Updates) != 1 {
		t.Fatal(first, err)
	}
	if u := box.Updates[0]; u.Message != share.Message || u.State != "fetched" || u.From != "api" || strings.Contains(first, "private") {
		t.Fatal("wrong delivery", first)
	}
	if call("app", read) != first || len(hints) != 2 || sent.Updates[0].State != "sent" {
		t.Fatal("lost or mutated delivery")
	}
	deny("docs", ack)
	deny("api", ack)
	deny("app", protocol.WorkerRequest{Kind: "ack", Seq: seq, Message: "approve"})
	if call("app", ack) != "ok" || call("app", ack) != "ok" || len(hints) != 3 {
		t.Fatal(hints)
	}
	deny("app", protocol.WorkerRequest{Kind: "ack", Seq: seq, Message: "skipped"})
	receipt := call("api", read)
	if strings.Contains(call("app", read), share.Message) || !strings.Contains(receipt, "applied") || strings.Contains(receipt, share.Message) {
		t.Fatal("bad receipt")
	}
	saved, err := m.store.get(key)
	if err != nil || saved.Updates[0].State != "applied" || !pendingQuestion(task(&saved, "api")) || slots(&saved) != 3 {
		t.Fatal(saved, err)
	}
	events, err := m.store.events(protocol.RunQuery{RunID: key, AfterSeq: original.Seq})
	if err != nil || len(events.Events) != 3 || events.Events[0].Kind != "worker.share" || events.Events[1].Kind != "worker.inbox" || events.Events[2].Kind != "worker.ack" {
		t.Fatal(events, err)
	}
}

func TestWorkerMailboxRetryAndCancellation(t *testing.T) {
	m, key := mailboxRun(t)
	source, token := mailboxWorker(t, m)
	to := "api"
	if source.task.ID == to {
		to = "app"
	}
	p := protocol.WorkerRequest{Kind: "share", To: to, Topic: "blocker", Message: "missing schema"}
	id, e := m.Worker(t.Context(), token, p)
	if e != nil {
		t.Fatal(e)
	}
	// The recipient was queued when the fact was sent.
	var targetJob *job
	var targetToken string
	for range 2 {
		j, k := mailboxWorker(t, m)
		if j.task.ID == to {
			targetJob, targetToken = j, k
		}
	}
	if targetJob == nil {
		t.Fatal("missing target")
	}
	if got, e := m.Worker(t.Context(), targetToken, protocol.WorkerRequest{Kind: "inbox"}); e != nil || !strings.Contains(got, p.Message) {
		t.Fatal(got, e)
	}
	m.finish(targetJob, result{err: context.Canceled})
	if m.runs[key].Updates[0].State != "expired" {
		t.Fatal("false acknowledgement")
	}
	send(t, m, "task.retry", target(m.runs[key], to))
	_, replacement := mailboxWorker(t, m)
	if _, e := m.Worker(t.Context(), targetToken, protocol.WorkerRequest{Kind: "inbox"}); e == nil {
		t.Fatal("old grant")
	}
	if got, e := m.Worker(t.Context(), replacement, protocol.WorkerRequest{Kind: "inbox"}); e != nil || strings.Contains(got, p.Message) {
		t.Fatal("old delivery replayed", got, e)
	}
	if got, e := m.Worker(t.Context(), token, p); e != nil || got == id {
		t.Fatal("retry lost a new message", got, e)
	}
	send(t, m, "run.cancel", protocol.RunCommand{RunID: key, ExpectedSeq: m.runs[key].Seq})
	if _, e := m.Worker(t.Context(), token, p); e == nil || m.runs[key].Updates[0].State != "expired" {
		t.Fatal("message survived cancellation")
	}
}

func TestWorkerMailboxConcurrentSend(t *testing.T) {
	m, key := mailboxRun(t)
	_, sender := mailboxWorker(t, m)
	dst, receiver := mailboxWorker(t, m)
	p := protocol.WorkerRequest{Kind: "share", To: dst.task.ID, Topic: "result", Message: "one"}
	before := m.runs[key].Seq
	ids := make(chan string, 8)
	for range cap(ids) {
		go func() {
			value, err := m.Worker(t.Context(), sender, p)
			if err != nil {
				t.Error(err)
			}
			ids <- value
		}()
	}
	for range cap(ids) {
		if got := <-ids; got != strconv.FormatInt(before+1, 10) {
			t.Errorf("duplicate receipt %q", got)
		}
	}
	if m.runs[key].Seq != before+1 || len(m.runs[key].Updates) != 1 {
		t.Fatal("duplicate write")
	}
	// A new fact between a fetch and an acknowledgement stays pending.
	read := protocol.WorkerRequest{Kind: "inbox"}
	if _, err := m.Worker(t.Context(), receiver, read); err != nil {
		t.Fatal(err)
	}
	p.Message = "two"
	if _, err := m.Worker(t.Context(), sender, p); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Worker(t.Context(), receiver, protocol.WorkerRequest{Kind: "ack", Seq: before + 1, Message: "applied"}); err != nil {
		t.Fatal(err)
	}
	body, err := m.Worker(t.Context(), receiver, read)
	var box inbox
	if err != nil || json.Unmarshal([]byte(body), &box) != nil || len(box.Updates) != 1 || box.Updates[0].Message != "two" {
		t.Fatal(body, err)
	}
}

func TestWorkerMailboxBounded(t *testing.T) {
	m, key := mailboxRun(t)
	first, a := mailboxWorker(t, m)
	second, b := mailboxWorker(t, m)
	p := protocol.WorkerRequest{Kind: "share", To: second.task.ID, Topic: "change"}
	for i := range maxUpdates {
		p.Message = fmt.Sprintf("%03d%s", i, strings.Repeat("x", 509))
		if _, e := m.Worker(t.Context(), a, p); e != nil {
			t.Fatal(e)
		}
	}
	p.Message = "next"
	if _, e := m.Worker(t.Context(), a, p); e == nil {
		t.Fatal("overflow silently dropped a message")
	}
	got, e := m.Worker(t.Context(), b, protocol.WorkerRequest{Kind: "inbox"})
	var box inbox
	if e != nil || len(got) > 64<<10 || json.Unmarshal([]byte(got), &box) != nil || len(box.Updates) != maxUpdates {
		t.Fatal("full inbox", e, len(got))
	}
	u := box.Updates[0]
	if u.From != first.task.ID {
		t.Fatal(u)
	}
	if _, e := m.Worker(t.Context(), b, protocol.WorkerRequest{Kind: "ack", Seq: u.Seq, Message: "skipped"}); e != nil {
		t.Fatal(e)
	}
	if _, e := m.Worker(t.Context(), a, p); e != nil {
		t.Fatal(e)
	}
	updates := m.runs[key].Updates
	if len(updates) != maxUpdates || updates[0].Seq != box.Updates[1].Seq || updates[maxUpdates-1].Message != p.Message {
		t.Fatal("wrong eviction")
	}
}
