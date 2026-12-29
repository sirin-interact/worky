package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// Accounts knows the accounts that agents can be signed in to.
type Accounts interface {
	// Login returns how to start a command with an account: the one with the
	// given ID, or the one set for the directory cwd when that is "". The ID
	// of an agent's own login is the agent's name.
	Login(argv []string, account, cwd string) (Login, *protocol.Error)
}

// Login is how a program is started so that the agents in it use an account.
// The zero Login leaves everything as it is.
type Login struct {
	// Account is the ID of the account that the program has, or "".
	Account string
	Env     map[string]string
	// Drop tells the variables that would win over the account.
	Drop func(name string) bool
	// SignedOut is set when nobody is signed in to the account, as far as is
	// known.
	SignedOut bool
	// Done is called once the program is gone, or was not started.
	Done func()
}

// environ returns env as a program with this login gets it.
func (l Login) environ(env []string) []string {
	if l.Drop == nil {
		return env
	}
	return slices.DeleteFunc(slices.Clone(env), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return l.Drop(name)
	})
}

// vars does the same for the variables a client gives the program.
func (l Login) vars(env map[string]string) map[string]string {
	if l.Drop == nil {
		return env
	}
	env = maps.Clone(env)
	maps.DeleteFunc(env, func(name, _ string) bool { return l.Drop(name) })
	return env
}

// SetAccounts sets what knows the accounts.
func (m *Manager) SetAccounts(a Accounts) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.accounts = a
}

// login returns how to start a command with the account that is asked for.
func (m *Manager) login(argv []string, account, cwd string) (Login, *protocol.Error) {
	m.mu.Lock()
	accounts := m.accounts
	m.mu.Unlock()
	if accounts == nil {
		if account != "" && account != string(AgentOf(argv[0])) {
			return Login{}, protocolError(protocol.ErrNotFound, "no account %q", account)
		}
		return Login{Done: func() {}}, nil
	}
	return accounts.Login(argv, account, cwd)
}

// AgentOf tells the agents that can have accounts by the name of the program,
// and returns "" for any other.
func AgentOf(program string) protocol.Agent {
	if isClaude(program) {
		return protocol.AgentClaude
	}
	switch programName(program) {
	case "codex", "codex.exe", "codex.cmd", "codex.bat":
		return protocol.AgentCodex
	}
	return ""
}

// Identity is what an agent says about who it is signed in as.
type Identity struct {
	SignedIn                  bool
	Email, Organization, Plan string
}

// AskIdentity asks an agent who it is signed in as with a login. Neither agent
// asks its provider for that, or tells a token.
func AskIdentity(ctx context.Context, agent protocol.Agent, login Login) (Identity, error) {
	if agent == protocol.AgentCodex {
		var is struct {
			Account *struct {
				Email     string `json:"email"`
				Plan      string `json:"planType"`
				Workspace string `json:"workspaceName"`
			} `json:"account"`
		}
		answer, err := askCodex(ctx, login, `"method":"account/read","params":{"refreshToken":false}`)
		if err == nil {
			err = json.Unmarshal(answer, &is)
		}
		if err != nil || is.Account == nil {
			return Identity{}, err
		}
		return Identity{true, is.Account.Email, is.Account.Workspace, is.Account.Plan}, nil
	}

	cmd, err := agentProcess(ctx, login, "claude", "auth", "status", "--json")
	if err != nil {
		return Identity{}, err
	}
	// Its exit code is not 0 when nobody is signed in.
	out, runErr := cmd.Output()
	var is struct {
		SignedIn     *bool  `json:"loggedIn"`
		Email        string `json:"email"`
		Organization string `json:"orgName"`
		Plan         string `json:"subscriptionType"`
	}
	if err := json.Unmarshal(out, &is); err != nil || is.SignedIn == nil {
		return Identity{}, errors.Join(errors.New("claude auth status gave no answer"), runErr)
	}
	return Identity{*is.SignedIn, is.Email, is.Organization, is.Plan}, nil
}

// SignOut has an agent forget a login.
func SignOut(ctx context.Context, agent protocol.Agent, login Login) error {
	command := []string{"claude", "auth", "logout"}
	if agent == protocol.AgentCodex {
		command = []string{"codex", "logout"}
	}
	cmd, err := agentProcess(ctx, login, command...)
	if err != nil {
		return err
	}
	return cmd.Run()
}

// agentProcess makes a process of an agent that runs unseen, outside any
// session.
func agentProcess(ctx context.Context, login Login, command ...string) (*exec.Cmd, error) {
	program, args, perr := agentCommand(command, nil)
	if perr != nil {
		return nil, perr
	}
	path, err := exec.LookPath(program[0])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", command[0], err)
	}
	path, args, err = launchCommand(path, append(program[1:len(program):len(program)], args...))
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, path, args...)
	hideBackgroundWindow(cmd)
	cmd.Dir, _ = os.UserHomeDir()
	cmd.Env = buildEnv(login.environ(os.Environ()), login.Env)
	cmd.WaitDelay = 2 * time.Second
	return cmd, nil
}
