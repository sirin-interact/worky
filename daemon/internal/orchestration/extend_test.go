package orchestration

import (
	"strings"
	"testing"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

func TestExtendActivePlan(t *testing.T) {
	m, plan := fixture(t)
	plan.Tasks[0].Paths = []string{"src"}
	key := start(t, m, plan)
	j := m.claim()
	m.change(j, "spawned", func(t *protocol.RunTask) { t.Status = "running" })
	first := m.runs[key]
	q := target(first, "left")
	q.Message = "version?"
	send(t, m, "attempt.ask", q)
	before := m.runs[key]
	if !before.Tasks[0].Attempt.Decision.Manual {
		t.Fatal("external question incorrectly promises delivery")
	}
	addition := protocol.RunCommand{RunID: key, ExpectedSeq: before.Seq, StoreID: m.StoreID(), CommandID: "extend", Tasks: []protocol.TaskSpec{
		{ID: "verify", Name: "Child", Mode: "check", DependsOn: []string{"left"}, Verify: helper("ok")},
		{ID: "other", Name: "Other", Mode: "check", Verify: helper("ok")}}}
	invalid := addition
	invalid.ExpectedSeq = first.Seq
	if _, err := m.Command("run.extend", "test", invalid); err == nil {
		t.Fatal("stale edit accepted")
	}
	for _, bad := range []protocol.TaskSpec{
		plan.Tasks[0],
		{ID: "right", Name: "right", Mode: "auto", Command: helper("ok"), Verify: helper("ok"), Paths: []string{"SRC/x"}},
		{ID: "cycle", Name: "cycle", Mode: "check", Verify: helper("ok"), After: []string{"cycle"}},
		{ID: "check", Name: "check", Mode: "check", Verify: helper("ok"), After: []string{"missing"}},
	} {
		invalid = addition
		invalid.Tasks = []protocol.TaskSpec{bad}
		if _, err := m.Command("run.extend", "test", invalid); err == nil {
			t.Fatal("invalid graph accepted", bad)
		}
	}
	receipt := send(t, m, "run.extend", addition)
	if send(t, m, "run.extend", addition) != receipt {
		t.Fatal("replayed extension")
	}
	addition.Tasks[0].Verify[0] = "changed"
	r := m.runs[key]
	if r.Total != 3 || len(before.Tasks) != 1 || r.BaseSHA != first.BaseSHA || r.Tasks[0].Attempt.ID != j.task.Attempt.ID || r.Tasks[1].Verify[0] == "changed" || r.Tasks[1].Status != "blocked" {
		t.Fatal("changed a previous task or lost the dependency")
	}
	other := m.claim()
	if other == nil || other.task.ID != "other" {
		t.Fatal("independent check did not start")
	}
	m.finish(other, result{})
	q.DecisionID, q.Choice = r.Tasks[0].Attempt.Decision.ID, "v2"
	send(t, m, "decision.resolve", q)
	m.finish(j, result{head: "updated", changes: []string{"src/login.ts", strings.Repeat("a", 550)}})
	verify := m.claim()
	if verify == nil || verify.task.ID != "left" || !verify.verify {
		t.Fatal("skipped verification")
	}
	m.finish(verify, result{})
	next := m.claim()
	if next == nil || next.task.ID != "verify" || next.task.Attempt.InputSHA != "updated" {
		t.Fatal("lost code parent")
	}
	inherited := inputContext(next)
	if !strings.Contains(inherited, "src/login.ts") || !strings.Contains(inherited, `"verified":true`) || !strings.Contains(inherited, `"moreFiles":true`) || strings.Contains(inherited, "version?") {
		t.Fatal(inherited)
	}
	m.finish(next, result{})
	if m.runs[key].Status != "succeeded" {
		t.Fatal("run did not pass")
	}
	addition.CommandID = "late"
	addition.ExpectedSeq = m.runs[key].Seq
	if _, err := m.Command("run.extend", "test", addition); err == nil {
		t.Fatal("appended to finished run")
	}
	listCount := func(openOnly bool, want int) {
		t.Helper()
		res, err := m.store.list(protocol.RunQuery{OpenOnly: openOnly})
		if err != nil || len(res.Runs) != want {
			t.Fatalf("open %v: %#v, %v", openOnly, res, err)
		}
	}
	listCount(true, 1)
	send(t, m, "run.release", protocol.RunCommand{RunID: key, ExpectedSeq: m.runs[key].Seq})
	listCount(true, 0)
	listCount(false, 1)
}

func TestExactEditScope(t *testing.T) {
	task := protocol.RunTask{TaskSpec: protocol.TaskSpec{Paths: []string{"docs/a.md"}, StrictPaths: true}}
	for _, files := range [][]string{nil, {"docs/other.md"}, {"docs/a.md", "undeclared.txt"}} {
		if err := checkScope(&task, files); err == nil {
			t.Fatalf("accepted %v", files)
		}
	}
	if err := checkScope(&task, []string{"docs/a.md"}); err != nil {
		t.Fatal(err)
	}
	task.StrictPaths = false
	if err := checkScope(&task, nil); err != nil {
		t.Fatal("legacy task changed", err)
	}
}

func TestFailedOrUnchangedEditCannotMerge(t *testing.T) {
	m, plan := fixture(t)
	plan.Tasks[0].StrictPaths = true
	plan.Tasks[0].Paths = []string{"missing.txt"}
	plan.Tasks[0].Outputs = nil
	plan.Tasks = append(plan.Tasks,
		protocol.TaskSpec{ID: "noedit", Name: "noedit", Mode: "auto", StrictPaths: true, Command: helper("ok"), Verify: helper("ok"), Paths: []string{"foo"}},
		protocol.TaskSpec{ID: "merged", Name: "merge", Mode: "merge", Verify: helper("ok"), DependsOn: []string{"left", "noedit"}})
	key := start(t, m, plan)
	m.Start()
	r := until(t, m, key, func(r *protocol.Run) bool { return r.Status == "failed" })
	if !strings.Contains(task(r, "left").Reason, "outside") || !strings.Contains(task(r, "noedit").Reason, "no committed") || task(r, "merged").Attempt != nil {
		t.Fatalf("unexpected results %+v", r.Tasks)
	}
}

func TestScopedDiffChecksCommits(t *testing.T) {
	m, plan := fixture(t)
	cmd := []string{"git", "diff", "--check", "{input}", "{output}", "--"}
	plan.Tasks[0].Verify = cmd
	plan.Tasks[0].StrictPaths = true
	plan.Tasks[0].Paths = []string{"left"}
	plan.Tasks = append(plan.Tasks, protocol.TaskSpec{
		ID: "right", Name: "Bad whitespace", Mode: "auto", Command: helper("write"), Spec: "trailing space  \n",
		Paths: []string{"right"}, StrictPaths: true, Verify: cmd,
	})
	key := start(t, m, plan)
	m.Start()
	r := until(t, m, key, func(r *protocol.Run) bool { return r.Status == "failed" })
	left, right := task(r, "left"), task(r, "right")
	for _, current := range []*protocol.RunTask{left, right} {
		a := current.Attempt
		if a == nil || a.VerifyPath != "" || a.VerifySessionID != "" || a.VerifyExitCode == nil {
			t.Fatalf("unexpected verifier: %+v", a)
		}
	}
	if left.Status != "passed" || *left.Attempt.VerifyExitCode != 0 || right.Status != "failed" || *right.Attempt.VerifyExitCode == 0 || !strings.Contains(right.Attempt.VerifyLog, "right:") {
		t.Fatalf("did not check the committed files: %s", encode(r))
	}
	custom := *left
	custom.Verify = append([]string{"git", "-c", "core.pager=false"}, cmd[1:]...)
	if commitDiff(&custom) {
		t.Fatal("arbitrary command was optimized")
	}
	custom = *left
	custom.StrictPaths = false
	if commitDiff(&custom) {
		t.Fatal("changed legacy verifier")
	}
}

func TestExtendPendingMerge(t *testing.T) {
	edit := func(name string) protocol.TaskSpec {
		return protocol.TaskSpec{ID: name, Name: name, Mode: "auto", StrictPaths: true,
			Paths: []string{name + ".md"}, Command: helper("write"), Verify: helper("ok")}
	}
	plan := protocol.RunPlan{ProjectID: "p", Title: "plan", Limit: 2, Base: "main", Tasks: []protocol.TaskSpec{
		edit("a"), edit("b"),
		{ID: "join", Name: "join", Mode: "merge", StrictPaths: true, DependsOn: []string{"a", "b"}, Paths: []string{"a.md", "b.md"}, Verify: helper("ok")},
	}}
	initial := newRun(&plan, "repo", "base")
	initial.Status = "attention"
	initial.Seq = 5
	add := protocol.RunCommand{Tasks: []protocol.TaskSpec{edit("c")}, JoinInto: "join", ExpectedSeq: 5}
	extended := copyRun(initial)
	if err := extend(extended, add, 2); err != nil {
		t.Fatal(err)
	}
	join := task(extended, "join")
	if len(extended.Tasks) != 4 || len(join.DependsOn) != 3 || join.DependsOn[2] != "c" || join.Paths[2] != "c.md" || len(extended.Warnings) > 0 {
		t.Fatal("missing merge input", join)
	}
	if len(task(initial, "join").Paths) != 2 || len(initial.Tasks) != 3 {
		t.Fatal("modified original plan")
	}
	settle(extended)
	if join.Status != "blocked" || task(extended, "c").Status != "ready" {
		t.Fatal("new edit must start independently")
	}
	started := copyRun(initial)
	task(started, "join").Attempt = &protocol.Attempt{ID: "active"}
	if extend(started, add, 2) == nil {
		t.Fatal("changed an assigned merge")
	}
	clash := edit("c")
	clash.Paths = []string{"B.md"}
	depends := edit("c")
	depends.DependsOn = []string{"join"}
	for _, bad := range []protocol.TaskSpec{clash, depends, {ID: "d", Name: "d", Mode: "check", Verify: helper("ok")}} {
		add.Tasks = []protocol.TaskSpec{bad}
		if extend(copyRun(initial), add, 2) == nil {
			t.Fatal("invalid merge addition accepted", bad)
		}
	}
}
