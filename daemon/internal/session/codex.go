package session

import (
	"os/exec"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// Codex can be split in two: a server that does the work, and the program in
// the terminal that shows it. Then the daemon can talk to the server as well.
// See package codex, which starts it.

// CodexServer is the server of one run of a session.
type CodexServer interface {
	// Arguments and Env are what the program in the terminal gets in front of
	// its own arguments, and besides its environment.
	Arguments() []string
	Env() map[string]string
	// Gate is what the program has to wait for, or nil. Enter is called with
	// the answer and says whether the program starts.
	Gate() *Gate
	Enter(choice int) bool
	// Close ends the server. The program has ended before, or never started.
	Close()
}

// CodexStart is a Codex that is about to start in a session.
type CodexStart struct {
	Key  string // the one of this run, see Session.Key
	Cwd  string
	Args []string
	// Command returns the same program with other arguments, in the same
	// directory, with the same environment and without a window.
	Command func(args ...string) (*exec.Cmd, error)
}

// SetCodex sets what starts the servers. It returns nil for a Codex that has
// to do without one.
func (m *Manager) SetCodex(start func(CodexStart) CodexServer) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.codex = start
}

// codexServer returns the server for a program that is about to start, or nil.
// program is its file and what comes before the arguments.
func (m *Manager) codexServer(name, key, cwd string, program, args, env []string) CodexServer {
	m.mu.Lock()
	start := m.codex
	m.mu.Unlock()
	if start == nil || AgentOf(name) != protocol.AgentCodex {
		return nil
	}
	return start(CodexStart{Key: key, Cwd: cwd, Args: args, Command: func(args ...string) (*exec.Cmd, error) {
		path, args, err := launchCommand(program[0], append(program[1:len(program):len(program)], args...))
		if err != nil {
			return nil, err
		}
		cmd := exec.Command(path, args...)
		cmd.Dir, cmd.Env = cwd, env
		hideBackgroundWindow(cmd)
		return cmd, nil
	}})
}
