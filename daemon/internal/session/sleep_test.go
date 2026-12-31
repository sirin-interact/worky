package session

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/ptytest"
	"github.com/sirin-interact/worky/daemon/internal/termlog"
)

// tick waits until the clock has gone on. On Windows it does so in steps of up
// to 16 ms, and what was a moment ago can have been at the same time.
func tick() {
	for now := time.Now(); time.Since(now) <= 0; {
		time.Sleep(time.Millisecond)
	}
}

func TestSleep(t *testing.T) {
	argv, env := asClaude(t, ptytest.PrintLogin)
	file := filepath.Join(t.TempDir(), "sessions.json")
	m, err := Open(file, termlog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Shutdown() })
	accounts := &logins{root: t.TempDir(), set: "a_1"}
	m.SetAccounts(accounts)
	home := filepath.Join(accounts.root, "accounts", "a_1")
	write := func(path, text string) {
		t.Helper()
		path = filepath.Join(home, path)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(text), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	s, perr := m.Create(protocol.SessionCreateParams{
		Cwd: t.TempDir(), Cols: 100, Rows: 24, Command: append(argv, "--model", "opus", "do this"), Env: env,
	})
	if perr != nil {
		t.Fatal(perr)
	}
	follow(t, s).waitFor("login:<a_1:")
	waitActivity(t, s, protocol.ActivityIdle)

	s.mu.Lock()
	s.info.Title = "Fix the login"
	s.mu.Unlock()
	yes, done, working, id := true, protocol.StateDone, protocol.StateWorking, talk
	settled := protocol.Report{State: &done, Conversation: &id, Settled: &yes}
	report := func(r protocol.Report) {
		t.Helper()
		if perr := m.Report(s.spec.key, r); perr != nil {
			t.Fatal(perr)
		}
	}
	const moment = time.Nanosecond
	awake := func(why string, after time.Duration) {
		t.Helper()
		if m.DozeOff(after); s.Info().Status != protocol.StatusRunning || s.dozing {
			t.Fatalf("%s: put to sleep", why)
		}
	}
	for _, tt := range []struct {
		why      string
		set, end func()
	}{
		{"it has said nothing", func() {}, func() { report(settled) }},
		{"its conversation is not saved", func() {}, func() { write("projects/app/"+talk+".jsonl", "{}\n") }},
		{"something goes on in the background", func() { report(protocol.Report{State: &done}) }, func() { report(settled) }},
		{"it works", func() { report(protocol.Report{State: &working, Settled: &yes}) }, func() { report(settled) }},
		{"its account has reached a limit", func() { report(protocol.Report{State: &done, Settled: &yes, Limited: &yes}) }, func() {
			no := false
			report(protocol.Report{Limited: &no})
		}},
		{"somebody looks at it", func() { s.Shown(1); s.Shown(1); s.Shown(-1) }, func() { s.Shown(-1) }},
		{"there is text that was not sent", func() { s.Typed([]byte("a")) }, func() { s.Typed([]byte("\r")) }},
		{"it can be used from a phone", func() { write("settings.json", `{"remoteControlAtStartup":true}`) }, func() { write("settings.json", "{}") }},
		{"it is being moved", s.restartMu.Lock, s.restartMu.Unlock},
	} {
		tt.set()
		awake(tt.why, moment)
		tt.end()
	}
	awake("it has not rested for long", time.Hour)

	before := s.Info()
	tick()
	m.DozeOff(moment)
	got := waitStatus(t, s, protocol.StatusExited)
	if !got.Asleep || got.ExitCode != nil || got.State == nil || *got.State != done || *got.StateAt != *before.StateAt ||
		got.ActivityAt != before.ActivityAt || got.Conversation != talk || accounts.using() != 0 {
		t.Errorf("asleep it is %+v, %d accounts in use", got, accounts.using())
	}
	m.DozeOff(moment) // which leaves it alone

	// It sleeps through the end of the daemon.
	if perr := m.SetSleepAfter(0); perr != nil {
		t.Fatal(perr)
	}
	m.Shutdown()
	if m, err = Open(file, termlog.Options{}); err != nil {
		t.Fatal(err)
	}
	m.SetAccounts(accounts)
	if after := m.HostInfo().SleepAfter; after == nil || *after != 0 {
		t.Errorf("agents sleep after %v minutes", after)
	}
	s, _ = m.Get(got.ID)
	if !s.Info().Asleep {
		t.Fatal("it does not sleep any more")
	}
	if _, perr := m.Restart(protocol.SessionRestartParams{SessionID: got.ID, Resume: true}); perr != nil {
		t.Fatal(perr)
	}
	follow(t, s).waitFor("args:<--resume " + talk + " --model opus>")
	if got := s.Info(); got.Asleep || got.State != nil || got.Title != "Fix the login" {
		t.Errorf("awake it is %+v", got)
	}
	awake("it has just begun", moment)

	// One that was only looked at has nothing to do still, and rests again.
	key := s.Key()
	if perr := m.Report(key, protocol.Report{Conversation: &id}); perr != nil {
		t.Fatal(perr)
	}
	s.Shown(1)
	waitActivity(t, s, protocol.ActivityIdle)
	awake("somebody looks at it again", moment)
	s.Shown(-1)
	awake("somebody has just looked at it", time.Hour)
	tick()
	m.DozeOff(moment)
	if got := waitStatus(t, s, protocol.StatusExited); !got.Asleep || got.Conversation != talk {
		t.Fatalf("after it was looked at it is %+v", got)
	}
	// Until it begins something. Then it has to say again that it is through.
	if _, perr := m.Restart(protocol.SessionRestartParams{SessionID: got.ID, Resume: true}); perr != nil {
		t.Fatal(perr)
	}
	for _, state := range []protocol.State{working, done} {
		if perr := m.Report(s.Key(), protocol.Report{State: &state, Conversation: &id}); perr != nil {
			t.Fatal(perr)
		}
	}
	waitActivity(t, s, protocol.ActivityIdle)
	awake("something can go on in the background", moment)
}

func TestSleepAfterRange(t *testing.T) {
	m, _ := newManager(t)
	for _, minutes := range []int{-1, maxSleepAfter + 1} {
		if perr := m.SetSleepAfter(minutes); perr == nil || perr.Code != protocol.ErrInvalidRequest {
			t.Errorf("%d minutes: %v", minutes, perr)
		}
	}
	if after := *m.HostInfo().SleepAfter; after != defaultSleepAfter {
		t.Errorf("agents sleep after %d minutes", after)
	}
}

// What the user set in a Claude with a command or a key is gone with it.
func TestAlone(t *testing.T) {
	bypass := []string{"claude", "--dangerously-skip-permissions"}
	const prompt = "<prompt>"
	for _, tt := range []struct {
		keys    string
		command []string
		want    bool
	}{
		{"", nil, false}, {"hello|\r", nil, false}, {"and/or|\r", nil, false}, {"\r", nil, false},
		{"/|m|odel|\r", nil, true}, {"/model opus|\r|hi|\r|" + prompt, nil, true}, {"  /fast|\r", nil, true},
		{"!npm run dev|\r", nil, true}, {"\x1b[200~/fast\x1b[201~|\r", nil, true},
		{"/usage|\r", nil, false}, {"/compact keep the plan|\r", nil, false}, {"/usages|\x7f|\r", nil, false},
		{"/model|\x03|hi|\r", nil, false}, {`/model\|` + "\r", nil, false},
		// Claude was given it to work on.
		{"/simplify|\r|" + prompt, nil, false}, {"/simplify|\r|" + prompt + "|thanks|\r", nil, false},
		{"\x1b[Z", nil, true}, {"\x1b[Z|plan it|\r|" + prompt, nil, false}, {"\x1b[Z|plan it|\r|" + prompt, bypass, true},
		{"plan it|\r|" + prompt, bypass, false}, {"\x1bp", nil, true}, {"\x1bf", nil, false}, {"\x1b[A", nil, false},
	} {
		var got typing
		for _, key := range strings.Split(tt.keys, "|") {
			if key == prompt {
				got.sent()
				continue
			}
			got.add(key, protocol.StateDone)
		}
		if got.alone(tt.command) != tt.want {
			t.Errorf("%q with %v: %+v, want %v", tt.keys, tt.command, got, tt.want)
		}
	}
}

func TestRemoteControlled(t *testing.T) {
	for arg, want := range map[string]bool{
		"--remote-control": true, "--rc": true, "--remote-control=phone": true, "--resume": false,
		"--channels": true, "--channels=plugin:chat@x": true, "--dangerously-load-development-channels": true, "--chrome": false,
	} {
		if got := remoteControlled([]string{"claude", arg}, t.TempDir()); got != want {
			t.Errorf("%s: %v", arg, got)
		}
	}
}
