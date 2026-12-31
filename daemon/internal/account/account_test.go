package account

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/session"
)

// agentsAre stands in for the agents.
type agentsAre struct {
	mu        sync.Mutex
	is        map[string]session.Identity // by account
	asked     []string
	signedOut []string
	onSignOut func(login session.Login)
}

func (a *agentsAre) set(id string, is session.Identity) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.is[id] = is
}

func (a *agentsAre) times(id string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for _, asked := range a.asked {
		if asked == id {
			n++
		}
	}
	return n
}

// inProjects has a project for every directory that it names.
type inProjects map[string]string

func (p inProjects) ProjectOf(path string) string { return p[path] }

type fixture struct {
	*Manager
	t      *testing.T
	agents *agentsAre
	claude string // the user's own directories
	codex  string
	o      Options
}

func start(t *testing.T, projects inProjects) *fixture {
	t.Helper()
	root := t.TempDir()
	f := &fixture{t: t, claude: filepath.Join(root, "own claude"), codex: filepath.Join(root, "own codex")}
	for _, dir := range []string{f.claude, f.codex} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)
	t.Setenv(envClaudeHome, f.claude)
	t.Setenv(envCodexHome, f.codex)
	t.Setenv(envCodexState, "")
	f.agents = &agentsAre{is: make(map[string]session.Identity)}
	f.o = Options{
		File: filepath.Join(root, "worky", "accounts.json"), Dir: filepath.Join(root, "worky", "accounts"), Projects: projects,
		Ask: func(_ context.Context, _ protocol.Agent, login session.Login) (session.Identity, error) {
			f.agents.mu.Lock()
			defer f.agents.mu.Unlock()
			f.agents.asked = append(f.agents.asked, login.Account)
			is, ok := f.agents.is[login.Account]
			if !ok {
				return is, errors.New("no answer")
			}
			return is, nil
		},
		SignOut: func(_ context.Context, _ protocol.Agent, login session.Login) error {
			f.agents.mu.Lock()
			defer f.agents.mu.Unlock()
			f.agents.signedOut = append(f.agents.signedOut, login.Account)
			if f.agents.onSignOut != nil {
				f.agents.onSignOut(login)
			}
			return nil
		},
	}
	f.open()
	return f
}

func (f *fixture) open() {
	f.t.Helper()
	m, err := Open(f.o)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(m.Close)
	f.Manager = m
}

func (f *fixture) add(agent protocol.Agent, name string) string {
	f.t.Helper()
	a, perr := f.Add(protocol.AccountAddParams{Agent: agent, Name: name})
	if perr != nil {
		f.t.Fatal(perr)
	}
	return a.ID
}

func (f *fixture) setDefault(agent protocol.Agent, id, project string) *protocol.Error {
	return f.SetDefault(protocol.AccountSetDefaultParams{Agent: agent, AccountID: id, ProjectID: project},
		func(id string) bool { return strings.HasPrefix(id, "p_") })
}

func (f *fixture) login(account, cwd string, argv ...string) session.Login {
	f.t.Helper()
	login, perr := f.Login(argv, account, cwd)
	if perr != nil {
		f.t.Fatal(perr)
	}
	f.t.Cleanup(login.Done)
	return login
}

func (f *fixture) account(id string) protocol.Account {
	f.t.Helper()
	for _, a := range f.List(protocol.AccountListParams{}).Accounts {
		if a.ID == id {
			return a
		}
	}
	f.t.Fatalf("no account %q", id)
	return protocol.Account{}
}

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(text), 0o600)); err != nil {
		t.Fatal(err)
	}
}

func text(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func values(t *testing.T, f format, path string) map[string]any {
	t.Helper()
	v, err := f.decode([]byte(text(t, path)))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func wait(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("never happened: " + what)
		}
	}
}

func wantCode(t *testing.T, what string, perr *protocol.Error, code protocol.ErrorCode) {
	t.Helper()
	if perr == nil || perr.Code != code {
		t.Errorf("%s: %v, want %s", what, perr, code)
	}
}

func TestClaudeAccountSharesAllButTheLogin(t *testing.T) {
	f := start(t, nil)
	put(t, filepath.Join(f.claude, "projects", "app", "one.jsonl"), "one")
	put(t, filepath.Join(f.claude, "skills", "mine", "SKILL.md"), "mine")
	put(t, filepath.Join(f.claude, "skills", "synced", "x", "SKILL.md"), "of the own account")
	put(t, filepath.Join(f.claude, "agents", "reviewer.md"), "reviewer")
	put(t, filepath.Join(f.claude, ".credentials.json"), `{"token":"secret"}`)
	put(t, filepath.Join(f.claude, "settings.json"),
		`{"model":"opus","apiKeyHelper":"key.sh","env":{"ANTHROPIC_API_KEY":"secret","CLAUDE_CODE_OAUTH_TOKEN":"secret","EDITOR":"<vi>"}}`)
	put(t, filepath.Join(f.claude, ".claude.json"),
		`{"hasCompletedOnboarding":true,"numStartups":7,"oauthAccount":{"emailAddress":"me"},"primaryApiKey":"secret",
		"mcpServers":{"docs":{"command":"docs"}},"projects":{"/app":{"hasTrustDialogAccepted":true,"lastCost":3},"/other":{"lastCost":4}}}`)

	id := f.add(protocol.AgentClaude, "Work")
	home := filepath.Join(f.Dir, id)
	if got := text(t, filepath.Join(home, "projects", "app", "one.jsonl")); got != "one" {
		t.Errorf("the conversation is %q", got)
	}
	put(t, filepath.Join(home, "projects", "app", "two.jsonl"), "two")
	if got := text(t, filepath.Join(f.claude, "projects", "app", "two.jsonl")); got != "two" {
		t.Errorf("the account's conversation is %q", got)
	}
	if text(t, filepath.Join(home, "skills", "mine", "SKILL.md")) != "mine" || text(t, filepath.Join(home, "agents", "reviewer.md")) != "reviewer" {
		t.Error("what the user has set up is not there")
	}
	for _, private := range []string{".credentials.json", filepath.Join("skills", "synced")} {
		if _, err := os.Lstat(filepath.Join(home, private)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is in the account: %v", private, err)
		}
	}
	if got, want := text(t, filepath.Join(home, "CLAUDE.md")), "@"+strings.ReplaceAll(filepath.ToSlash(f.claude), " ", `\ `)+"/CLAUDE.md\n"; got != want {
		t.Errorf("CLAUDE.md is %q, want %q", got, want)
	}
	if got := text(t, filepath.Join(home, "settings.json")); strings.Contains(got, "secret") || strings.Contains(got, "key.sh") || !strings.Contains(got, "<vi>") {
		t.Errorf("the settings are %s", got)
	}
	state := values(t, asJSON, filepath.Join(home, ".claude.json"))
	want := map[string]any{
		"hasCompletedOnboarding": true,
		"mcpServers":             map[string]any{"docs": map[string]any{"command": "docs"}},
		"projects":               map[string]any{"/app": map[string]any{"hasTrustDialogAccepted": true}},
	}
	if !reflect.DeepEqual(state, want) {
		t.Errorf(".claude.json has %v, want %v", state, want)
	}

	login := f.login(id, "", "claude")
	if login.Account != id || login.Env[envClaudeHome] != home {
		t.Errorf("the login is %+v", login)
	}
	for _, name := range []string{"ANTHROPIC_API_KEY", "Anthropic_Auth_Token", "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK"} {
		if !login.Drop(name) {
			t.Errorf("%s stays", name)
		}
	}
	for _, name := range []string{"PATH", "ANTHROPIC_MODEL", "OPENAI_API_KEY", "CLAUDE_CODE_USE_POWERSHELL_TOOL"} {
		if login.Drop(name) {
			t.Errorf("%s is dropped", name)
		}
	}
}

func TestSettingsFollowTheUser(t *testing.T) {
	f := start(t, nil)
	own := filepath.Join(f.claude, "settings.json")
	put(t, own, `{"model":"opus","theme":"dark","permissions":{"allow":["Read"],"deny":["Bash"]}}`)
	id := f.add(protocol.AgentClaude, "")
	copied := filepath.Join(f.Dir, id, "settings.json")

	put(t, copied, `{"model":"haiku","theme":"dark","permissions":{"allow":["Read"],"deny":["Bash"]},"here":12345678901234567}`)
	put(t, own, `{"model":"sonnet","permissions":{"allow":["Read","Edit"],"deny":["Bash"]},"new":true}`)
	f.login(id, "", "claude")
	want, _ := asJSON.decode([]byte(`{"model":"haiku","permissions":{"allow":["Read","Edit"],"deny":["Bash"]},"new":true,"here":12345678901234567}`))
	if got := values(t, asJSON, copied); !reflect.DeepEqual(got, want) {
		t.Errorf("the settings are %v, want %v", got, want)
	}

	// A file nobody can read changes nothing, and the session starts.
	put(t, own, `{"model":`)
	f.login(id, "", "claude")
	if got := values(t, asJSON, copied); !reflect.DeepEqual(got, want) {
		t.Errorf("after a broken file the settings are %v, want %v", got, want)
	}

	// Skills come and go with the user's.
	skill := filepath.Join(f.claude, "skills", "late")
	put(t, filepath.Join(skill, "SKILL.md"), "late")
	f.login(id, "", "claude")
	linked := filepath.Join(f.Dir, id, "skills", "late")
	// An installer may have linked one that is kept elsewhere.
	elsewhere := filepath.Join(filepath.Dir(f.claude), "installed")
	put(t, filepath.Join(elsewhere, "SKILL.md"), "installed")
	installed := filepath.Join(f.Dir, id, "skills", "installed")
	if err := link(elsewhere, installed); err != nil {
		t.Fatal(err)
	}
	if text(t, filepath.Join(linked, "SKILL.md")) != "late" {
		t.Error("the new skill is not there")
	}
	if err := os.RemoveAll(skill); err != nil {
		t.Fatal(err)
	}
	f.login(id, "", "claude")
	if _, err := os.Lstat(linked); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the skill that is gone is still there: %v", err)
	}
	if text(t, filepath.Join(installed, "SKILL.md")) != "installed" {
		t.Error("the installed skill is gone")
	}
}

func TestStateFollowsBesideAClaudeThatRuns(t *testing.T) {
	f := start(t, nil)
	own := filepath.Join(f.claude, ".claude.json")
	put(t, own, `{"mcpServers":{"one":{}}}`)
	id := f.add(protocol.AgentClaude, "")
	state := filepath.Join(f.Dir, id, ".claude.json")
	servers := func() int {
		m, _ := values(t, asJSON, state)["mcpServers"].(map[string]any)
		return len(m)
	}
	f.login(id, "", "claude")
	put(t, own, `{"mcpServers":{"one":{},"two":{}}}`)

	lock := state + ".lock"
	if err := os.Mkdir(lock, 0o700); err != nil {
		t.Fatal(err)
	}
	f.login(id, "", "claude")
	if n := servers(); n != 1 {
		t.Errorf("%d servers written while Claude has the file", n)
	}
	// Whoever left it is gone.
	old := time.Now().Add(-time.Minute)
	if err := os.Chtimes(lock, old, old); err != nil {
		t.Fatal(err)
	}
	f.login(id, "", "claude")
	if n := servers(); n != 2 {
		t.Errorf("%d servers, want 2", n)
	}
	if _, err := os.Lstat(lock); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the lock is still there: %v", err)
	}
}

func TestCodexAccount(t *testing.T) {
	f := start(t, nil)
	own := filepath.Join(f.codex, "config.toml")
	put(t, own, "# mine\nmodel = \"gpt\"\nforced_login_method = \"api\"\nmodel_provider = \"else\"\n[projects.\"/app\"]\ntrust_level = \"trusted\"\n")
	put(t, filepath.Join(f.codex, "deep.config.toml"), "model = \"deep\"\nmodel_provider = \"else\"\n")
	put(t, filepath.Join(f.codex, "auth.json"), "secret")
	put(t, filepath.Join(f.codex, "AGENTS.md"), "first")
	put(t, filepath.Join(f.codex, "sessions", "2026", "rollout.jsonl"), "one")
	id := f.add(protocol.AgentCodex, "")
	home := filepath.Join(f.Dir, id)
	if _, err := os.Lstat(filepath.Join(home, "auth.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the login is in the account: %v", err)
	}
	if text(t, filepath.Join(home, "sessions", "2026", "rollout.jsonl")) != "one" || text(t, filepath.Join(home, "AGENTS.md")) != "first" {
		t.Error("what the user has is not there")
	}
	copied := filepath.Join(home, "config.toml")
	trusted := map[string]any{"trust_level": "trusted"}
	want := map[string]any{"model": "gpt", "projects": map[string]any{"/app": trusted}}
	if got := values(t, asTOML, copied); !reflect.DeepEqual(got, want) {
		t.Errorf("the settings are %v, want %v", got, want)
	}

	if got := values(t, asTOML, filepath.Join(home, "deep.config.toml")); !reflect.DeepEqual(got, map[string]any{"model": "deep"}) {
		t.Errorf("the profile is %v", got)
	}

	// Codex notes in its own file which directories are trusted.
	put(t, copied, text(t, copied)+"\n[projects.\"/here\"]\ntrust_level = \"trusted\"\n")
	put(t, own, "model = \"gpt-next\"\n[projects.\"/app\"]\ntrust_level = \"trusted\"\n[projects.\"/new\"]\ntrust_level = \"trusted\"\n")
	put(t, filepath.Join(f.codex, "AGENTS.md"), "second")
	login := f.login(id, "", "codex")
	want = map[string]any{"model": "gpt-next", "projects": map[string]any{"/app": trusted, "/here": trusted, "/new": trusted}}
	if got := values(t, asTOML, copied); !reflect.DeepEqual(got, want) {
		t.Errorf("the settings are %v, want %v", got, want)
	}
	if got := text(t, filepath.Join(home, "AGENTS.md")); got != "second" {
		t.Errorf("AGENTS.md is %q", got)
	}
	put(t, filepath.Join(home, "AGENTS.md"), "for this account")
	put(t, filepath.Join(f.codex, "AGENTS.md"), "third")
	f.login(id, "", "codex")
	if got := text(t, filepath.Join(home, "AGENTS.md")); got != "for this account" {
		t.Errorf("AGENTS.md of the account is %q", got)
	}
	if login.Env[envCodexHome] != home || login.Env[envCodexState] != f.codex || !login.Drop("CODEX_API_KEY") || login.Drop("OPENAI_API_KEY") {
		t.Errorf("the login is %+v", login)
	}
}

func TestRemoveLeavesWhatIsTheUsers(t *testing.T) {
	f := start(t, nil)
	conversation := filepath.Join(f.claude, "projects", "app", "one.jsonl")
	skill := filepath.Join(f.claude, "skills", "mine", "SKILL.md")
	put(t, conversation, "one")
	put(t, skill, "mine")
	id := f.add(protocol.AgentClaude, "Work")
	home := filepath.Join(f.Dir, id)
	put(t, filepath.Join(home, ".credentials.json"), "login")
	usage, err := UsageFile(os.Getenv("HOME"), id)
	if err != nil {
		t.Fatal(err)
	}
	put(t, usage, "{}")
	if perr := errors.Join(asError(f.setDefault(protocol.AgentClaude, id, "")), asError(f.setDefault(protocol.AgentClaude, id, "p_1"))); perr != nil {
		t.Fatal(perr)
	}
	remove := func() *protocol.Error { return f.Remove(protocol.AccountRemoveParams{AccountID: id}) }

	login, perr := f.Login([]string{"claude"}, id, "")
	if perr != nil {
		t.Fatal(perr)
	}
	wantCode(t, "removing an account in use", remove(), protocol.ErrInUse)
	login.Done()
	// One that sleeps goes on with it when it wakes, and one whose program is
	// just gone may be about to sleep.
	for _, s := range []protocol.Session{
		{Account: id, Status: protocol.StatusExited, Asleep: true}, {Account: id, Status: protocol.StatusRunning},
	} {
		f.SetSessions(func() []protocol.Session { return []protocol.Session{s} })
		wantCode(t, "removing the account of one that sleeps", remove(), protocol.ErrInUse)
	}
	f.SetSessions(func() []protocol.Session {
		return []protocol.Session{{Account: id, Status: protocol.StatusExited}, {Account: "claude", Status: protocol.StatusExited, Asleep: true}}
	})

	f.agents.onSignOut = func(login session.Login) {
		if _, err := os.Stat(filepath.Join(login.Env[envClaudeHome], ".credentials.json")); err != nil {
			t.Errorf("there was no login left to sign out of: %v", err)
		}
		if _, perr := f.Login([]string{"claude"}, id, ""); perr == nil || perr.Code != protocol.ErrNotFound {
			t.Errorf("a session starts with an account that is being removed: %v", perr)
		}
	}
	if perr := remove(); perr != nil {
		t.Fatal(perr)
	}
	if !slices.Equal(f.agents.signedOut, []string{id}) {
		t.Errorf("signed out of %v", f.agents.signedOut)
	}
	for _, gone := range []string{home, usage} {
		if _, err := os.Lstat(gone); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is still there: %v", gone, err)
		}
	}
	if text(t, conversation) != "one" || text(t, skill) != "mine" {
		t.Error("something of the user's was removed")
	}
	if list := f.List(protocol.AccountListParams{}); len(list.Accounts) != 2 || len(list.Defaults) != 0 || len(list.Projects) != 0 {
		t.Errorf("left: %+v", list)
	}
	wantCode(t, "removing it again", remove(), protocol.ErrNotFound)
	id = string(protocol.AgentClaude)
	wantCode(t, "removing the own login", remove(), protocol.ErrInvalidRequest)
}

func asError(perr *protocol.Error) error {
	if perr == nil {
		return nil
	}
	return perr
}

func TestRemoveKeepsWhatOnlyTheAccountHas(t *testing.T) {
	f := start(t, nil)
	id := f.add(protocol.AgentCodex, "")
	sessions := filepath.Join(f.Dir, id, "sessions")
	remove := func(force bool) *protocol.Error {
		return f.Remove(protocol.AccountRemoveParams{AccountID: id, Force: force})
	}
	if err := os.Remove(sessions); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(sessions, "only.jsonl"), "only")
	_, perr := f.Login([]string{"codex"}, id, "")
	wantCode(t, "starting without sharing", perr, protocol.ErrIO)
	// A shell starts all the same, and its agents have no other login.
	if perr := f.setDefault(protocol.AgentCodex, id, ""); perr != nil {
		t.Fatal(perr)
	}
	if shell := f.login("", "", "bash"); shell.Env[envCodexHome] != filepath.Join(f.Dir, id) {
		t.Errorf("a shell gets %+v", shell)
	}
	wantCode(t, "removing conversations", remove(false), protocol.ErrNotEmpty)
	if text(t, filepath.Join(sessions, "only.jsonl")) != "only" || len(f.agents.signedOut) != 0 {
		t.Error("something happened to an account that stays")
	}
	// How far it came is not known, so the agent is asked.
	wait(t, "asked again", func() bool { return f.agents.times(id) > 0 })
	if perr := remove(true); perr != nil {
		t.Errorf("removing them on purpose: %v", perr)
	}

	id = f.add(protocol.AgentClaude, "")
	put(t, filepath.Join(f.Dir, id, "CLAUDE.md"), "for this account")
	put(t, filepath.Join(f.claude, "skills", "twice", "SKILL.md"), "the user's")
	put(t, filepath.Join(f.Dir, id, "skills", "twice", "SKILL.md"), "the account's")
	perr = remove(false)
	wantCode(t, "removing instructions", perr, protocol.ErrNotEmpty)
	if perr != nil && (!strings.Contains(perr.Message, "CLAUDE.md") || !strings.Contains(perr.Message, "twice")) {
		t.Errorf("not everything is named: %v", perr)
	}
	for _, name := range []string{"CLAUDE.md", "settings.json", filepath.Join("skills", "twice")} {
		if err := os.RemoveAll(filepath.Join(f.Dir, id, name)); err != nil {
			t.Fatal(err)
		}
	}
	// An account that has lost them gets the user's again.
	put(t, filepath.Join(f.claude, "settings.json"), `{"cleanupPeriodDays":3650}`)
	f.login(id, "", "claude").Done()
	if err := os.Remove(filepath.Join(f.Dir, id, "settings.json")); err != nil {
		t.Fatal(err)
	}
	f.login(id, "", "claude").Done()
	if !strings.Contains(text(t, filepath.Join(f.Dir, id, "settings.json")), "3650") || !strings.HasPrefix(text(t, filepath.Join(f.Dir, id, "CLAUDE.md")), "@") {
		t.Error("the settings or the instructions are not back")
	}
	// A skill that was made in the account is one of the user's.
	put(t, filepath.Join(f.Dir, id, "skills", "made", "SKILL.md"), "made")
	put(t, filepath.Join(f.Dir, id, "skills", "synced", "x", "SKILL.md"), "of the account")
	put(t, filepath.Join(f.Dir, id, "agents", "made.md"), "made")
	if perr := remove(false); perr != nil {
		t.Fatal(perr)
	}
	if text(t, filepath.Join(f.claude, "skills", "made", "SKILL.md")) != "made" || text(t, filepath.Join(f.claude, "agents", "made.md")) != "made" {
		t.Error("what was made in the account is gone")
	}
	if _, err := os.Stat(filepath.Join(f.claude, "skills", "synced")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the skills of the account are among the user's: %v", err)
	}
}

// One start without the user's settings would have Claude clear away
// conversations that they keep for longer.
func TestNoAccountWithoutTheSettings(t *testing.T) {
	f := start(t, nil)
	own := filepath.Join(f.claude, "settings.json")
	put(t, own, `{"cleanupPeriodDays": }`)
	_, perr := f.Add(protocol.AccountAddParams{Agent: protocol.AgentClaude})
	wantCode(t, "adding an account", perr, protocol.ErrIO)
	if left, err := os.ReadDir(f.Dir); err != nil || len(left) != 0 {
		t.Errorf("left behind: %v, %v", left, err)
	}
	put(t, own, "\uFEFF"+`{"cleanupPeriodDays": 3650}`)
	id := f.add(protocol.AgentClaude, "")
	if got := text(t, filepath.Join(f.Dir, id, "settings.json")); !strings.Contains(got, "3650") {
		t.Errorf("the settings are %s", got)
	}
}

func TestWhichAccountASessionGets(t *testing.T) {
	f := start(t, inProjects{"/one": "p_1", "/two": "p_2"})
	work, home := f.add(protocol.AgentClaude, "Work"), f.add(protocol.AgentClaude, "Home")
	codex := f.add(protocol.AgentCodex, "")
	check := func(what, want, account, cwd string, argv ...string) session.Login {
		t.Helper()
		login := f.login(account, cwd, argv...)
		if login.Account != want {
			t.Errorf("%s: %q, want %q", what, login.Account, want)
		}
		return login
	}
	if login := check("with no default", "claude", "", "/one", "claude"); len(login.Env) != 0 || login.Drop != nil {
		t.Errorf("the own login changes the environment: %+v", login)
	}
	for _, perr := range []*protocol.Error{
		f.setDefault(protocol.AgentClaude, home, ""), f.setDefault(protocol.AgentClaude, work, "p_1"),
		f.setDefault(protocol.AgentClaude, "claude", "p_2"), f.setDefault(protocol.AgentCodex, codex, "p_1"),
	} {
		if perr != nil {
			t.Fatal(perr)
		}
	}
	check("elsewhere", home, "", "/else", "claude.exe")
	check("in the project", work, "", "/one", filepath.Join("/bin", "claude"))
	check("in the project with the own login", "claude", "", "/two", "claude")
	check("by name", home, home, "/one", "claude")
	check("the other agent", codex, "", "/one", "codex")

	shell := check("a shell", "", "", "/one", "bash")
	if shell.Env[envClaudeHome] != filepath.Join(f.Dir, work) || shell.Env[envCodexHome] != filepath.Join(f.Dir, codex) || shell.Drop != nil {
		t.Errorf("a shell gets %+v", shell)
	}
	shell = check("a shell with an account", home, home, "/one", "bash")
	if shell.Env[envClaudeHome] != filepath.Join(f.Dir, home) || shell.Env[envCodexHome] != filepath.Join(f.Dir, codex) ||
		!shell.Drop("ANTHROPIC_API_KEY") || shell.Drop("CODEX_API_KEY") {
		t.Errorf("a shell with an account gets %+v", shell)
	}

	_, perr := f.Login([]string{"codex"}, work, "")
	wantCode(t, "an account of the other agent", perr, protocol.ErrInvalidRequest)
	_, perr = f.Login([]string{"claude"}, "a_0000000000000000", "")
	wantCode(t, "no such account", perr, protocol.ErrNotFound)
	wantCode(t, "a default of the other agent", f.setDefault(protocol.AgentCodex, work, ""), protocol.ErrInvalidRequest)
	wantCode(t, "a default for no project", f.setDefault(protocol.AgentClaude, work, "gone"), protocol.ErrNotFound)

	// What was set is there after the daemon has started again.
	before := f.List(protocol.AccountListParams{})
	f.Close()
	f.open()
	if after := f.List(protocol.AccountListParams{}); !reflect.DeepEqual(after.Defaults, before.Defaults) || !reflect.DeepEqual(after.Projects, before.Projects) || len(after.Accounts) != 5 {
		t.Errorf("after a restart %+v, want %+v", after, before)
	}
	f.ForgetProject("p_1")
	if perr := f.setDefault(protocol.AgentClaude, "", "p_2"); perr != nil {
		t.Fatal(perr)
	}
	check("once the project's default is gone", home, "", "/one", "claude")
	if list := f.List(protocol.AccountListParams{}); len(list.Projects) != 0 {
		t.Errorf("defaults of projects are left: %v", list.Projects)
	}
}

func TestSigningIn(t *testing.T) {
	f := start(t, nil)
	var mu sync.Mutex
	var last protocol.AccountListResult
	note := func(event string, data any) {
		mu.Lock()
		defer mu.Unlock()
		last = data.(protocol.AccountListResult)
	}
	defer f.Subscribe(note)()
	seen := func(id string, want protocol.AccountState) func() bool {
		return func() bool {
			mu.Lock()
			defer mu.Unlock()
			return slices.ContainsFunc(last.Accounts, func(a protocol.Account) bool { return a.ID == id && a.State == want })
		}
	}

	f.agents.set("claude", session.Identity{SignedIn: true, Email: "own@example.com", Plan: "max"})
	if a := f.account("claude"); a.State != protocol.AccountUnknown || !a.Own {
		t.Errorf("before anybody asked: %+v", a)
	}
	wait(t, "the own login is known", seen("claude", protocol.AccountSignedIn))
	if a := f.account("claude"); a.Email != "own@example.com" || a.Plan != "max" {
		t.Errorf("the own login is %+v", a)
	}

	id := f.add(protocol.AgentClaude, "")
	a := f.account(id)
	if a.State != protocol.AccountSignedOut {
		t.Errorf("a new account is %+v", a)
	}
	login, perr := f.Login(a.SignIn, id, "")
	if perr != nil {
		t.Fatal(perr)
	}
	f.agents.set(id, session.Identity{SignedIn: true, Email: "work@example.com"})
	login.Done()
	login.Done()
	wait(t, "signed in", seen(id, protocol.AccountSignedIn))

	// An agent that ends says nothing about the login. Every ask is over once
	// the accounts are closed.
	login, _ = f.Login([]string{"claude"}, id, "")
	login.Done()
	f.Close()
	if n := f.agents.times(id); n != 1 {
		t.Errorf("asked %d times", n)
	}
	f.open()
	defer f.Subscribe(note)()
	f.agents.set(id, session.Identity{})
	f.List(protocol.AccountListParams{Check: true})
	wait(t, "signed out", seen(id, protocol.AccountSignedOut))
	if a := f.account(id); a.Email != "work@example.com" {
		t.Errorf("whose login has ended is not told: %+v", a)
	}

	f.Close()
	f.open()
	if a := f.account(id); a.State != protocol.AccountSignedOut || a.Email != "work@example.com" {
		t.Errorf("after a restart: %+v", a)
	}
}

func TestNames(t *testing.T) {
	f := start(t, nil)
	id := f.add(protocol.AgentClaude, "  Work ")
	if a := f.account(id); a.Name != "Work" {
		t.Errorf("the name is %q", a.Name)
	}
	if perr := f.Rename(protocol.AccountRenameParams{AccountID: id, Name: "일"}); perr != nil || f.account(id).Name != "일" {
		t.Errorf("after renaming: %v, %+v", perr, f.account(id))
	}
	wantCode(t, "a name of two lines", f.Rename(protocol.AccountRenameParams{AccountID: id, Name: "a\nb"}), protocol.ErrInvalidRequest)
	wantCode(t, "the own login", f.Rename(protocol.AccountRenameParams{AccountID: "codex", Name: "x"}), protocol.ErrInvalidRequest)
	_, perr := f.Add(protocol.AccountAddParams{Agent: "gemini"})
	wantCode(t, "an agent without accounts", perr, protocol.ErrInvalidRequest)
}

// The ID in the file becomes the name of a directory that is removed.
func TestFileWithStrangeAccounts(t *testing.T) {
	f := start(t, nil)
	put(t, f.o.File, `{"accounts":[null,{"id":"../..","agent":"claude"},{"id":"claude","agent":"claude"},{"id":"a_00000000000000zz","agent":"claude"},
		{"id":"a_0123456789abcdef","agent":"other"},{"id":"a_0123456789abcdef","agent":"codex"},{"id":"a_0123456789abcdef","agent":"claude"}],
		"defaults":{"claude":"a_0123456789abcdef","codex":"a_0123456789abcdef"},"projects":{"p_1":{"claude":"gone"}}}`)
	f.open()
	list := f.List(protocol.AccountListParams{})
	if len(list.Accounts) != 3 || list.Accounts[2].Agent != protocol.AgentCodex || len(list.Projects) != 0 ||
		!reflect.DeepEqual(list.Defaults, map[string]string{"codex": "a_0123456789abcdef"}) {
		t.Errorf("read %+v", list)
	}
}

// A daemon that is started from a session has the session's variables.
func TestDaemonStartedFromASession(t *testing.T) {
	f := start(t, nil)
	id := f.add(protocol.AgentClaude, "")
	ForgetInherited()
	if os.Getenv(envClaudeHome) != f.claude || os.Getenv(envCodexHome) != f.codex {
		t.Error("the user's own directories are forgotten")
	}
	t.Setenv(envClaudeHome, filepath.Join(f.Dir, id))
	ForgetInherited()
	if dir := os.Getenv(envClaudeHome); dir != "" {
		t.Errorf("the account passes for the user's own: %s", dir)
	}
	if os.Getenv(envCodexHome) != f.codex {
		t.Error("the wrong variable was changed")
	}
}

func TestMerge(t *testing.T) {
	type m = map[string]any
	for name, c := range map[string]struct{ before, theirs, mine, want m }{
		"new":                      {m{}, m{"a": 1}, m{}, m{"a": 1}},
		"changed":                  {m{"a": 1}, m{"a": 2}, m{"a": 1}, m{"a": 2}},
		"gone":                     {m{"a": 1}, m{}, m{"a": 1, "b": 1}, m{"b": 1}},
		"changed here":             {m{"a": 1}, m{"a": 2}, m{"a": 3}, m{"a": 3}},
		"gone here":                {m{"a": 1}, m{"a": 2}, m{}, m{}},
		"there before":             {m{}, m{"a": 2}, m{"a": 3}, m{"a": 3}},
		"inside":                   {m{"a": m{"x": 1}}, m{"a": m{"x": 2}}, m{"a": m{"x": 1, "y": 1}}, m{"a": m{"x": 2, "y": 1}}},
		"inside, for the first":    {m{}, m{"a": m{"x": 2}}, m{"a": m{"y": 1}}, m{"a": m{"x": 2, "y": 1}}},
		"all inside gone":          {m{"a": m{"x": 1}}, m{}, m{"a": m{"x": 1}}, m{}},
		"all inside gone but mine": {m{"a": m{"x": 1}}, m{}, m{"a": m{"x": 1, "y": 1}}, m{"a": m{"y": 1}}},
		"other kind":               {m{"a": m{"x": 1}}, m{"a": 1}, m{"a": m{"x": 1}}, m{"a": 1}},
	} {
		if got := merge(c.before, c.theirs, c.mine); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}
