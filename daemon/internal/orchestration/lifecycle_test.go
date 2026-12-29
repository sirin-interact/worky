package orchestration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

func TestPlanConstraints(t *testing.T) {
	check := func(key string) protocol.TaskSpec {
		return protocol.TaskSpec{ID: key, Name: key, Mode: "check", Verify: helper("ok")}
	}
	plan := protocol.RunPlan{ProjectID: "p", Title: "plan", Limit: 2, Tasks: []protocol.TaskSpec{check("first"), check("second")}}
	if err := validate(&plan, 2); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*protocol.RunPlan){
		"cycle": func(p *protocol.RunPlan) {
			p.Tasks[0].After = []string{"second"}
			p.Tasks[1].DependsOn = []string{"first"}
		},
		"missing":        func(p *protocol.RunPlan) { p.Tasks[0].After = []string{"other"} },
		"duplicate":      func(p *protocol.RunPlan) { p.Tasks[0].ID = "second" },
		"invalid merge":  func(p *protocol.RunPlan) { p.Tasks[0].Mode = "merge" },
		"empty verifier": func(p *protocol.RunPlan) { p.Tasks[0].Verify = nil },
		"bad path":       func(p *protocol.RunPlan) { p.Tasks[0].Outputs = []string{"../file"} },
		"capacity":       func(p *protocol.RunPlan) { p.Limit = 3 },
		"overlap": func(p *protocol.RunPlan) {
			p.Tasks[0].After = []string{"second"}
			p.Tasks[0].DependsOn = []string{"second"}
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := plan
			p.Tasks = append([]protocol.TaskSpec(nil), p.Tasks...)
			change(&p)
			if validate(&p, 2) == nil {
				t.Fatal("accepted invalid graph")
			}
		})
	}
}

func TestManualSubmissionAndQuestions(t *testing.T) {
	m, plan := fixture(t)
	plan.Tasks[0].Mode = "manual"
	plan.Tasks[0].Command = helper("manual")
	plan.Tasks[0].Outputs = nil
	m.Start()
	key := start(t, m, plan)
	r := until(t, m, key, func(r *protocol.Run) bool { return r.Tasks[0].Status == "running" })
	q := target(r, "left")
	q.Message = "Which profile?"
	send(t, m, "attempt.ask", q)
	r = until(t, m, key, func(r *protocol.Run) bool { return r.Tasks[0].Status == "waiting_input" })
	q.DecisionID, q.Choice = r.Tasks[0].Attempt.Decision.ID, "unit"
	send(t, m, "decision.resolve", q)
	s, ok := m.sessions.Get(r.Tasks[0].Attempt.SessionID)
	if !ok {
		t.Fatal("session missing")
	}
	report := target(r, "left")
	report.Message = "No changes"
	send(t, m, "attempt.report", report)
	r = until(t, m, key, func(r *protocol.Run) bool { return r.Tasks[0].Status == "reported" })
	if slots(r) != 1 || r.Tasks[0].Attempt.VerifySessionID != "" {
		t.Fatal("verifying before worker exit")
	}
	s.Input([]byte("done\r"))
	r = until(t, m, key, func(r *protocol.Run) bool { return r.Status == "succeeded" })
	a := r.Tasks[0].Attempt
	if a.Decision.Answer != "unit" || a.Summary != "No changes" || a.OutputSHA != r.BaseSHA || *a.VerifyExitCode != 0 {
		t.Fatal(string(encode(r)))
	}
}

func TestVerifierFailureBlocksDescendants(t *testing.T) {
	m, plan := fixture(t)
	plan.Tasks = []protocol.TaskSpec{
		{ID: "bad", Name: "bad", Mode: "check", Verify: helper("fail")},
		{ID: "dirty", Name: "dirty", Mode: "check", Verify: helper("dirty")},
		{ID: "dependent", Name: "dependent", Mode: "check", After: []string{"bad", "dirty"}, Verify: helper("ok")},
		{ID: "timeout", Name: "timeout", Mode: "check", Verify: helper("wait"), VerifyTimeoutSeconds: 1},
	}
	m.Start()
	r := until(t, m, start(t, m, plan), func(r *protocol.Run) bool { return r.Status == "failed" })
	if a := task(r, "bad").Attempt; a.VerifyExitCode == nil || *a.VerifyExitCode != 7 {
		t.Fatalf("nonzero exit lost: %s", encode(r))
	}
	if !strings.Contains(task(r, "dirty").Reason, "uncommitted") {
		t.Fatal("dirty verification checkout accepted")
	}
	if !strings.Contains(task(r, "timeout").Reason, "timed out") {
		t.Fatal("timeout not reported")
	}
	if d := task(r, "dependent"); d.Status != "blocked_failed" || d.Attempt != nil {
		t.Fatal("failed dependency scheduled")
	}
}

func TestNoCapacityLeakOnCancel(t *testing.T) {
	m, plan := fixture(t)
	plan.Tasks[0].Command = helper("wait")
	m.Start()
	key := start(t, m, plan)
	r := until(t, m, key, func(r *protocol.Run) bool { return r.Tasks[0].Status == "running" })
	send(t, m, "run.cancel", protocol.RunCommand{RunID: r.ID, ExpectedSeq: r.Seq})
	r = until(t, m, key, func(r *protocol.Run) bool { return r.Tasks[0].Status == "cancelled" })
	if slots(r) != 0 || r.Tasks[0].Attempt.VerifySessionID != "" {
		t.Fatal("cancelled work advanced")
	}
	if _, err := os.Stat(r.Tasks[0].Attempt.Worktree); err != nil {
		t.Fatal("worktree lost")
	}
}

func TestQueueAndReservations(t *testing.T) {
	m, plan := fixture(t)
	plan.Limit = 1
	plan.Tasks = append(plan.Tasks, protocol.TaskSpec{ID: "right", Name: "right", Mode: "check", Verify: helper("ok")})
	one, two := start(t, m, plan), start(t, m, plan)
	a, b := m.claim(), m.claim()
	if a.run.ID != one || b.run.ID != two || m.claim() != nil {
		t.Fatal("capacity or rotation violated")
	}
	for _, path := range []string{a.task.Attempt.Worktree, a.task.Attempt.VerifyPath, filepath.Dir(a.task.Attempt.VerifyPath)} {
		if perr := m.Remove("", path, func() *protocol.Error { t.Fatal("removed reservation"); return nil }); perr == nil || perr.Code != protocol.ErrInUse {
			t.Fatal("not protected")
		}
	}
	m.finish(a, result{unknown: true})
	if m.claim() != nil {
		t.Fatal("unknown worker did not hold slot")
	}
	m.finish(b, result{err: os.ErrInvalid})
	if next := m.claim(); next == nil || next.run.ID != two {
		t.Fatal("independent task did not advance")
	}
}

func TestHistoryPaging(t *testing.T) {
	m, plan := fixture(t)
	receipt := send(t, m, "run.create", protocol.RunCommand{Plan: &plan})
	for i := 0; i < 70; i++ {
		r := copyRun(m.runs[receipt.RunID])
		if err := m.commit(r, protocol.RunEvent{Kind: "test", Message: time.Now().String()}, command{}); err != nil {
			t.Fatal(err)
		}
	}
	page, e := m.store.events(protocol.RunQuery{RunID: receipt.RunID})
	if e != nil || len(page.Events) != 64 || page.Seq != 71 {
		t.Fatal("bad first page", e)
	}
	next, e := m.store.events(protocol.RunQuery{RunID: receipt.RunID, AfterSeq: 64})
	if e != nil || len(next.Events) != 7 || next.Events[0].Seq != 65 {
		t.Fatal("bad second page", e)
	}
	if _, e := m.store.events(protocol.RunQuery{RunID: receipt.RunID, AfterSeq: 72}); e == nil {
		t.Fatal("future cursor accepted")
	}
}

// A shell ends with the exit code of its last command. That says nothing about
// the task a person did in it.
func TestManualTaskEndsWithAnExitCode(t *testing.T) {
	m, plan := fixture(t)
	plan.Tasks[0].Mode = "manual"
	plan.Tasks[0].Command = helper("fail")
	plan.Tasks[0].Outputs = nil
	m.Start()
	key := start(t, m, plan)
	r := until(t, m, key, func(r *protocol.Run) bool {
		return r.Tasks[0].Status == "awaiting_report" || r.Tasks[0].Status == "failed"
	})
	if a := r.Tasks[0].Attempt; r.Tasks[0].Status != "awaiting_report" || a.ExitCode == nil || *a.ExitCode != 7 {
		t.Fatalf("the exit code decided: %s", encode(r))
	}
	send(t, m, "attempt.report", target(r, "left"))
	until(t, m, key, func(r *protocol.Run) bool { return r.Status == "succeeded" })
}
