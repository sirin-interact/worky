package session

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/ptytest"
	"github.com/sirin-interact/worky/daemon/internal/termlog"
)

func TestMain(m *testing.M) {
	ptytest.RunHelper()
	os.Exit(m.Run())
}

const waitLimit = 15 * time.Second

// workDir is where the current test's sessions run.
var workDir string

// output collects everything a session printed.
type output struct {
	t      *testing.T
	s      *Session
	cursor termlog.Cursor
	text   strings.Builder
	// deadline, when set, replaces the usual limit on a wait.
	deadline time.Time
}

func follow(t *testing.T, s *Session) *output {
	return &output{t: t, s: s, cursor: s.Log.Open(nil, nil).Cursor}
}

// waitFor reads output until it contains want.
func (o *output) waitFor(want string) {
	o.t.Helper()
	deadline := time.Now().Add(waitLimit)
	if !o.deadline.IsZero() {
		deadline = o.deadline
	}
	for {
		for {
			item, ok := o.s.Log.Next(&o.cursor, nil, 4096)
			if !ok {
				break
			}
			if item.Kind == termlog.Output {
				o.text.Write(item.Data)
			}
		}
		if strings.Contains(o.text.String(), want) {
			return
		}
		if time.Now().After(deadline) {
			o.t.Fatalf("output never contained %q; got %q", want, o.text.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// events records what a Manager emits.
type events struct {
	mu   sync.Mutex
	seen []string
}

func (e *events) record(event string, data any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch d := data.(type) {
	case protocol.SessionResult:
		owner := "-"
		if d.Session.SizeOwner != nil {
			owner = *d.Session.SizeOwner
		}
		e.seen = append(e.seen, event+" "+string(d.Session.Status)+" "+owner)
	default:
		e.seen = append(e.seen, event)
	}
}

func (e *events) waitFor(t *testing.T, want string) {
	t.Helper()
	deadline := time.Now().Add(waitLimit)
	for {
		e.mu.Lock()
		found := slices.Contains(e.seen, want)
		seen := slices.Clone(e.seen)
		e.mu.Unlock()
		if found {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("never saw event %q; got %q", want, seen)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func newManager(t *testing.T) (*Manager, *events) {
	// Made before Shutdown is registered, so it is removed after the sessions
	// running in it are gone.
	workDir = t.TempDir()
	m := NewManager(termlog.Options{})
	t.Cleanup(m.Shutdown)
	ev := &events{}
	m.Subscribe(ev.record)
	return m, ev
}

func startHelper(t *testing.T, m *Manager, mode string) *Session {
	t.Helper()
	argv, env := ptytest.Command(mode)
	s, perr := m.Create(protocol.SessionCreateParams{
		Cwd: workDir, Cols: 80, Rows: 24, Command: argv, Env: env,
	})
	if perr != nil {
		t.Fatalf("create: %v", perr)
	}
	return s
}

func TestSessionRunsAndEchoes(t *testing.T) {
	m, ev := newManager(t)
	s := startHelper(t, m, ptytest.Echo)
	out := follow(t, s)

	ev.waitFor(t, "session.created running -")
	out.waitFor("ready")

	s.Input([]byte("hello\r"))
	out.waitFor(`got:"hello"`)

	// Multi-byte text survives the trip in both directions.
	s.Input([]byte("한글 입력\r"))
	out.waitFor(`got:"한글 입력"`)

	if got := m.List(); len(got) != 1 || got[0].ID != s.Info().ID {
		t.Fatalf("List() = %+v", got)
	}
}

func TestSessionExit(t *testing.T) {
	m, ev := newManager(t)
	s := startHelper(t, m, ptytest.Echo)
	out := follow(t, s)
	out.waitFor("ready")

	s.Input([]byte("exit\r"))
	ev.waitFor(t, "session.updated exited -")

	info := s.Info()
	if info.ExitCode == nil || *info.ExitCode != 3 {
		t.Fatalf("exit code = %v, want 3", info.ExitCode)
	}
	// An exited session stays listed, and input for it is dropped quietly.
	if len(m.List()) != 1 {
		t.Fatalf("exited session is no longer listed")
	}
	s.Input([]byte("ignored\r"))
}

// What a program prints just before it exits is kept, even after a silence.
func TestLastOutputBeforeExit(t *testing.T) {
	m, ev := newManager(t)
	s := startHelper(t, m, ptytest.Echo)
	out := follow(t, s)
	out.waitFor("ready")

	s.Input([]byte(ptytest.LastWordsLine + "\r"))
	ev.waitFor(t, "session.updated exited -")
	// Everything is in the log by the time the session counts as exited.
	out.deadline = time.Now()
	out.waitFor(ptytest.LastWords)
}

// A relative command is looked for in the session's directory.
func TestRelativeCommand(t *testing.T) {
	m, _ := newManager(t)
	argv, env := ptytest.Command(ptytest.Echo)
	dir, file := filepath.Split(argv[0])

	s, perr := m.Create(protocol.SessionCreateParams{
		Cwd: dir, Cols: 80, Rows: 24, Command: []string{"./" + file}, Env: env,
	})
	if perr != nil {
		t.Fatalf("create: %v", perr)
	}
	follow(t, s).waitFor("ready")
}

// Events about one session arrive in the order created, updated, closed, also
// when its process is gone at once.
func TestEventOrder(t *testing.T) {
	m, _ := newManager(t)
	var mu sync.Mutex
	seen := map[string][]string{}
	m.Subscribe(func(event string, data any) {
		mu.Lock()
		defer mu.Unlock()
		switch d := data.(type) {
		case protocol.SessionResult:
			seen[d.Session.ID] = append(seen[d.Session.ID], event)
		case protocol.SessionIDParams:
			seen[d.SessionID] = append(seen[d.SessionID], event)
		}
	})

	argv, env := ptytest.Command(ptytest.Echo)
	var wg sync.WaitGroup
	for range 12 {
		s, perr := m.Create(protocol.SessionCreateParams{Cwd: workDir, Cols: 80, Rows: 24, Command: argv, Env: env})
		if perr != nil {
			t.Fatalf("create: %v", perr)
		}
		wg.Add(2)
		go func() {
			defer wg.Done()
			s.Input([]byte("exit\r"))
			s.Rename("renamed")
			_, _ = s.Resize(s, "c_1", 90, 20)
		}()
		go func() {
			defer wg.Done()
			time.Sleep(time.Duration(len(s.Info().ID)%7) * 10 * time.Millisecond)
			_ = m.Close(s.Info().ID)
		}()
	}
	wg.Wait()
	// Let updates that lost the race against a close show up.
	time.Sleep(200 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 12 {
		t.Fatalf("saw events for %d sessions, want 12", len(seen))
	}
	for id, events := range seen {
		last := len(events) - 1
		for i, event := range events {
			ok := event == protocol.EventSessionUpdated
			if i == 0 {
				ok = event == protocol.EventSessionCreated
			} else if i == last {
				ok = event == protocol.EventSessionClosed
			}
			if !ok {
				t.Fatalf("session %s: events %q", id, events)
			}
		}
	}
}

func TestResizeTakesOwnership(t *testing.T) {
	m, ev := newManager(t)
	s := startHelper(t, m, ptytest.Echo)
	out := follow(t, s)
	out.waitFor("ready")

	first, second := new(int), new(int)
	since, perr := s.Resize(first, "c_1", 100, 30)
	if perr != nil {
		t.Fatalf("resize: %v", perr)
	}
	ev.waitFor(t, "session.updated running c_1")
	if info := s.Info(); info.Cols != 100 || info.Rows != 30 {
		t.Fatalf("size = %dx%d", info.Cols, info.Rows)
	}
	if !s.IsOwner(first) || s.IsOwner(second) {
		t.Fatalf("ownership is wrong after the first resize")
	}
	// The owner may answer queries in output from here on. Resizing again
	// does not move that point.
	if since == 0 || since > s.Log.Head() {
		t.Fatalf("owner since offset %d, log ends at %d", since, s.Log.Head())
	}
	s.Input([]byte("more\r"))
	out.waitFor(`got:"more"`)
	if again, _ := s.Resize(first, "c_1", 101, 30); again != since {
		t.Fatalf("owner since offset %d after a second resize, want %d", again, since)
	}

	// Another client resizing takes over, from where the log ends now.
	taken, perr := s.Resize(second, "c_2", 100, 30)
	if perr != nil {
		t.Fatalf("resize: %v", perr)
	}
	if taken <= since {
		t.Fatalf("second owner since offset %d, first since %d", taken, since)
	}
	ev.waitFor(t, "session.updated running c_2")
	if s.IsOwner(first) || !s.IsOwner(second) {
		t.Fatalf("ownership did not move")
	}

	// Only the owner can release.
	s.Release(first)
	if !s.IsOwner(second) {
		t.Fatalf("a non-owner released the size")
	}
	s.Release(second)
	ev.waitFor(t, "session.updated running -")
	if info := s.Info(); info.SizeOwner != nil || info.Cols != 100 {
		t.Fatalf("after release: %+v", info)
	}

	if _, perr := s.Resize(first, "c_1", 0, 30); perr == nil || perr.Code != protocol.ErrInvalidRequest {
		t.Fatalf("resize to zero columns: %v", perr)
	}
}

func TestCloseSession(t *testing.T) {
	m, ev := newManager(t)
	s := startHelper(t, m, ptytest.Echo)
	follow(t, s).waitFor("ready")
	id := s.Info().ID

	if perr := m.Close(id); perr != nil {
		t.Fatalf("close: %v", perr)
	}
	ev.waitFor(t, "session.closed")
	if _, ok := m.Get(id); ok || len(m.List()) != 0 {
		t.Fatalf("closed session is still known")
	}
	if !s.Closed() {
		t.Fatalf("Closed() = false")
	}
	if perr := m.Close(id); perr == nil || perr.Code != protocol.ErrNotFound {
		t.Fatalf("second close: %v", perr)
	}
}

func TestCreateErrors(t *testing.T) {
	m, _ := newManager(t)
	argv, env := ptytest.Command(ptytest.Echo)
	task, empty, bad := "change a label", "  \n", "a\x00b"

	tests := []struct {
		name   string
		params protocol.SessionCreateParams
		want   protocol.ErrorCode
	}{
		{"missing cwd", protocol.SessionCreateParams{Cwd: "/no/such/dir/anywhere", Cols: 80, Rows: 24, Command: argv, Env: env}, protocol.ErrInvalidRequest},
		{"zero size", protocol.SessionCreateParams{Cwd: workDir, Cols: 0, Rows: 24, Command: argv, Env: env}, protocol.ErrInvalidRequest},
		{"unknown command", protocol.SessionCreateParams{Cwd: workDir, Cols: 80, Rows: 24, Command: []string{"worky-no-such-command"}}, protocol.ErrSpawnFailed},
		{"task in default shell", protocol.SessionCreateParams{Cwd: workDir, Cols: 80, Rows: 24, Task: &task}, protocol.ErrInvalidRequest},
		{"task in explicit shell", protocol.SessionCreateParams{Cwd: workDir, Cols: 80, Rows: 24, Command: []string{"sh"}, Task: &task}, protocol.ErrInvalidRequest},
		{"task with extra flags", protocol.SessionCreateParams{Cwd: workDir, Cols: 80, Rows: 24, Command: []string{"codex", "-m"}, Task: &task}, protocol.ErrInvalidRequest},
		{"empty task", protocol.SessionCreateParams{Cwd: workDir, Cols: 80, Rows: 24, Command: []string{"codex"}, Task: &empty}, protocol.ErrInvalidRequest},
		{"invalid task", protocol.SessionCreateParams{Cwd: workDir, Cols: 80, Rows: 24, Command: []string{"codex"}, Task: &bad}, protocol.ErrInvalidRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, perr := m.Create(tt.params)
			if perr == nil || perr.Code != tt.want {
				t.Fatalf("error = %v, want code %s", perr, tt.want)
			}
		})
	}
	if len(m.List()) != 0 {
		t.Fatalf("a failed create left a session behind")
	}
}

func TestDaemonAnswersDeviceAttributesWithoutAnOwner(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the console host handles the reply itself, so the program never sees it")
	}
	m, _ := newManager(t)
	s := startHelper(t, m, ptytest.AskDeviceAttributes)
	out := follow(t, s)
	out.waitFor("ready")

	// The answer has no line ending. Finish the line to make the helper
	// print what it received.
	s.Input([]byte("\r"))
	out.waitFor(`got:"\x1b[?1;2c"`)
}

func TestBuildEnv(t *testing.T) {
	env := buildEnv([]string{"A=1", "B=2", "=broken", "noequals"}, map[string]string{"B": "3", "C": "4"})
	got := map[string]string{}
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		if _, dup := got[key]; dup {
			t.Fatalf("variable %s appears twice in %q", key, env)
		}
		got[key] = value
	}
	if got["A"] != "1" || got["B"] != "3" || got["C"] != "4" {
		t.Fatalf("env = %q", env)
	}
	if runtime.GOOS != "windows" && got["TERM"] != "xterm-256color" {
		t.Fatalf("TERM = %q", got["TERM"])
	}
	if runtime.GOOS == "windows" {
		return
	}
	if got["LC_CTYPE"] != utf8Locale {
		t.Errorf("without a locale, LC_CTYPE = %q", got["LC_CTYPE"])
	}
	for _, entry := range []string{"LANG=ko_KR.UTF-8", "LC_ALL=C"} {
		if env := buildEnv([]string{"LC_CTYPE=", entry}); slices.Contains(env, "LC_CTYPE="+utf8Locale) {
			t.Errorf("%s was overruled: %q", entry, env)
		}
	}
	if env := buildEnv(nil, map[string]string{"LANG": "ja_JP.eucJP"}); slices.Contains(env, "LC_CTYPE="+utf8Locale) {
		t.Errorf("a client's LANG was overruled: %q", env)
	}
}

// environment notes what it is asked for, and finds a program when it is
// told to look again.
type environment struct {
	touched, updated int
	found            string
}

func (e *environment) Touch() { e.touched++ }
func (e *environment) Update() {
	e.updated++
	os.Setenv("PATH", e.found+string(filepath.ListSeparator)+os.Getenv("PATH"))
}

func TestProgramInstalledAMomentAgo(t *testing.T) {
	t.Setenv("PATH", os.Getenv("PATH")) // puts it back in the end
	m, _ := newManager(t)
	dir, name := t.TempDir(), "worky-new-tool"
	if runtime.GOOS == "windows" {
		name += ".bat"
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\necho hi\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	env := &environment{found: dir}
	m.SetEnvironment(env)
	startHelper(t, m, ptytest.Echo)
	if env.touched != 1 || env.updated != 0 {
		t.Errorf("for a program that is there: %+v", env)
	}
	if _, perr := m.Create(protocol.SessionCreateParams{Cwd: workDir, Cols: 80, Rows: 24, Command: []string{"worky-new-tool"}}); perr != nil {
		t.Errorf("a program installed a moment ago: %v", perr)
	}
	if env.updated != 1 {
		t.Errorf("looked %d times", env.updated)
	}
	if _, perr := m.Create(protocol.SessionCreateParams{Cwd: workDir, Cols: 80, Rows: 24, Command: []string{"no-such-tool"}}); perr == nil || perr.Code != protocol.ErrSpawnFailed {
		t.Errorf("a program that is not there at all: %v", perr)
	}
}

func TestCloseLetsTheProgramFinish(t *testing.T) {
	m, _ := newManager(t)
	s := startHelper(t, m, ptytest.Farewell)
	follow(t, s).waitFor("ready")
	if perr := m.Close(s.Info().ID); perr != nil {
		t.Fatal(perr)
	}
	if data, err := os.ReadFile(filepath.Join(workDir, ptytest.FarewellFile)); err != nil || string(data) != "bye" {
		t.Errorf("the program could not finish: %q, %v", data, err)
	}
}

func TestCloseEndsAProgramThatStays(t *testing.T) {
	m, _ := newManager(t)
	s := startHelper(t, m, ptytest.Stubborn)
	follow(t, s).waitFor("ready")
	s.mu.Lock()
	run := s.run
	s.mu.Unlock()

	start := time.Now()
	if perr := m.Close(s.Info().ID); perr != nil {
		t.Fatal(perr)
	}
	select {
	case <-run.exited:
	default:
		t.Error("the program is still there after its session was closed")
	}
	if took := time.Since(start); took > hangupLimit+closeLimit {
		t.Errorf("closing took %v", took)
	}
}

func TestCloseAfterExit(t *testing.T) {
	m, _ := newManager(t)
	s := startHelper(t, m, ptytest.Echo)
	follow(t, s).waitFor("ready")
	s.Input([]byte("exit\r"))
	waitStatus(t, s, protocol.StatusExited)
	start := time.Now()
	if perr := m.Close(s.Info().ID); perr != nil {
		t.Fatal(perr)
	}
	if took := time.Since(start); took >= hangupLimit {
		t.Errorf("closing a session that is over took %v", took)
	}
}

// A program can leave at once while one it started stays.
func TestCloseEndsWhatTheProgramLeaves(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a console takes everyone in it along")
	}
	m, _ := newManager(t)
	s, perr := m.Create(protocol.SessionCreateParams{Cwd: workDir, Cols: 80, Rows: 24, Command: []string{
		"/bin/sh", "-c", `(trap "" HUP; echo ready; exec sleep 300) & wait`,
	}})
	if perr != nil {
		t.Fatal(perr)
	}
	follow(t, s).waitFor("ready")
	s.mu.Lock()
	run := s.run
	s.mu.Unlock()
	if perr := m.Close(s.Info().ID); perr != nil {
		t.Fatal(perr)
	}
	select {
	case <-run.done:
	default:
		t.Error("the program is still there")
	}
	// The end of the output says that nobody holds the terminal any more.
	select {
	case <-ended(run):
	case <-time.After(waitLimit):
		t.Error("something still holds the terminal")
	}
}

func TestOutputWaitsForAnOwner(t *testing.T) {
	m, _ := newManager(t)
	m.SetHold(time.Hour)

	// Whoever takes the size answers what the program asked at its start.
	s := startHelper(t, m, ptytest.AskCursor)
	time.Sleep(300 * time.Millisecond)
	if head := s.Log.Head(); head != 0 {
		t.Fatalf("%d bytes were logged with nobody there", head)
	}
	since, perr := s.Resize("me", "c_1", 80, 24)
	if perr != nil || since != 0 {
		t.Errorf("the owner answers from %d on, %v", since, perr)
	}
	follow(t, s).waitFor("ready")

	// A program that writes a lot is not waiting for an answer.
	s = startHelper(t, m, ptytest.Echo)
	s.Input([]byte(ptytest.FloodLine + "\r"))
	follow(t, s).waitFor(ptytest.FloodDone)

	// A program that is gone before anyone came has its output kept.
	if runtime.GOOS != "windows" {
		s, perr := m.Create(protocol.SessionCreateParams{Cwd: workDir, Cols: 80, Rows: 24, Command: []string{"/bin/echo", "short"}})
		if perr != nil {
			t.Fatal(perr)
		}
		follow(t, s).waitFor("short")
	}

	m.SetHold(100 * time.Millisecond)
	follow(t, startHelper(t, m, ptytest.Echo)).waitFor("ready")
}

func TestRepaint(t *testing.T) {
	m, _ := newManager(t)
	s := startHelper(t, m, ptytest.Echo)
	out := follow(t, s)
	out.waitFor("ready")

	sizes := func() (rows []uint16) {
		cursor := s.Log.Open(nil, nil).Cursor
		for {
			item, ok := s.Log.Next(&cursor, nil, 1<<16)
			if !ok {
				return rows
			}
			if item.Kind == termlog.Resize {
				rows = append(rows, item.Rows)
			}
		}
	}
	s.Repaint()
	if got := sizes(); len(got) != 0 {
		t.Errorf("a program that is not full-screen was resized to %v", got)
	}
	s.Input([]byte(ptytest.AltScreenLine + "\r"))
	out.waitFor(ptytest.AltScreen)
	s.Repaint()
	// Without output in between, the two are one entry in the log.
	if got := sizes(); len(got) == 0 || got[len(got)-1] != 24 {
		t.Errorf("a full-screen program saw the sizes %v", got)
	}
	if info := s.Info(); info.Rows != 24 || info.Cols != 80 {
		t.Errorf("the session is left at %dx%d", info.Cols, info.Rows)
	}
}

// A program that says something and is gone at once is often one that could
// not start, and what it said is why.
func TestShortPrograms(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("there is no program this short")
	}
	m, _ := newManager(t)
	const rounds = 40
	lost := 0
	for i := range rounds {
		// In two pieces, because the second can go missing where the first
		// does not.
		n := strconv.Itoa(i)
		s, perr := m.Create(protocol.SessionCreateParams{Cwd: workDir, Cols: 80, Rows: 24, Command: []string{
			"/bin/sh", "-c", "echo first-" + n + "; echo second-" + n,
		}})
		if perr != nil {
			t.Fatal(perr)
		}
		waitStatus(t, s, protocol.StatusExited)
		if text := logged(s); !strings.Contains(text, "first-"+n) || !strings.Contains(text, "second-"+n) {
			lost++
		}
		m.Close(s.Info().ID)
	}
	if lost > 0 {
		t.Errorf("the output of %d of %d programs is lost", lost, rounds)
	}
}

// logged returns everything in a session's log.
func logged(s *Session) string {
	var text strings.Builder
	cursor := s.Log.Open(nil, nil).Cursor
	for {
		item, ok := s.Log.Next(&cursor, nil, 1<<16)
		if !ok {
			return text.String()
		}
		text.Write(item.Data)
	}
}

// What a program leaves behind on the terminal does not make it run on.
func TestProgramLeavesSomethingBehind(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a console takes everyone in it along")
	}
	m, _ := newManager(t)
	s, perr := m.Create(protocol.SessionCreateParams{Cwd: workDir, Cols: 80, Rows: 24, Command: []string{
		"/bin/sh", "-c", `trap "" HUP; sleep 30 & echo ready`,
	}})
	if perr != nil {
		t.Fatal(perr)
	}
	start := time.Now()
	waitStatus(t, s, protocol.StatusExited)
	if took := time.Since(start); took > waitLimit/2 {
		t.Errorf("it was over after %v", took)
	}
	if text := logged(s); !strings.Contains(text, "ready") {
		t.Errorf("the log holds %q", text)
	}
	if _, perr := m.Restart(protocol.SessionRestartParams{SessionID: s.Info().ID}); perr != nil {
		t.Errorf("restarting it: %v", perr)
	}
}

// ended returns a channel that is closed when nobody uses the terminal any
// more.
func ended(run *process) <-chan struct{} {
	end := make(chan struct{})
	go func() {
		defer close(end)
		for range run.output {
		}
	}()
	return end
}
