package orchestration

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

func TestLastWords(t *testing.T) {
	const claude = "You've hit your 5-hour limit · resets 3:50am (Asia/Seoul)"
	for name, tc := range map[string]struct {
		out, line string
		limited   bool
	}{
		"nothing":      {"", "", false},
		"only control": {"\x1b[?25l\x1b[2J\x1b[H\x1b]0;claude\x07\r\n", "", false},
		"claude":       {"\x1b[?25l\x1b[2J\x1b[m\x1b[H\x1b]0;claude\x07" + claude + "\r\n\x1b[?25h", claude, true},
		"drawn":        {"Working\x1b[2;1HYou've\x1b[1Chit\x1b[1Cyour\x1b[1Cmonthly\x1b[1Cspend\x1b[1Climit\x1b[K", "You've hit your monthly spend limit", true},
		"codex":        {"ERROR: You've hit your usage limit. Upgrade to Pro\r\n\r\ntokens used\r\n1,234\r\n", "ERROR: You've hit your usage limit. Upgrade to Pro", true},
		"spend cap":    {"You hit your spend cap set in your workspace.\n", "You hit your spend cap set in your workspace.", true},
		"other error":  {"reading files\n\x1b[31m오류: 로그인이 필요합니다\x1b[0m\n", "오류: 로그인이 필요합니다", false},
		"long ago":     {"you hit your limit\n1\n2\n3\n4\nfailed\n", "failed", false},
		"other limit":  {"recursion limit reached\n", "recursion limit reached", false},
	} {
		t.Run(name, func(t *testing.T) {
			if line, limited := lastWords([]byte(tc.out)); line != tc.line || limited != tc.limited {
				t.Fatalf("got %q %v", line, limited)
			}
		})
	}
	if line, _ := lastWords([]byte(strings.Repeat("한", 1000))); len(line) > 310 {
		t.Fatalf("kept %d bytes", len(line))
	}
}

func TestUsageLimitHoldsTheRest(t *testing.T) {
	dir := t.TempDir()
	m, err := Open(dir, nil, nil, 2)
	if err != nil {
		t.Fatal(err)
	}
	auto := func(id, agent string) protocol.TaskSpec {
		return protocol.TaskSpec{ID: id, Mode: "auto", Command: []string{agent, "-p", "{task}"}}
	}
	r := newRun(&protocol.RunPlan{ProjectID: "p", Title: "work", Limit: 2, Tasks: []protocol.TaskSpec{
		auto("a", "claude"), auto("b", "claude"), auto("c", "claude"), auto("other", "codex"),
		{ID: "join", Mode: "merge", DependsOn: []string{"a", "b", "c"}},
	}}, filepath.Join(dir, "repo"), "base")
	r.Status = "running"
	if err := m.commit(r, protocol.RunEvent{Kind: "run.create"}, command{}); err != nil {
		t.Fatal(err)
	}
	limited := result{err: errors.New("claude exited with code 1: You've hit your limit"), limited: "claude"}
	a, b := m.claim(), m.claim()
	m.finish(a, limited)
	other := m.claim()
	if other == nil || other.task.ID != "other" {
		t.Fatal("the limit of one agent should hold only its own tasks")
	}
	m.finish(b, limited)
	if m.claim() != nil {
		t.Fatal("started a worker that can only fail")
	}
	m.finish(other, result{err: errors.New("codex exited with code 1")})
	r = m.runs[r.ID]
	if r.Status != "attention" || len(r.Limited) != 1 || task(r, "c").Status != "ready" || task(r, "c").Attempt != nil {
		t.Fatalf("lost the held task: %s", encode(r))
	}
	if m.Busy() {
		t.Fatal("busy with a task that waits for the user")
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}

	// Neither a restart nor the retry of another agent says that it is over.
	m, err = Open(dir, nil, nil, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	send(t, m, "task.retry", target(m.runs[r.ID], "other"))
	if j := m.claim(); j == nil || j.task.ID != "other" || m.claim() != nil {
		t.Fatal("went on without the user")
	} else {
		m.finish(j, result{err: errors.New("codex exited with code 1")})
	}
	send(t, m, "task.retry", target(m.runs[r.ID], "a"))
	first, second := m.claim(), m.claim()
	if first == nil || second == nil || first.task.ID != "a" || second.task.ID != "c" || m.runs[r.ID].Status != "running" {
		t.Fatal("a retry should let the held tasks go on")
	}
	m.finish(first, limited)
	if got := m.runs[r.ID].Limited; len(got) != 1 {
		t.Fatalf("a limit that is still there was forgotten: %v", got)
	}
}

// A real process in a real terminal: what it prints is drawn by the system on
// Windows, and the agent is only known by the name of its program.
func TestUsageLimitOfARealWorker(t *testing.T) {
	m, plan := fixture(t)
	exe, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	claude := filepath.Join(t.TempDir(), "claude")
	if runtime.GOOS == "windows" {
		claude += ".exe"
	}
	if err := os.WriteFile(claude, exe, 0o700); err != nil {
		t.Fatal(err)
	}
	command := append([]string{claude}, helper("limit")[1:]...)
	plan.Limit = 1
	plan.Tasks[0].Command = command
	second := plan.Tasks[0]
	second.ID, second.Outputs = "right", []string{"right"}
	plan.Tasks = append(plan.Tasks, second)
	m.Start()
	r := until(t, m, start(t, m, plan), func(r *protocol.Run) bool { return r.Status == "attention" })
	if left := task(r, "left"); left.Status != "failed" || !strings.HasSuffix(left.Reason, "exited with code 1: You've hit your 5-hour limit · resets 3:50am (Asia/Seoul)") {
		t.Fatalf("reason: %s", encode(left))
	}
	if right := task(r, "right"); right.Status != "ready" || right.Attempt != nil {
		t.Fatalf("not held: %s", encode(right))
	}
}
