package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/ptytest"
	"github.com/sirin-interact/worky/daemon/internal/session"
	"github.com/sirin-interact/worky/daemon/internal/termlog"
)

func TestAccounts(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	t.Setenv("ANTHROPIC_API_KEY", "key")
	d := startDaemon(t)
	c, other := connect(t, d), connect(t, d)

	var added protocol.AccountResult
	c.mustCall(protocol.MethodAccountAdd, protocol.AccountAddParams{Agent: protocol.AgentClaude, Name: "Work"}, &added)
	id := added.Account.ID
	other.waitEvent(protocol.EventAccountChanged, func(data json.RawMessage) bool {
		var list protocol.AccountListResult
		return json.Unmarshal(data, &list) == nil &&
			slices.ContainsFunc(list.Accounts, func(a protocol.Account) bool { return a.ID == id && a.Name == "Work" })
	})

	// The default of a project holds in its worktrees, and nowhere else.
	repo := newRepo(t, d, "app")
	var project protocol.ProjectResult
	c.mustCall(protocol.MethodProjectAdd, protocol.ProjectAddParams{Path: repo}, &project)
	c.mustCall(protocol.MethodAccountSetDefault, protocol.AccountSetDefaultParams{
		Agent: protocol.AgentClaude, AccountID: id, ProjectID: project.Project.ID,
	}, nil)
	start := func(cwd, account string) (protocol.Session, uint32) {
		argv, env := ptytest.Command(ptytest.PrintLogin)
		var created protocol.SessionResult
		c.mustCall(protocol.MethodSessionCreate, protocol.SessionCreateParams{
			Cwd: cwd, Cols: 100, Rows: 30, Command: argv, Env: env, Account: account,
		}, &created)
		channel, _ := c.attach(created.Session.ID, nil, nil)
		return created.Session, channel
	}
	_, channel := start(repo, "")
	c.waitText(channel, "login:<"+id+":key>")
	named, channel := start(d.workDir, id)
	c.waitText(channel, "login:<"+id+":>")
	if named.Account != id {
		t.Errorf("the session has the account %q", named.Account)
	}

	remove := protocol.AccountRemoveParams{AccountID: id}
	wantError(t, "removing an account in use", c.call(protocol.MethodAccountRemove, remove, nil), protocol.ErrInUse)
	c.mustCall(protocol.MethodProjectRemove, protocol.ProjectIDParams{ProjectID: project.Project.ID}, nil)
	var list protocol.AccountListResult
	c.mustCall(protocol.MethodAccountList, nil, &list)
	if len(list.Projects) != 0 {
		t.Errorf("the project is gone and its default is not: %v", list.Projects)
	}
	// The shell of the project is not in the way: nothing shows that it could
	// use the account.
	c.mustCall(protocol.MethodSessionClose, protocol.SessionIDParams{SessionID: named.ID}, nil)
	c.mustCall(protocol.MethodAccountRemove, remove, nil)
	wantError(t, "a session with an account that is gone", c.call(protocol.MethodSessionCreate, protocol.SessionCreateParams{
		Cwd: d.workDir, Cols: 100, Rows: 30, Account: id,
	}, nil), protocol.ErrNotFound)
}

// An agent that sleeps wakes with the account it had, also after the daemon was
// started again.
func TestAccountOfASleepingSession(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	opts := testOptions(t, termlog.Options{})
	added, perr := opts.Accounts.Add(protocol.AccountAddParams{Agent: protocol.AgentClaude, Name: "Work"})
	if perr != nil {
		t.Fatal(perr)
	}
	file := filepath.Join(t.TempDir(), "sessions.json")
	if err := os.WriteFile(file, mustMarshal(map[string]any{"sessions": []any{map[string]any{
		"id": "s_1", "name": "claude", "cwd": filepath.Dir(file), "command": []string{"claude"}, "cols": 80, "rows": 24,
		"account": added.ID, "conversation": "c", "asleep": true,
	}}}), 0o600); err != nil {
		t.Fatal(err)
	}
	var err error
	if opts.Sessions, err = session.Open(file, termlog.Options{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(opts.Sessions.Shutdown)
	c := connect(t, serveTestDaemon(t, t.TempDir(), opts))
	remove := protocol.AccountRemoveParams{AccountID: added.ID}
	wantError(t, "removing the account of one that sleeps", c.call(protocol.MethodAccountRemove, remove, nil), protocol.ErrInUse)
	c.mustCall(protocol.MethodSessionClose, protocol.SessionIDParams{SessionID: "s_1"}, nil)
	c.mustCall(protocol.MethodAccountRemove, remove, nil)
}
