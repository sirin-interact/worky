package orchestration

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

func TestMergeConflictRequiresResolution(t *testing.T) {
	m, plan := fixture(t)
	plan.Tasks = nil
	for _, key := range []string{"left", "right"} {
		plan.Tasks = append(plan.Tasks, protocol.TaskSpec{ID: key, Name: key, Mode: "auto", Spec: key,
			Paths: []string{"shared.txt"}, Outputs: []string{"shared.txt"}, Command: helper("overlap"), Verify: helper("ok")})
	}
	plan.Tasks = append(plan.Tasks, protocol.TaskSpec{ID: "join", Name: "Join", Mode: "merge", DependsOn: []string{"left", "right"},
		Outputs: []string{"shared.txt"}, Verify: helper("ok")})
	m.Start()
	key := start(t, m, plan)
	r := until(t, m, key, func(r *protocol.Run) bool { return task(r, "join").Status == "conflict" })
	join := task(r, "join")
	a := join.Attempt
	if len(r.Warnings) != 1 || !strings.Contains(join.Reason, "shared.txt") || a.VerifySessionID != "" || slots(r) != 0 {
		t.Fatalf("bad conflict state %s", encode(r))
	}
	p := target(r, "join")
	p.StoreID, p.CommandID = m.StoreID(), "resolution"
	if _, err := m.Command("attempt.report", "test", p); err == nil || err.Code != protocol.ErrConflict {
		t.Fatal("accepted an unresolved merge")
	}
	if err := os.WriteFile(filepath.Join(a.Worktree, "shared.txt"), []byte("combined"), 0600); err != nil {
		t.Fatal(err)
	}
	git(t, a.Worktree, "add", "shared.txt")
	git(t, a.Worktree, "commit", "-m", "resolved")
	send(t, m, "attempt.report", p)
	r = until(t, m, key, func(r *protocol.Run) bool { return r.Status == "succeeded" })
	a = task(r, "join").Attempt
	for _, parent := range a.Parents {
		git(t, r.ProjectPath, "merge-base", "--is-ancestor", parent, a.OutputSHA)
	}
	if a.VerifyExitCode == nil || *a.VerifyExitCode != 0 {
		t.Fatal("resolution skipped verification")
	}
	if _, err := os.Stat(filepath.Join(r.ProjectPath, "shared.txt")); !os.IsNotExist(err) {
		t.Fatal("merge changed the main worktree")
	}
}

func TestPlanImmutableAfterCreation(t *testing.T) {
	m, p := fixture(t)
	p.Tasks[0].Paths = []string{"ok"}
	receipt := send(t, m, "run.create", protocol.RunCommand{Plan: &p})
	p.Tasks[0].Paths[0] = "changed"
	p.Tasks[0].Command[0] = "changed"
	p.Tasks[0].Verify[0] = "changed"
	p.Tasks[0].Outputs[0] = "changed"
	spec := m.runs[receipt.RunID].Tasks[0]
	if spec.Paths[0] != "ok" || spec.Command[0] == "changed" || spec.Verify[0] == "changed" || spec.Outputs[0] == "changed" {
		t.Fatal("plan shares mutable inputs with caller")
	}
	p2 := protocol.RunCommand{RunID: receipt.RunID, ExpectedSeq: receipt.Seq, StoreID: m.StoreID(), CommandID: "big", Message: strings.Repeat("\x00", 500)}
	if _, err := m.Command("run.start", "test", p2); err == nil || err.Code != protocol.ErrInvalidRequest {
		t.Fatal("oversize escaped field accepted")
	}
}

func TestLiveProcessCannotBeManuallyCleared(t *testing.T) {
	m, p := fixture(t)
	key := start(t, m, p)
	j := m.claim()
	a := j.task.Attempt
	s, err := m.sessions.CreateManaged(protocol.SessionCreateParams{
		Command: helper("wait"), Cwd: j.run.ProjectPath, Cols: 80, Rows: 24,
		Env: map[string]string{"WORKY_ATTEMPT_ID": a.ID},
	}, "live", protocol.ManagedSession{RunID: key, TaskID: j.task.ID, AttemptID: a.ID})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	if !m.change(j, "spawned", func(t *protocol.RunTask) {
		t.Status = "running"
		t.Attempt.SessionID = "live"
		t.Attempt.PID = s.PID()
	}) {
		t.Fatal("spawn")
	}
	m.finish(j, result{unknown: true})
	resolve := target(m.runs[key], "left")
	resolve.StoreID, resolve.CommandID, resolve.Message = m.StoreID(), "confirm", "confirmed"
	if _, e := m.Command("attempt.resolveUnknown", "client", resolve); e == nil || e.Code != protocol.ErrConflict {
		t.Fatal("a live process lost its slot")
	}
	s.Stop()
	select {
	case <-s.Done():
	case <-time.After(15 * time.Second):
		t.Fatal("managed process did not exit")
	}
	send(t, m, "attempt.resolveUnknown", resolve)
	if r := m.runs[key]; r.Status != "failed" || slots(r) != 0 {
		t.Fatal("an explicit resolution must release the slot without succeeding")
	}
}

func TestCancelArchivesAllPendingAttempts(t *testing.T) {
	m, p := fixture(t)
	p.Tasks = []protocol.TaskSpec{
		{ID: "first", Name: "first", Mode: "check", Verify: helper("ok"), Approval: true},
		{ID: "second", Name: "second", Mode: "check", Verify: helper("ok"), Approval: true},
	}
	key := start(t, m, p)
	for range 2 {
		j := m.claim()
		if j == nil || !j.verify {
			t.Fatal("expected a verifier")
		}
		exit := 0
		m.finish(j, result{exit: &exit})
	}
	r := m.runs[key]
	send(t, m, "run.cancel", protocol.RunCommand{RunID: key, ExpectedSeq: r.Seq})
	for _, task := range m.runs[key].Tasks {
		v, err := m.Query("attempt.get", protocol.RunQuery{RunID: key, AttemptID: task.Attempt.ID})
		if err != nil || task.Attempt.FinishedAt == "" || v.(protocol.Attempt).FinishedAt != task.Attempt.FinishedAt {
			t.Fatalf("stale pending attempt %s: %v", task.ID, err)
		}
	}
}

func TestWorkerGrantAndQuestions(t *testing.T) {
	m, p := fixture(t)
	m.BindWorkerAPI(&net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 7433})
	key := start(t, m, p)
	j := m.claim()
	env := map[string]string{}
	ready, release := m.register(j, env)
	token := env["WORKY_WORKER_TOKEN"]
	if token == "" {
		t.Fatal("missing temporary grant")
	}
	if !m.change(j, "spawned", func(t *protocol.RunTask) { t.Status = "running" }) {
		t.Fatal("spawn failed")
	}
	ready()
	if _, err := m.Worker(t.Context(), token, protocol.WorkerRequest{Kind: "decision.resolve", Message: "approve"}); err == nil {
		t.Fatal("worker could approve")
	}
	type outcome struct {
		value string
		err   *protocol.Error
	}
	outcomes := make(chan outcome, 2)
	for _, q := range []string{"first", "second"} {
		go func() {
			v, e := m.Worker(t.Context(), token, protocol.WorkerRequest{Kind: "ask", Message: q})
			outcomes <- outcome{v, e}
		}()
		r := until(t, m, key, func(r *protocol.Run) bool { return r.Tasks[0].Status == "waiting_input" })
		target := target(r, "left")
		target.DecisionID = r.Tasks[0].Attempt.Decision.ID
		target.Choice = q + " reply"
		send(t, m, "decision.resolve", target)
	}
	wait := time.After(10 * time.Second)
	replies := map[string]bool{}
	for range 2 {
		select {
		case got := <-outcomes:
			if got.err != nil || replies[got.value] || got.value != "first reply" && got.value != "second reply" {
				t.Fatalf("wrong response %#v", got)
			}
			replies[got.value] = true
		case <-wait:
			t.Fatal("missing answer")
		}
	}
	if got, err := m.Worker(t.Context(), token, protocol.WorkerRequest{Kind: "note", Message: "ready"}); err != nil || got != "ok" {
		t.Fatal("note", got, err)
	}
	release()
	if _, err := m.Worker(t.Context(), token, protocol.WorkerRequest{Kind: "note", Message: "late"}); err == nil || err.Code != protocol.ErrUnauthorized {
		t.Fatal("grant survived release")
	}
	m.finish(j, result{err: context.Canceled})
}

func TestMissingArtifactAndManualEditAfterReport(t *testing.T) {
	m, p := fixture(t)
	p.Tasks[0].Command = helper("ok")
	p.Tasks = append(p.Tasks, protocol.TaskSpec{ID: "manual", Name: "manual", Mode: "manual", Command: helper("manual"), Verify: helper("ok")})
	m.Start()
	key := start(t, m, p)
	r := until(t, m, key, func(r *protocol.Run) bool { return task(r, "manual").Status == "running" })
	a := task(r, "manual").Attempt
	send(t, m, "attempt.report", target(r, "manual"))
	if err := os.WriteFile(filepath.Join(a.Worktree, "new.txt"), []byte("unreported"), 0600); err != nil {
		t.Fatal(err)
	}
	s, ok := m.sessions.Get(a.SessionID)
	if !ok {
		t.Fatal("no worker session")
	}
	s.Input([]byte("done\r"))
	r = until(t, m, key, func(r *protocol.Run) bool { return r.Status == "failed" })
	if !strings.Contains(task(r, "left").Reason, "missing required file") || !strings.Contains(task(r, "manual").Reason, "uncommitted") {
		t.Fatalf("accepted missing or stale artifacts: %s", encode(r))
	}
}

// What asks for a worker may be ended before the answer comes, as by the time
// limit of an agent's tool. Asking again takes up the question that stands, or
// hears the answer that came meanwhile, and the user answers once.
func TestWorkerAsksAgain(t *testing.T) {
	m, p := fixture(t)
	m.BindWorkerAPI(&net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 7433})
	key := start(t, m, p)
	j := m.claim()
	env := map[string]string{}
	ready, release := m.register(j, env)
	token := env["WORKY_WORKER_TOKEN"]
	if !m.change(j, "spawned", func(t *protocol.RunTask) { t.Status = "running" }) {
		t.Fatal("spawn failed")
	}
	ready()

	ask := func(ctx context.Context) chan string {
		out := make(chan string, 1)
		go func() {
			v, e := m.Worker(ctx, token, protocol.WorkerRequest{Kind: "ask", Message: "which?"})
			if e != nil {
				v = "error: " + e.Message
			}
			out <- v
		}()
		return out
	}
	hear := func(c chan string) string {
		t.Helper()
		select {
		case v := <-c:
			return v
		case <-time.After(10 * time.Second):
			t.Fatal("missing answer")
			return ""
		}
	}
	asked := func() *protocol.Run {
		t.Helper()
		return until(t, m, key, func(r *protocol.Run) bool { return r.Tasks[0].Status == "waiting_input" })
	}
	answer := func(r *protocol.Run, choice string) {
		t.Helper()
		c := target(r, "left")
		c.DecisionID, c.Choice = r.Tasks[0].Attempt.Decision.ID, choice
		send(t, m, "decision.resolve", c)
	}

	// Cut off while the question stands. The decision stays the one it was.
	ctx, cancel := context.WithCancel(t.Context())
	cut := ask(ctx)
	r := asked()
	cancel()
	if got := hear(cut); !strings.HasPrefix(got, "error: ") {
		t.Fatalf("a caller that is gone heard %q", got)
	}
	again := ask(t.Context())
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		m.mu.Lock()
		waiting := len(m.answers)
		m.mu.Unlock()
		if waiting == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the question was not taken up again")
		}
	}
	answer(r, "this one")
	if got := hear(again); got != "this one" {
		t.Fatalf("asked again, heard %q", got)
	}

	// Cut off, and answered while nobody waits.
	ctx, cancel = context.WithCancel(t.Context())
	cut = ask(ctx)
	r = asked()
	cancel()
	if got := hear(cut); !strings.HasPrefix(got, "error: ") {
		t.Fatalf("a caller that is gone heard %q", got)
	}
	answer(r, "that one")
	if got := hear(ask(t.Context())); got != "that one" {
		t.Fatalf("asked after the answer, heard %q", got)
	}

	// Heard once: the same words are a new question after that.
	fresh := ask(t.Context())
	answer(asked(), "another")
	if got := hear(fresh); got != "another" {
		t.Fatalf("a new question heard %q", got)
	}
	release()
	m.finish(j, result{err: context.Canceled})
}
