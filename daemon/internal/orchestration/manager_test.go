package orchestration

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/project"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/session"
	"github.com/sirin-interact/worky/daemon/internal/termlog"
)

func git(t *testing.T, repo string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = repo
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %s %v", args, out, err)
	}
}

// Use the test binary itself as a real PTY child, including on Windows.
func TestWorker(t *testing.T) {
	if len(os.Args) != 4 || os.Args[2] != "--" || os.Getenv("WORKY_ATTEMPT_ID") == "" {
		return
	}
	if os.Getenv("WORKY_TEST_SECRET") != "" {
		t.Fatal("inherited daemon environment")
	}
	switch os.Args[len(os.Args)-1] {
	case "manual":
		var line string
		if _, err := fmt.Scanln(&line); err != nil || line != "done" {
			t.Fatal("unexpected PTY input")
		}
	case "write", "overlap":
		name := os.Getenv("WORKY_TASK_ID")
		if os.Args[3] == "overlap" {
			name = "shared.txt"
		}
		if err := os.WriteFile(name, []byte(os.Getenv("WORKY_TASK")), 0600); err != nil {
			t.Fatal(err)
		}
		git(t, ".", "add", name)
		git(t, ".", "commit", "-m", name)
	case "both":
		for _, path := range []string{"left", "right"} {
			data, err := os.ReadFile(path)
			if err != nil || string(data) != "한글 "+path {
				t.Fatalf("missing result: %s %s %v", path, data, err)
			}
		}
		fmt.Println("verified both branches")
	case "dirty":
		if err := os.WriteFile("dirty", []byte("uncommitted"), 0600); err != nil {
			t.Fatal(err)
		}
	case "wait":
		time.Sleep(2 * time.Minute)
	case "fail":
		os.Exit(7)
	case "limit":
		fmt.Println("You've hit your 5-hour limit · resets 3:50am (Asia/Seoul)")
		os.Exit(1)
	case "ok":
	default:
		t.Fatal("unknown test action")
	}
}
func helper(action string) []string {
	return []string{os.Args[0], "-test.run=^TestWorker$", "--", action}
}

func fixture(t *testing.T) (*Manager, protocol.RunPlan) {
	t.Helper()
	t.Setenv("WORKY_TEST_SECRET", "not for the worker")
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	git(t, dir, "init", "-b", "main", "repo")
	git(t, repo, "commit", "--allow-empty", "-m", "base")
	projects, err := project.Open(filepath.Join(dir, "projects.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(projects.Close)
	p, perr := projects.Add(repo)
	if perr != nil {
		t.Fatal(perr)
	}
	sessions := session.NewManager(termlog.Options{})
	t.Cleanup(sessions.Shutdown)
	sessions.SetWorktreeOf(projects.WorktreeOf)
	m, err := Open(dir, projects, sessions, 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if m.ctx.Err() == nil {
			if err := m.Close(); err != nil {
				t.Error(err)
			}
		}
	})
	return m, protocol.RunPlan{Title: "test", ProjectID: p.ID, Base: "HEAD", Limit: 2, Tasks: []protocol.TaskSpec{
		{ID: "left", Name: "Left", Spec: "한글 left", Mode: "auto", Command: helper("write"), Verify: helper("ok"), Outputs: []string{"left"}},
	}}
}

func send(t *testing.T, m *Manager, method string, p protocol.RunCommand) protocol.RunReceipt {
	t.Helper()
	p.StoreID = m.StoreID()
	if p.CommandID == "" {
		p.CommandID = id("cmd_")
	}
	v, e := m.Command(method, "test", p)
	if e != nil {
		t.Fatalf("%s: %v", method, e)
	}
	return v
}

func start(t *testing.T, m *Manager, plan protocol.RunPlan) string {
	t.Helper()
	r := send(t, m, "run.create", protocol.RunCommand{Plan: &plan})
	send(t, m, "run.start", protocol.RunCommand{RunID: r.RunID, ExpectedSeq: r.Seq})
	return r.RunID
}

func until(t *testing.T, m *Manager, key string, done func(*protocol.Run) bool) *protocol.Run {
	t.Helper()
	deadline := time.Now().Add(3 * time.Minute)
	for {
		m.mu.Lock()
		r, fault := m.runs[key], m.fault
		m.mu.Unlock()
		if fault != nil {
			t.Fatal(fault)
		}
		if done(r) {
			return r
		}
		if r.Status == "failed" || time.Now().After(deadline) {
			t.Fatalf("unexpected state %s", encode(r))
		}
		time.Sleep(30 * time.Millisecond)
	}
}

func target(r *protocol.Run, key string) protocol.RunCommand {
	a := task(r, key).Attempt
	return protocol.RunCommand{RunID: r.ID, TaskID: key, AttemptID: a.ID, Generation: a.Generation}
}

func TestParallelMergeApproval(t *testing.T) {
	m, plan := fixture(t)
	plan.Tasks = append(plan.Tasks,
		protocol.TaskSpec{ID: "right", Name: "Right", Mode: "auto", Spec: "한글 right", Command: helper("write"), Verify: helper("ok"), Outputs: []string{"right"}},
		protocol.TaskSpec{ID: "join", Name: "Integration", Mode: "merge", DependsOn: []string{"left", "right"}, Verify: helper("both"), Approval: true, Outputs: []string{"left", "right"}},
		protocol.TaskSpec{ID: "last", Name: "Final", Mode: "check", DependsOn: []string{"join"}, Verify: helper("both")})
	m.Start()
	key := start(t, m, plan)
	r := until(t, m, key, func(r *protocol.Run) bool { return task(r, "join").Status == "awaiting_approval" })
	a := task(r, "join").Attempt
	if r.Passed != 2 || task(r, "last").Attempt != nil || !strings.Contains(a.VerifyLog, "verified both branches") {
		t.Fatal(string(encode(r)))
	}
	if p := m.Remove(r.ProjectID, a.Worktree, func() *protocol.Error { t.Fatal("removed reserved worktree"); return nil }); p == nil {
		t.Fatal("missing guard")
	}
	cmd := target(r, "join")
	cmd.DecisionID, cmd.ArtifactID, cmd.Choice, cmd.CommandID, cmd.StoreID = a.Decision.ID, a.OutputSHA, "approve", "approve", m.StoreID()
	var wins atomic.Int32
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Go(func() {
			p := cmd
			p.CommandID = fmt.Sprint(i)
			if _, err := m.Command("decision.resolve", "client", p); err == nil {
				wins.Add(1)
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("got %d approvals", wins.Load())
	}
	r = until(t, m, key, func(r *protocol.Run) bool { return r.Status == "succeeded" })
	if r.Passed != 4 || task(r, "last").Attempt.InputSHA != a.OutputSHA {
		t.Fatal("wrong integration head")
	}
	send(t, m, "run.release", protocol.RunCommand{RunID: key, ExpectedSeq: r.Seq})
	if err := m.Remove(r.ProjectID, a.Worktree, func() *protocol.Error { return nil }); err != nil {
		t.Fatal(err)
	}
	v, err := m.Query("run.get", protocol.RunQuery{RunID: key})
	if err != nil || !v.(protocol.Run).Released {
		t.Fatalf("archive %v %v", v, err)
	}
}

func TestReceiptAndUncertainLaunch(t *testing.T) {
	m, plan := fixture(t)
	dir := filepath.Dir(m.repo(plan.ProjectID))
	if other, err := Open(dir, m.projects, m.sessions, 2); err == nil {
		other.Close()
		t.Fatal("second owner admitted")
	}
	create := protocol.RunCommand{StoreID: m.StoreID(), CommandID: "create", Plan: &plan}
	created := send(t, m, "run.create", create)
	p := protocol.RunCommand{StoreID: m.StoreID(), CommandID: "start", RunID: created.RunID, ExpectedSeq: created.Seq}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			r, e := m.Command("run.start", "test", p)
			if e != nil || r.Seq != 2 {
				t.Errorf("receipt %#v %v", r, e)
			}
		})
	}
	wg.Wait()
	if _, err := m.Command("run.cancel", "test", p); err == nil || err.Code != protocol.ErrConflict {
		t.Fatal("different operation reused id")
	}
	j := m.claim()
	if j == nil || m.claim() != nil {
		t.Fatal("claim must be unique")
	}
	if !m.change(j, "launching", func(t *protocol.RunTask) { t.Status = "launching"; t.Attempt.SessionID = "test" }) {
		t.Fatal("change")
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir, m.projects, m.sessions, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if reopened.StoreID() != m.StoreID() {
		t.Fatal("store identity changed")
	}
	if replay := send(t, reopened, "run.create", create); replay != created {
		t.Fatal("receipt changed across restart")
	}
	r := reopened.runs[created.RunID]
	if r.Tasks[0].Status != "unknown" || reopened.claim() != nil {
		t.Fatalf("recovery %s", encode(r))
	}
	resolution := target(r, "left")
	resolution.Message = "confirmed worker has exited"
	send(t, reopened, "attempt.resolveUnknown", resolution)
	send(t, reopened, "task.retry", target(r, "left"))
	j2 := reopened.claim()
	if j2 == nil || j2.task.Attempt.Generation != 2 || j2.task.Attempt.Worktree == j.task.Attempt.Worktree {
		t.Fatal("retry must be isolated")
	}
	stale := target(r, "left")
	stale.StoreID, stale.CommandID = reopened.StoreID(), "stale"
	if _, err := reopened.Command("attempt.report", "test", stale); err == nil {
		t.Fatal("accepted stale report")
	}
	v, perr := reopened.Query("run.events", protocol.RunQuery{RunID: r.ID, AfterSeq: 2})
	if perr != nil {
		t.Fatal(perr)
	}
	for i, ev := range v.(protocol.RunEventsResult).Events {
		if ev.Seq != int64(i+3) {
			t.Fatal("gap")
		}
	}
}

func TestBusyOnlyWhileSomethingRunsByItself(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	m := &Manager{ctx: ctx, runs: map[string]*protocol.Run{}}
	busy := func(states ...protocol.TaskStatus) bool {
		r := &protocol.Run{}
		for _, state := range states {
			r.Tasks = append(r.Tasks, protocol.RunTask{Status: state})
		}
		m.runs["r_1"] = r
		return m.Busy()
	}
	if m.Busy() || busy() || busy("blocked", "awaiting_approval", "unknown", "failed", "passed") {
		t.Fatal("busy with nothing that goes on by itself")
	}
	if !busy("awaiting_approval", "ready") || !busy("verifying") || !busy("stopping") {
		t.Fatal("not busy with work left")
	}
	cancel()
	if m.Busy() {
		t.Fatal("busy after dispatch has ended")
	}
}

func TestRemovalsPassEachOtherWithoutRuns(t *testing.T) {
	m := &Manager{runs: map[string]*protocol.Run{}, reserved: map[string]string{}}
	stuck, other := make(chan struct{}), make(chan struct{})
	started := make(chan struct{})
	go m.Remove("", "/dead/drive", func() *protocol.Error { close(started); <-stuck; return nil })
	<-started
	go m.Remove("", "/here", func() *protocol.Error { close(other); return nil })
	select {
	case <-other:
	case <-time.After(10 * time.Second):
		t.Error("one removal waited for another")
	}
	close(stuck)

	m.runs["r_1"] = &protocol.Run{RunSummary: protocol.RunSummary{ID: "r_1", ProjectID: "p_1"}}
	perr := m.Remove("p_1", "", func() *protocol.Error { t.Error("removed a project with a run"); return nil })
	if perr == nil || perr.Code != protocol.ErrInUse {
		t.Fatalf("removal of a project in use: %v", perr)
	}
}
