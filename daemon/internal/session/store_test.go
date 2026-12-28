package session

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/ptytest"
	"github.com/sirin-interact/worky/daemon/internal/termlog"
)

// openManager opens the sessions kept in file.
func openManager(t *testing.T, file string) *Manager {
	t.Helper()
	m, err := Open(file, termlog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Shutdown)
	return m
}

func waitStatus(t *testing.T, s *Session, want protocol.SessionStatus) protocol.Session {
	t.Helper()
	deadline := time.Now().Add(waitLimit)
	for s.Info().Status != want {
		if time.Now().After(deadline) {
			t.Fatalf("the session never was %q", want)
		}
		time.Sleep(5 * time.Millisecond)
	}
	return s.Info()
}

func TestManagedSessionIsOwnedByItsRun(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "sessions.json")
	m := openManager(t, file)
	cmd, env := ptytest.Command(ptytest.Echo)
	env["WORKY_WORKER_TOKEN"] = "temporary-worker-credential"
	s, err := m.CreateManaged(protocol.SessionCreateParams{
		Cwd: dir, Cols: 80, Rows: 24, Command: cmd, Env: env,
	}, "s_managed", protocol.ManagedSession{RunID: "run", TaskID: "task", AttemptID: "attempt"})
	if err != nil {
		t.Fatal(err)
	}
	follow(t, s).waitFor("ready")
	if err := m.Close("s_managed"); err == nil || err.Code != protocol.ErrInUse {
		t.Fatalf("closed a running worker: %v", err)
	}
	checkFile := func() {
		t.Helper()
		m.save()
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte("s_managed")) || bytes.Contains(data, []byte(env["WORKY_WORKER_TOKEN"])) {
			t.Fatal("managed session or its grant was saved for restart")
		}
	}
	checkFile()
	s.Input([]byte("exit\r"))
	waitStatus(t, s, protocol.StatusExited)
	checkFile()
	if _, err := m.Restart(protocol.SessionRestartParams{SessionID: "s_managed"}); err == nil || err.Code != protocol.ErrInUse {
		t.Fatalf("restarted a managed session: %v", err)
	}
	if err := m.Close("s_managed"); err != nil {
		t.Fatal(err)
	}
}

func TestRestart(t *testing.T) {
	m, _ := newManager(t)
	s := startHelper(t, m, ptytest.Echo)
	out := follow(t, s)
	out.waitFor("ready")
	if _, perr := m.Restart(protocol.SessionRestartParams{SessionID: s.Info().ID}); perr == nil || perr.Code != protocol.ErrInvalidRequest {
		t.Errorf("restarting a running session: %v", perr)
	}

	s.Input([]byte("exit\r"))
	before := waitStatus(t, s, protocol.StatusExited)
	end := s.Log.Head()
	if _, perr := s.Resize("me", "c_1", 100, 40); perr != nil {
		t.Fatal(perr)
	}

	again, perr := m.Restart(protocol.SessionRestartParams{SessionID: before.ID})
	if perr != nil {
		t.Fatal(perr)
	}
	info := s.Info()
	if again != s || info.ID != before.ID || info.Name != before.Name || info.Status != protocol.StatusRunning || info.ExitCode != nil {
		t.Errorf("after the restart: %+v", info)
	}
	// A place in the output of the run before is no place in this one.
	start := s.Log.Open(&end, nil)
	if !start.Reset || start.Cursor.Offset <= end || start.Cols != 100 || start.Rows != 40 {
		t.Errorf("resuming from the run before: %+v", start)
	}
	out = follow(t, s)
	out.waitFor("ready")
	s.Input([]byte("again\r"))
	out.waitFor(`got:"again"`)

	s.Input([]byte("exit\r"))
	waitStatus(t, s, protocol.StatusExited)
	if _, perr := m.Restart(protocol.SessionRestartParams{SessionID: before.ID, Command: []string{"no-such-program"}}); perr == nil || perr.Code != protocol.ErrSpawnFailed {
		t.Errorf("restarting with a missing program: %v", perr)
	}
	if got := s.Info(); got.Status != protocol.StatusExited || !slices.Equal(got.Command, before.Command) {
		t.Errorf("a failed restart left %+v", got)
	}
	if _, perr := m.Restart(protocol.SessionRestartParams{SessionID: "s_none"}); perr == nil || perr.Code != protocol.ErrNotFound {
		t.Errorf("restarting nothing: %v", perr)
	}
}

func TestSessionsOutliveTheDaemon(t *testing.T) {
	workDir = t.TempDir()
	file := filepath.Join(t.TempDir(), "worky", "sessions.json")

	m := openManager(t, file)
	kept := startHelper(t, m, ptytest.Echo)
	kept.Rename("고치기")
	closed := startHelper(t, m, ptytest.Echo)
	follow(t, kept).waitFor("ready")
	m.Close(closed.Info().ID)
	head := kept.Log.Head()
	m.Shutdown()

	m = openManager(t, file)
	list := m.List()
	if len(list) != 1 {
		t.Fatalf("restored %d sessions, want 1: %+v", len(list), list)
	}
	got, want := list[0], kept.Info()
	if got.ID != want.ID || got.Name != "고치기" || got.Cwd != want.Cwd || !slices.Equal(got.Command, want.Command) || got.CreatedAt != want.CreatedAt {
		t.Errorf("restored %+v\nwant %+v", got, want)
	}
	if got.Status != protocol.StatusExited || got.ExitCode != nil || got.Activity != protocol.ActivityIdle {
		t.Errorf("the restored session is %q, exit code %v, %q", got.Status, got.ExitCode, got.Activity)
	}

	s, _ := m.Get(got.ID)
	// A client that kept its place in the lost output has to start over.
	if start := s.Log.Open(&head, nil); !start.Reset || start.Cursor.Offset <= head {
		t.Errorf("resuming from before the daemon went down: %+v", start)
	}
	// The environment it was created with is what makes it the helper.
	if _, perr := m.Restart(protocol.SessionRestartParams{SessionID: got.ID}); perr != nil {
		t.Fatal(perr)
	}
	out := follow(t, s)
	out.waitFor("ready")
	s.Input([]byte("exit\r"))
	waitStatus(t, s, protocol.StatusExited)
	first := s.Log.Head()
	m.Shutdown()

	m = openManager(t, file)
	s, _ = m.Get(got.ID)
	if code := s.Info().ExitCode; code == nil || *code != 3 {
		t.Errorf("the exit code came back as %v, want 3", code)
	}
	if s.Log.Head() <= first {
		t.Errorf("offsets start at %d again, and %d was used", s.Log.Head(), first)
	}
}

func TestOffsetsAreReservedAhead(t *testing.T) {
	m, _ := newManager(t)
	s := startHelper(t, m, ptytest.Echo)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reserveOffsets() {
		t.Error("a new session needs no more offsets")
	}
	s.reserved = s.Log.Head() + offsetReserve/2 - 1
	if !s.reserveOffsets() || s.reserved != s.Log.Head()+offsetReserve {
		t.Errorf("reserved up to %d at %d", s.reserved, s.Log.Head())
	}
}

func TestBrokenFileIsPutAside(t *testing.T) {
	file := filepath.Join(t.TempDir(), "sessions.json")
	if err := os.WriteFile(file, []byte(`{"sessions": [`), 0o600); err != nil {
		t.Fatal(err)
	}
	m := openManager(t, file)
	if got := m.List(); len(got) != 0 {
		t.Errorf("sessions out of a broken file: %+v", got)
	}
	if data, err := os.ReadFile(file + ".bad"); err != nil || string(data) != `{"sessions": [` {
		t.Errorf("the broken file was not kept: %q, %v", data, err)
	}
}

func TestReport(t *testing.T) {
	m, _ := newManager(t)
	m.SetReporting("http://127.0.0.1:1/v1/report/", "/bin/workyd")
	s := startHelper(t, m, ptytest.Echo)
	key := s.spec.key
	if env := m.reportEnv(key); env[envReport] != "http://127.0.0.1:1/v1/report/"+key || env[envDaemon] != "/bin/workyd" {
		t.Errorf("the program gets %v", env)
	}

	state, model := protocol.StateWaiting, " o9\n"
	if perr := m.Report(key, protocol.Report{State: &state, Model: &model}); perr != nil {
		t.Fatal(perr)
	}
	info := s.Info()
	if info.State == nil || *info.State != protocol.StateWaiting || info.StateAt == nil || info.Model != "o9" {
		t.Errorf("after the report: %+v", info)
	}
	// What a report leaves out stays.
	state = protocol.StateWorking
	if perr := m.Report(key, protocol.Report{State: &state}); perr != nil {
		t.Fatal(perr)
	}
	if info := s.Info(); *info.State != protocol.StateWorking || info.Model != "o9" {
		t.Errorf("after the second report: %+v", info)
	}

	bored := protocol.State("bored")
	if perr := m.Report(key, protocol.Report{State: &bored}); perr == nil || perr.Code != protocol.ErrInvalidRequest {
		t.Errorf("an unknown state: %v", perr)
	}
	for _, wrong := range []string{"", "x", key + "x"} {
		if perr := m.Report(wrong, protocol.Report{State: &state}); perr == nil || perr.Code != protocol.ErrNotFound {
			t.Errorf("key %q: %v", wrong, perr)
		}
	}

	none := protocol.StateNone
	if perr := m.Report(key, protocol.Report{State: &none}); perr != nil {
		t.Fatal(perr)
	}
	if info := s.Info(); info.State != nil || info.StateAt != nil || info.Model != "" {
		t.Errorf("after taking the reports back: %+v", info)
	}
	if perr := m.Report(key, protocol.Report{State: &state}); perr != nil {
		t.Fatal(perr)
	}

	s.Input([]byte("exit\r"))
	if info := waitStatus(t, s, protocol.StatusExited); info.State != nil || info.StateAt != nil {
		t.Errorf("an exited program is still %q", *info.State)
	}
	if perr := m.Report(key, protocol.Report{State: &state}); perr == nil || perr.Code != protocol.ErrNotFound {
		t.Errorf("a report for an exited program: %v", perr)
	}
}

func TestWorkingLapsesInSilence(t *testing.T) {
	oldIdle, oldLapse := idleAfter, lapseAfter
	idleAfter, lapseAfter = 50*time.Millisecond, 300*time.Millisecond
	t.Cleanup(func() { idleAfter, lapseAfter = oldIdle, oldLapse })
	m, _ := newManager(t)
	s := startHelper(t, m, ptytest.Echo)
	follow(t, s).waitFor("ready")
	waitActivity(t, s, protocol.ActivityIdle)

	report := func(state protocol.State) {
		t.Helper()
		if perr := m.Report(s.spec.key, protocol.Report{State: &state}); perr != nil {
			t.Fatal(perr)
		}
	}
	// Both when it is quiet already and when it goes quiet afterwards.
	for _, input := range []string{"", "hello\r"} {
		report(protocol.StateWorking)
		s.Input([]byte(input))
		start := time.Now()
		for s.Info().State != nil {
			if time.Since(start) > waitLimit {
				t.Fatalf("after input %q a silent program still works", input)
			}
			time.Sleep(5 * time.Millisecond)
		}
		if took := time.Since(start); took < lapseAfter/2 {
			t.Errorf("after input %q the state lapsed in %v", input, took)
		}
	}
	// A program that waits is silent for as long as it takes.
	report(protocol.StateWaiting)
	time.Sleep(2 * lapseAfter)
	if state := s.Info().State; state == nil || *state != protocol.StateWaiting {
		t.Errorf("a waiting program's state became %v", state)
	}
}

func TestOnlyNames(t *testing.T) {
	for _, tt := range []struct {
		task, program string
		want          bool
	}{
		{"Claude Code", "claude", true},
		{"claude", filepath.Join("bin", "claude.cmd"), true},
		{"Claude Code hooks fixed", "claude", false},
		{"Fix login", "claude", false},
	} {
		if got := onlyNames(tt.task, tt.program); got != tt.want {
			t.Errorf("onlyNames(%q, %q) = %v", tt.task, tt.program, got)
		}
	}
}

func TestTaskOf(t *testing.T) {
	path := "/usr/bin/claude"
	if filepath.Separator == '\\' {
		path = `C:\WINDOWS\system32\cmd.exe - claude`
	}
	for title, want := range map[string]string{
		"✳ 로그인 고치기":   "로그인 고치기",
		"⠂ Fix login": "Fix login",
		"2 tests":     "2 tests",
		"✳ ":          "",
		"":            "",
		path:          "",
	} {
		if got := taskOf(title); got != want {
			t.Errorf("taskOf(%q) = %q, want %q", title, got, want)
		}
	}
}

func TestNoSessionsWhileStopping(t *testing.T) {
	m, _ := newManager(t)
	s := startHelper(t, m, ptytest.Echo)
	follow(t, s).waitFor("ready")
	m.Shutdown()
	argv, env := ptytest.Command(ptytest.Echo)
	if _, perr := m.Create(protocol.SessionCreateParams{Cwd: workDir, Cols: 80, Rows: 24, Command: argv, Env: env}); perr == nil {
		t.Error("a session was made after the last one was ended")
	}
	if _, perr := m.Restart(protocol.SessionRestartParams{SessionID: s.Info().ID}); perr == nil {
		t.Error("a session was restarted after the last one was ended")
	}
	if n := len(m.List()); n != 1 {
		t.Errorf("%d sessions are listed", n)
	}
}

// One session in a directory that does not answer must not keep the others
// from their worktrees, nor new ones from being made.
func TestRelocateGoesOnWithoutTheSlow(t *testing.T) {
	m, _ := newManager(t)
	slow, quick := startHelper(t, m, ptytest.Echo), startHelper(t, m, ptytest.Echo)
	slow.mu.Lock()
	slow.info.Cwd = filepath.Join(workDir, "slow")
	slow.mu.Unlock()
	stuck := make(chan struct{})
	defer close(stuck)
	m.SetWorktreeOf(func(path string) string {
		if filepath.Base(path) == "slow" {
			<-stuck
		}
		return "/tree"
	})
	start := time.Now()
	m.Relocate()
	if took := time.Since(start); took > relocateWait+waitLimit/2 {
		t.Errorf("it waited %v", took)
	}
	if got := quick.Info().Worktree; got == nil || *got != "/tree" {
		t.Errorf("the other session is in %v", got)
	}
	if got := startHelper(t, m, ptytest.Echo).Info().Worktree; got == nil || *got != "/tree" {
		t.Errorf("a new session is in %v", got)
	}
}
