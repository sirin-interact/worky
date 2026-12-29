package session

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/ptytest"
	"github.com/sirin-interact/worky/daemon/internal/termlog"
)

// logins gives out logins the way the accounts do.
type logins struct {
	mu    sync.Mutex
	root  string // has the directories of the accounts
	set   string // the default
	out   string // one that nobody is signed in to
	gone  bool
	asked []string
	uses  int
}

func (l *logins) Login(argv []string, account, _ string) (Login, *protocol.Error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.asked = append(l.asked, account)
	if l.gone {
		return Login{}, protocolError(protocol.ErrNotFound, "no account %q", account)
	}
	if account == "" && AgentOf(argv[0]) != "" {
		account = l.set
	}
	l.uses++
	return Login{
		Account:   account,
		Env:       map[string]string{"CLAUDE_CONFIG_DIR": filepath.Join(l.root, "accounts", account)},
		Drop:      func(name string) bool { return strings.EqualFold(name, "ANTHROPIC_API_KEY") },
		SignedOut: account != "" && account == l.out,
		Done:      sync.OnceFunc(func() { l.mu.Lock(); l.uses--; l.mu.Unlock() }),
	}, nil
}

func (l *logins) using() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.uses
}

// asClaude makes a program called claude that is the helper.
func asClaude(t *testing.T, mode string) (argv []string, env map[string]string) {
	t.Helper()
	argv, env = ptytest.Command(mode)
	path := filepath.Join(t.TempDir(), "claude")
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	from, err := os.Open(argv[0])
	if err != nil {
		t.Fatal(err)
	}
	defer from.Close()
	to, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o700)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(to, from); err != nil {
		t.Fatal(err)
	}
	if err := to.Close(); err != nil {
		t.Fatal(err)
	}
	return []string{path}, env
}

func TestSessionKeepsItsAccount(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "key")
	argv, env := asClaude(t, ptytest.PrintLogin)
	file := filepath.Join(t.TempDir(), "sessions.json")
	workDir = t.TempDir()
	m, err := Open(file, termlog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Shutdown)
	accounts := &logins{set: "a_1"}
	m.SetAccounts(accounts)
	env["ANTHROPIC_API_KEY"] = "another key"
	s, perr := m.Create(protocol.SessionCreateParams{Cwd: workDir, Cols: 100, Rows: 24, Command: argv, Env: env})
	if perr != nil {
		t.Fatal(perr)
	}
	follow(t, s).waitFor("login:<a_1:>")
	if got := s.Info().Account; got != "a_1" || accounts.using() != 1 {
		t.Errorf("the session has the account %q, %d in use", got, accounts.using())
	}
	end := func() {
		t.Helper()
		s.Input([]byte("exit\r"))
		waitStatus(t, s, protocol.StatusExited)
		if n := accounts.using(); n != 0 {
			t.Errorf("%d in use after the end", n)
		}
	}
	end()

	// It is still the same one when the default has changed.
	accounts.set = "a_2"
	restart := func(p protocol.SessionRestartParams, want string) {
		t.Helper()
		p.SessionID = s.Info().ID
		if _, perr := m.Restart(p); perr != nil {
			t.Fatal(perr)
		}
		if got := s.Info().Account; got != want {
			t.Errorf("after the restart the account is %q, want %q", got, want)
		}
		dir := want
		if dir == "" {
			dir = "accounts"
		}
		follow(t, s).waitFor("login:<" + dir + ":>")
		end()
	}
	restart(protocol.SessionRestartParams{}, "a_1")
	restart(protocol.SessionRestartParams{Command: argv}, "a_1")
	restart(protocol.SessionRestartParams{Account: "a_3"}, "a_3")

	// And when the daemon has started again.
	m.Shutdown()
	if m, err = Open(file, termlog.Options{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Shutdown)
	m.SetAccounts(accounts)
	var ok bool
	if s, ok = m.Get(s.Info().ID); !ok || s.Info().Account != "a_3" {
		t.Fatalf("the session is back with %+v", s.Info())
	}
	restart(protocol.SessionRestartParams{}, "a_3")

	// Another program has no use for the account of the one before.
	shell, _ := ptytest.Command(ptytest.PrintLogin)
	restart(protocol.SessionRestartParams{Command: shell}, "")

	accounts.gone = true
	if _, perr := m.Restart(protocol.SessionRestartParams{SessionID: s.Info().ID, Account: "a_4"}); perr == nil || perr.Code != protocol.ErrNotFound {
		t.Errorf("starting with an account that is gone: %v", perr)
	}
	if got := s.Info(); got.Status != protocol.StatusExited || got.Account != "" {
		t.Errorf("a failed restart left %+v", got)
	}
}

// What was saved before there were accounts ran with the agent's own login.
func TestSessionFromBeforeAccounts(t *testing.T) {
	file := filepath.Join(t.TempDir(), "sessions.json")
	if err := os.WriteFile(file, []byte(`{"sessions":[
		{"id":"s_1","cwd":"/","command":["claude"],"cols":80,"rows":24},{"id":"s_2","cwd":"/","command":["bash"],"shell":true,"cols":80,"rows":24}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := Open(file, termlog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Shutdown)
	for id, want := range map[string]string{"s_1": "claude", "s_2": ""} {
		if s, ok := m.Get(id); !ok || s.Info().Account != want || s.spec.account != want {
			t.Errorf("%s is back with another account than %q", id, want)
		}
	}
}

// A worker of a run gets the account of its project like any other session.
func TestManagedSessionHasAnAccount(t *testing.T) {
	m, _ := newManager(t)
	m.SetAccounts(&logins{set: "a_1"})
	argv, env := asClaude(t, ptytest.PrintLogin)
	s, perr := m.CreateManaged(protocol.SessionCreateParams{Cwd: workDir, Cols: 100, Rows: 24, Command: argv, Env: env}, "s_run", protocol.ManagedSession{RunID: "r"})
	if perr != nil {
		t.Fatal(perr)
	}
	follow(t, s).waitFor("login:<a_1:>")
	if got := s.Info().Account; got != "a_1" {
		t.Errorf("the worker has the account %q", got)
	}
}

func TestNoAccounts(t *testing.T) {
	m, _ := newManager(t)
	argv, env := ptytest.Command(ptytest.Echo)
	_, perr := m.Create(protocol.SessionCreateParams{Cwd: workDir, Cols: 80, Rows: 24, Command: argv, Env: env, Account: "a_1"})
	if perr == nil || perr.Code != protocol.ErrNotFound {
		t.Errorf("an account that nobody knows: %v", perr)
	}
}

func TestAgentOf(t *testing.T) {
	for program, want := range map[string]protocol.Agent{
		"claude": "claude", "CLAUDE.CMD": "claude", filepath.Join("bin", "codex.exe"): "codex", "codex": "codex",
		"gemini": "", "claude-code": "", "bash": "",
	} {
		if got := AgentOf(program); got != want {
			t.Errorf("%s: %q, want %q", program, got, want)
		}
	}
}

func TestLoginLeavesTheRestAlone(t *testing.T) {
	env := []string{"PATH=/bin", "ANTHROPIC_API_KEY=key", "HOME=/me"}
	login := Login{Drop: func(name string) bool { return name == "ANTHROPIC_API_KEY" }}
	if got := login.environ(env); !slices.Equal(got, []string{"PATH=/bin", "HOME=/me"}) || env[1] != "ANTHROPIC_API_KEY=key" {
		t.Errorf("got %v, and %v is left", got, env)
	}
	if got := (Login{}).environ(env); !slices.Equal(got, env) {
		t.Errorf("without an account: %v", got)
	}
}
