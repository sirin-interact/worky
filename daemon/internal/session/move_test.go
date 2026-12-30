package session

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/ptytest"
	"github.com/sirin-interact/worky/daemon/internal/termlog"
)

const talk = "c9724726-2b28-47a1-8958-cc47ca234ec9"

func TestMoveToAnotherAccount(t *testing.T) {
	argv, env := asClaude(t, ptytest.PrintLogin)
	file := filepath.Join(t.TempDir(), "sessions.json")
	workDir = t.TempDir()
	m, err := Open(file, termlog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Shutdown)
	accounts := &logins{root: t.TempDir(), set: "a_1", out: "a_0"}
	m.SetAccounts(accounts)
	transcript := func(account string) string {
		return filepath.Join(accounts.root, "accounts", account, "projects", "app", talk+".jsonl")
	}
	const resumed = "args:<--resume " + talk + " --model opus>"
	write := func(account string) {
		t.Helper()
		path := transcript(account)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte("{}\n"), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	s, perr := m.Create(protocol.SessionCreateParams{
		Cwd: workDir, Cols: 100, Rows: 24, Command: append(argv, "--model", "opus"), Env: env, Name: "login",
	})
	if perr != nil {
		t.Fatal(perr)
	}
	out := follow(t, s)
	out.waitFor("login:<a_1:")
	report := func(r protocol.Report) {
		t.Helper()
		s.mu.Lock()
		key := s.spec.key
		s.mu.Unlock()
		if perr := m.Report(key, r); perr != nil {
			t.Fatal(perr)
		}
	}
	says := func(state protocol.State) {
		t.Helper()
		id := talk
		report(protocol.Report{State: &state, Conversation: &id})
	}
	move := func(to string, force bool) *protocol.Error {
		_, perr := m.Move(protocol.SessionMoveParams{SessionID: s.Info().ID, Account: to, Force: force})
		return perr
	}
	refused := func(what string, perr *protocol.Error, code protocol.ErrorCode) {
		t.Helper()
		if perr == nil || perr.Code != code {
			t.Errorf("%s: %v, want %s", what, perr, code)
		}
		if got := s.Info(); got.Status != protocol.StatusRunning || accounts.using() != 1 {
			t.Fatalf("%s: the session is %+v, %d accounts in use", what, got, accounts.using())
		}
	}

	refused("before Claude said what it talks about", move("a_2", true), protocol.ErrInvalidRequest)
	says(protocol.StateWorking)
	refused("when what was said is nowhere", move("a_2", true), protocol.ErrNotFound)
	s.mu.Lock()
	s.typing.spoken = false
	s.mu.Unlock()
	if got := s.Info().Conversation; got != talk {
		t.Errorf("the conversation is %q", got)
	}
	refused("at work", move("a_2", false), protocol.ErrBusy)
	says(protocol.StateWaiting)
	refused("with a question open", move("a_2", false), protocol.ErrBusy)
	says(protocol.StateDone)
	for deadline := time.Now().Add(waitLimit); s.Info().Activity != protocol.ActivityIdle; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the session never went idle")
		}
	}
	ask := func(q *protocol.SessionQuestion) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.info.Question = q
	}
	ask(&protocol.SessionQuestion{ID: "d_1"})
	refused("with a question to its user", move("a_2", false), protocol.ErrBusy)
	ask(nil)
	s.Typed([]byte("half a sen"))
	refused("with text that was not sent", move("a_2", false), protocol.ErrConflict)
	s.Typed([]byte("tence\r"))
	refused("to an account nobody is signed in to", move("a_0", true), protocol.ErrInvalidRequest)
	refused("to no account", move("", true), protocol.ErrInvalidRequest)
	accounts.mu.Lock()
	accounts.gone = true
	accounts.mu.Unlock()
	refused("to an account that is gone", move("a_2", true), protocol.ErrNotFound)
	accounts.mu.Lock()
	accounts.gone = false
	accounts.mu.Unlock()
	if perr := move("a_1", false); perr != nil || s.Info().Status != protocol.StatusRunning {
		t.Errorf("to the account it has: %v", perr)
	}

	// Nothing has been said yet, so there is nothing to go on with.
	before := s.Info()
	if perr := move("a_2", false); perr != nil {
		t.Fatal(perr)
	}
	out = follow(t, s)
	out.waitFor("args:<--model opus>")
	out.waitFor("login:<a_2:")
	says(protocol.StateWorking)
	write("a_2")
	write("a_3")
	if perr := move("a_3", true); perr != nil {
		t.Fatal(perr)
	}
	out = follow(t, s)
	out.waitFor(resumed)
	out.waitFor("login:<a_3:")
	if !s.process().direct {
		t.Error("the conversation cannot ask its user any more")
	}
	after := s.Info()
	if after.ID != before.ID || after.Name != "login" || after.Account != "a_3" || after.Conversation != talk ||
		!slices.Equal(after.Command, before.Command) || accounts.using() != 1 {
		t.Errorf("after the move the session is %+v, %d accounts in use", after, accounts.using())
	}

	// It can go on after it has ended too, and after the daemon has.
	s.Input([]byte("exit\r"))
	waitStatus(t, s, protocol.StatusExited)
	m.Shutdown()
	if m, err = Open(file, termlog.Options{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Shutdown)
	m.SetAccounts(accounts)
	s, _ = m.Get(before.ID)
	restart := func(p protocol.SessionRestartParams) *protocol.Error {
		p.SessionID = before.ID
		_, perr := m.Restart(p)
		return perr
	}
	if perr := restart(protocol.SessionRestartParams{Resume: true, Command: argv}); perr == nil || perr.Code != protocol.ErrInvalidRequest {
		t.Errorf("going on with another command: %v", perr)
	}
	if perr := restart(protocol.SessionRestartParams{Resume: true}); perr != nil {
		t.Fatal(perr)
	}
	out = follow(t, s)
	out.waitFor(resumed)
	out.waitFor("login:<a_3:")
	out.waitFor("ready")
	s.Input([]byte("exit\r"))
	waitStatus(t, s, protocol.StatusExited)
	if err := os.Remove(transcript("a_3")); err != nil {
		t.Fatal(err)
	}
	if perr := restart(protocol.SessionRestartParams{Resume: true}); perr == nil || perr.Code != protocol.ErrNotFound || accounts.using() != 0 {
		t.Errorf("going on with a conversation that is gone: %v, %d in use", perr, accounts.using())
	}
	if perr := restart(protocol.SessionRestartParams{}); perr != nil {
		t.Fatal(perr)
	}
	out = follow(t, s)
	out.waitFor("args:<--model opus>")
	if got := s.Info().Conversation; got != "" {
		t.Errorf("a fresh start has the conversation %q", got)
	}
}

// Only a Claude that the session itself runs can be started again as part of
// it.
func TestConversationOfAnotherProgram(t *testing.T) {
	m, _ := newManager(t)
	s := startHelper(t, m, ptytest.Echo)
	id := talk
	perr := m.Report(s.spec.key, protocol.Report{Conversation: &id})
	if perr != nil || s.Info().Conversation != "" {
		t.Errorf("%v, and the conversation is %q", perr, s.Info().Conversation)
	}
	if _, perr := m.Move(protocol.SessionMoveParams{SessionID: s.Info().ID, Account: "a_1"}); perr == nil || perr.Code != protocol.ErrInvalidRequest {
		t.Errorf("moving it: %v", perr)
	}
	if _, perr := m.Move(protocol.SessionMoveParams{SessionID: "s_none", Account: "a_1"}); perr == nil || perr.Code != protocol.ErrNotFound {
		t.Errorf("moving nothing: %v", perr)
	}
}

func TestLimited(t *testing.T) {
	m, _ := newManager(t)
	s := startHelper(t, m, ptytest.Echo)
	yes, no, working, done := true, false, protocol.StateWorking, protocol.StateDone
	for i, step := range []struct {
		report protocol.Report
		want   bool
	}{
		{protocol.Report{Limited: &yes}, true},
		{protocol.Report{State: &done}, true},
		{protocol.Report{Limited: &no}, false},
		{protocol.Report{Limited: &yes, State: &done}, true},
		{protocol.Report{State: &working}, false},
		{protocol.Report{Limited: &yes}, true},
	} {
		if perr := m.Report(s.spec.key, step.report); perr != nil {
			t.Fatal(perr)
		}
		if got := s.Info().Limited; got != step.want {
			t.Errorf("step %d: %v", i, got)
		}
	}
	follow(t, s).waitFor("ready")
	s.Input([]byte("exit\r"))
	waitStatus(t, s, protocol.StatusExited)
	if _, perr := m.Restart(protocol.SessionRestartParams{SessionID: s.Info().ID}); perr != nil {
		t.Fatal(perr)
	}
	if s.Info().Limited {
		t.Error("a new start is limited")
	}
}

func TestIsConversation(t *testing.T) {
	for id, want := range map[string]bool{
		talk: true, "": false, "x": false, "-" + talk[1:]: false, "--dangerously-skip-permissions------": false,
		"../../../../../../../../etc/passwd..": false,
	} {
		if got := isConversation(id); got != want {
			t.Errorf("%q: %v", id, got)
		}
	}
	id := "../x"
	m, _ := newManager(t)
	s := startHelper(t, m, ptytest.Echo)
	if perr := m.Report(s.spec.key, protocol.Report{Conversation: &id}); perr == nil || perr.Code != protocol.ErrInvalidRequest {
		t.Errorf("reporting %q: %v", id, perr)
	}
}

// Claude moves the file when it goes to work in another directory.
func TestConversationIn(t *testing.T) {
	home := t.TempDir()
	if conversationIn(home, talk) {
		t.Error("found in nothing")
	}
	for _, name := range []string{filepath.Join("one", "other.jsonl"), filepath.Join("two", talk+".jsonl")} {
		path := filepath.Join(home, "projects", name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, nil, 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	if !conversationIn(home, talk) {
		t.Error("not found in the second project")
	}
}

// What can be wrong must not cost the Claude that runs.
func TestMoveLeavesWhatItCannotStart(t *testing.T) {
	m, _ := newManager(t)
	accounts := &logins{root: t.TempDir(), set: "a_1"}
	m.SetAccounts(accounts)
	argv, env := asClaude(t, ptytest.PrintLogin)
	start := func(cwd string, args ...string) *Session {
		t.Helper()
		s, perr := m.Create(protocol.SessionCreateParams{Cwd: cwd, Cols: 100, Rows: 24, Command: append(slices.Clone(argv), args...), Env: env})
		if perr != nil {
			t.Fatal(perr)
		}
		follow(t, s).waitFor("ready")
		id := talk
		if perr := m.Report(s.spec.key, protocol.Report{Conversation: &id}); perr != nil {
			t.Fatal(perr)
		}
		return s
	}
	refused := func(what string, s *Session, code protocol.ErrorCode) {
		t.Helper()
		_, perr := m.Move(protocol.SessionMoveParams{SessionID: s.Info().ID, Account: "a_2", Force: true})
		if perr == nil || perr.Code != code || s.Info().Status != protocol.StatusRunning {
			t.Errorf("%s: %v, and the session is %s", what, perr, s.Info().Status)
		}
	}
	// Without its file nobody can tell that nothing was said, and the prompt
	// must not be sent again.
	refused("with a prompt", start(workDir, "do it"), protocol.ErrNotFound)
	refused("with an option nobody knows", start(workDir, "--new-option", "value"), protocol.ErrInvalidRequest)
	if runtime.GOOS != "windows" { // which keeps the directory of a program
		gone := t.TempDir()
		s := start(gone)
		if err := os.RemoveAll(gone); err != nil {
			t.Fatal(err)
		}
		refused("without its directory", s, protocol.ErrInvalidRequest)
	}
}

func TestResumeArguments(t *testing.T) {
	for args, want := range map[string]string{
		"":                              "",
		"do it":                         "",
		"--model opus do":               "--model opus",
		"--model=opus --verbose do":     "--model=opus --verbose",
		"--add-dir /a /b --chrome":      "--add-dir /a /b --chrome",
		"--resume abc --effort max":     "--effort max",
		"-c --fork-session -w name":     "",
		"--session-id=x --name one two": "--name one",
		"--dangerously-skip-permissions -- --model opus":    "--dangerously-skip-permissions",
		"--append-system-prompt --short --debug api":        "--append-system-prompt --short --debug",
		"--append-system-prompt-file rules.md --model opus": "--append-system-prompt-file rules.md --model opus",
		"--unknown --model opus":                            "--unknown --model opus",
		"--unknown=x do it":                                 "--unknown=x",
		"--model":                                           "--model",
	} {
		got, err := resumeArguments(strings.Fields(args), talk)
		if want := append([]string{"--resume", talk}, strings.Fields(want)...); err != nil || !slices.Equal(got, want) {
			t.Errorf("%q: %q, %v, want %q", args, got, err, want)
		}
	}
	if got, err := resumeArguments([]string{"--unknown", "value"}, talk); err == nil {
		t.Errorf("a value or a prompt, who knows: %q", got)
	}
}

func TestTyped(t *testing.T) {
	const done, working, waiting = protocol.StateDone, protocol.StateWorking, protocol.StateWaiting
	for keys, want := range map[string]bool{
		"": false, " ": false, "\x7f": false, "\x1b[A": false, "\r": false,
		"a": true, "a|\x1b[A": true, "\r|안": true, "a|\n|b": true, "a|\x15": true,
		"a|\r": false, "a|\r|b": true, "a|\x03": false,
		`a\|` + "\r": true, `a\|` + "\r|b|\r": false,
		"see @ma|\r": true, "see @ma|\r| ok|\r": false, "@a b|\r": false,
		"\x1b[200~one\rtwo\x1b[201~": true, "\x1b[200~one\x1b[201~\r": false, "\x1b[200~one": true,
	} {
		var got typing
		for _, key := range strings.Split(keys, "|") {
			if state := got.add(key, done); state != done {
				t.Errorf("%q gives the state %q", keys, state)
			}
		}
		if got.unsent != want {
			t.Errorf("%q: %+v, want %v", keys, got, want)
		}
	}
	for _, tt := range []struct {
		key    string
		state  protocol.State
		want   protocol.State
		unsent bool
	}{
		{"1", waiting, working, false}, {"\r", waiting, working, false}, {"\x1b", waiting, working, false},
		{"\x1b[Z", waiting, working, false}, {"\x1b[<0;9;9M", waiting, working, false},
		{"\x1b[B", waiting, waiting, false}, {" ", waiting, waiting, false}, {"\x1b[<35;1;1M", waiting, waiting, false},
		// These can end a turn, whatever is in the input.
		{"\x1b", working, "", false}, {"\x03", working, "", false}, {"\x1b", done, done, false},
		// This can be the answer to a question that was not told yet.
		{"1", working, working, false}, {"a", working, working, true}, {"1", done, done, true}, {"12", working, working, true},
	} {
		var got typing
		if state := got.add(tt.key, tt.state); state != tt.want || got.unsent != tt.unsent {
			t.Errorf("%q while %s: %q, %+v", tt.key, tt.state, state, got)
		}
	}
	draft := typing{unsent: true}
	if draft.add("\x03", working); !draft.unsent {
		t.Error("ending a turn takes the text in the input away")
	}
}

// Claude says when it was sent something, which is surer than the keys.
func TestSent(t *testing.T) {
	for keys, want := range map[string]bool{"see @file|\r": false, "a|\r|next": true, "draft": true} {
		var got typing
		for _, key := range strings.Split(keys, "|") {
			got.add(key, protocol.StateDone)
		}
		if got.sent(); got.unsent != want || !got.spoken {
			t.Errorf("%q: %+v, want %v", keys, got, want)
		}
	}
}

// Claude says when it asks, and not when it has the answer.
func TestAnswering(t *testing.T) {
	m, _ := newManager(t)
	argv, env := asClaude(t, ptytest.Echo)
	s, perr := m.Create(protocol.SessionCreateParams{Cwd: workDir, Cols: 80, Rows: 24, Command: argv, Env: env})
	if perr != nil {
		t.Fatal(perr)
	}
	waiting := protocol.StateWaiting
	if perr := m.Report(s.spec.key, protocol.Report{State: &waiting}); perr != nil {
		t.Fatal(perr)
	}
	s.Typed([]byte("\x1b[B"))
	if got := s.Info().State; got == nil || *got != waiting {
		t.Errorf("looking through the answers gives %v", got)
	}
	s.Typed([]byte("\r"))
	if got := s.Info().State; got == nil || *got != protocol.StateWorking {
		t.Errorf("answering gives %v", got)
	}
}

func TestClaudeTellsWhatItDoes(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	matchers := map[string]string{}
	hooks := func(args ...string) []string {
		t.Helper()
		out, remove, err := claudeArguments("claude", args, t.TempDir(), "", false, &claudeHooks{command: "workyd report -hook"})
		if err != nil {
			t.Fatal(err)
		}
		defer remove()
		if slices.Equal(out, args) {
			return nil
		}
		data, err := os.ReadFile(out[1])
		if err != nil || out[0] != "--settings" {
			t.Fatal(out, err)
		}
		var settings struct {
			Hooks map[string][]struct {
				Matcher string
				Hooks   []struct{ Command string }
			}
		}
		if err := json.Unmarshal(data, &settings); err != nil {
			t.Fatal(err)
		}
		for event, groups := range settings.Hooks {
			matchers[event] = groups[len(groups)-1].Matcher
		}
		var commands []string
		for _, group := range settings.Hooks["SessionStart"] {
			for _, hook := range group.Hooks {
				commands = append(commands, hook.Command)
			}
		}
		return commands
	}
	ours := []string{"workyd report -hook"}
	for _, args := range [][]string{{}, {"--model", "opus"}, {"Do what is asked"}} {
		if got := hooks(args...); !slices.Equal(got, ours) {
			t.Errorf("%q: %q", args, got)
		}
	}
	if want := map[string]string{"SessionStart": "", "UserPromptSubmit": "", "Notification": "permission_prompt|elicitation_dialog|elicitation_url_dialog", "Stop": "", "StopFailure": ""}; !maps.Equal(matchers, want) {
		t.Errorf("Claude reports at %v, want %v", matchers, want)
	}
	mine := `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"mine"}]}]}}`
	if got := hooks("--settings", mine); !slices.Equal(got, []string{"mine", ours[0]}) {
		t.Errorf("beside the user's: %q", got)
	}
	for _, args := range [][]string{{"auth", "login"}, {"remote-control"}, {"--settings", "file.json"}} {
		if got := hooks(args...); got != nil {
			t.Errorf("%q: %q", args, got)
		}
	}
}

func TestHookCommand(t *testing.T) {
	m := NewManager(termlog.Options{})
	exe := filepath.Join(t.TempDir(), "workyd")
	if got := m.hookCommand("claude", false); got != "" {
		t.Errorf("with nobody to listen: %q", got)
	}
	m.SetReporting("http://127.0.0.1:1/v1/report/", exe)
	if got, want := m.hookCommand("claude", false), filepath.ToSlash(exe)+" report -hook"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if m.hookCommand("codex", false) != "" || m.hookCommand("claude", true) != "" {
		t.Error("others get it as well")
	}
	m.SetReporting("http://127.0.0.1:1/v1/report/", filepath.Join(filepath.Dir(exe), "김 b", "workyd"))
	if got := m.hookCommand("claude", false); !strings.HasPrefix(got, `"`) || !strings.HasSuffix(got, `김 b/workyd" report -hook`) {
		t.Errorf("a path with a space: %q", got)
	}
}
