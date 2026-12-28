package orchestration

import (
	"path/filepath"
	"testing"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// Drive the real queue and store without launching processes or racing a
// timer. The end-to-end dialogue test covers a live worker and Git checkout.
func TestQuestionYieldsSlot(t *testing.T) {
	for _, tc := range []struct {
		name            string
		capacity, limit int
	}{{"plan limit", 2, 1}, {"daemon limit", 1, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			m, err := Open(dir, nil, nil, tc.capacity)
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			m.answers = make(map[string]chan string)
			newPlan := func(tasks ...protocol.TaskSpec) string {
				r := newRun(&protocol.RunPlan{ProjectID: "p", Title: "work", Limit: tc.limit, Tasks: tasks}, filepath.Join(dir, "repo"), "base")
				r.Status = "running"
				if err := m.commit(r, protocol.RunEvent{Kind: "run.create"}, command{}); err != nil {
					t.Fatal(err)
				}
				return r.ID
			}
			spec := []protocol.TaskSpec{
				{ID: "a", Mode: "auto"},
				{ID: "child", Mode: "check", DependsOn: []string{"a"}},
				{ID: "later", Mode: "check", After: []string{"a"}},
			}
			other := protocol.TaskSpec{ID: "b", Mode: "check"}
			if tc.capacity > 1 {
				spec = append(spec, other)
			}
			key := newPlan(spec...)
			original := m.claim()
			if !m.change(original, "spawned", func(t *protocol.RunTask) {
				t.Status = "running"
				t.Attempt.SessionID = "original"
			}) {
				t.Fatal("spawn")
			}
			if tc.capacity == 1 {
				newPlan(other)
			}
			if m.claim() != nil {
				t.Fatal("exceeded initial capacity")
			}
			q := target(m.runs[key], "a")
			q.CommandID, q.StoreID, q.Message = "ask", m.StoreID(), "Which version?"
			answer := make(chan string, 1)
			if _, e := m.command("attempt.ask", "worker", q, answer); e != nil {
				t.Fatal(e)
			}
			b := m.claim()
			if b == nil || b.task.ID != "b" || m.claim() != nil {
				t.Fatal("only the independent task should start")
			}
			r := m.runs[key]
			if r.Status != "attention" || task(r, "a").Status != "waiting_input" {
				t.Fatal("lost pending question")
			}
			resolve := target(r, "a")
			resolve.CommandID, resolve.DecisionID, resolve.Choice = "resolve", task(r, "a").Attempt.Decision.ID, "v2"
			receipt := send(t, m, "decision.resolve", resolve)
			if send(t, m, "decision.resolve", resolve) != receipt || len(answer) != 0 || task(m.runs[key], "a").Status != "resume_ready" || m.claim() != nil {
				t.Fatal("answer replay or early resume while b is running")
			}
			m.finish(b, result{})
			if m.claim() != nil {
				t.Fatal("resuming spawned a new worker")
			}
			a := task(m.runs[key], "a")
			if a.Status != "running" || a.Attempt.ID != q.AttemptID || a.Attempt.SessionID != "original" || len(answer) != 1 || <-answer != "v2" {
				t.Fatal("original attempt did not receive exactly one answer")
			}
			if m.claim() != nil {
				t.Fatal("resumption exceeded capacity")
			}
			m.finish(original, result{head: "updated"})
			verify := m.claim()
			if verify == nil || !verify.verify || verify.task.ID != "a" {
				t.Fatal("dependent ran before verification")
			}
			m.finish(verify, result{})
			if child := m.claim(); child == nil || child.task.ID != "child" || child.task.Attempt.InputSHA != "updated" {
				t.Fatal("dependent did not receive the verified output")
			}
		})
	}
}

func TestWaitingWorkersKeepTheirSessionUntilExit(t *testing.T) {
	dir := t.TempDir()
	m, err := Open(dir, nil, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	r := newRun(&protocol.RunPlan{ProjectID: "p", Limit: 1, Tasks: []protocol.TaskSpec{
		{ID: "unanswered", Mode: "auto"}, {ID: "answered", Mode: "auto"},
	}}, filepath.Join(dir, "repo"), "base")
	r.Status = "running"
	for i, state := range []protocol.TaskStatus{"waiting_input", "resume_ready"} {
		item := &r.Tasks[i]
		item.Status, item.Attempt = state, assign(r, item)
		item.Attempt.SessionID = item.ID
	}
	if err := m.commit(r, protocol.RunEvent{Kind: "run.create"}, command{}); err != nil {
		t.Fatal(err)
	}
	if slots(r) != 0 {
		t.Fatal("parked sessions consumed capacity")
	}
	cancelled := copyRun(r)
	if err := runAction(cancelled, "run.cancel"); err != nil {
		t.Fatal(err)
	}
	for _, item := range cancelled.Tasks {
		if item.Status != "stopping" {
			t.Fatal("cancel forgot a live worker")
		}
	}
	if runAction(cancelled, "run.release") == nil {
		t.Fatal("released live workers")
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir, nil, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	for _, item := range reopened.runs[r.ID].Tasks {
		if item.Status != "unknown" {
			t.Fatal("restart lost a potentially live worker")
		}
	}
	if reopened.claim() != nil {
		t.Fatal("restart must not launch a replacement")
	}
}

func TestNextReady(t *testing.T) {
	r := &protocol.Run{Limit: 2, Tasks: []protocol.RunTask{
		{TaskSpec: protocol.TaskSpec{ID: "a"}, Status: "ready"},
		{TaskSpec: protocol.TaskSpec{ID: "b"}, Status: "ready"},
		{TaskSpec: protocol.TaskSpec{ID: "c"}, Status: "ready"},
		{TaskSpec: protocol.TaskSpec{ID: "d", After: []string{"c"}}, Status: "blocked"},
	}}
	// With two slots, C and A can run together, followed by B and D.
	if got := nextReady(r); got != 2 {
		t.Fatalf("expected c to unblock d, got %d", got)
	}
	r.Tasks[2].Status = "running"
	if got := nextReady(r); got != 0 {
		t.Fatalf("ties should retain plan order, got %d", got)
	}
	r.Tasks[2].Status = "verify_ready"
	if got := nextReady(r); got != 2 {
		t.Fatalf("expected c verification to unblock d, got %d", got)
	}
	r.Tasks[2].DependsOn = []string{"b"}
	r.Tasks[2].Status = "blocked"
	if got := nextReady(r); got != 1 {
		t.Fatalf("expected b to unblock c and d, got %d", got)
	}
	r.Limit = 1
	if got := nextReady(r); got != 0 {
		t.Fatalf("serial plans should keep plan order, got %d", got)
	}
	r.Tasks[0].Status, r.Tasks[1].Status = "passed", "passed"
	if got := nextReady(r); got != -1 {
		t.Fatalf("blocked tasks must not run, got %d", got)
	}
}
