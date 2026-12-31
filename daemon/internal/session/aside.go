package session

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/tie"
)

// together tells the options that have a Claude reach out to others, which must
// not find a second one there.
func together(arg string) bool {
	name, _, _ := strings.Cut(arg, "=")
	return name == "--ide" || name == "--rc" || name == "--remote-control"
}

// Aside runs the Claude of the session a second time, unseen, with a copy of a
// conversation, and returns what it prints as JSON for a command such as
// /context. It has the same account, options and MCP servers. The conversation
// stays as it is, no hook runs, and the daemon hears nothing of it. It is not
// for what asks the model something.
func (s *Session) Aside(ctx context.Context, conversation, model, command string) ([]byte, error) {
	s.mu.Lock()
	run, sp := s.run, s.spec
	s.mu.Unlock()
	if run == nil {
		return nil, errors.New("it does not run")
	}
	select {
	case <-run.exited: // and what it was given to log in with is gone
		return nil, errors.New("it does not run")
	default:
	}
	if !conversationIn(run.home, conversation) {
		return nil, errors.New(noConversation)
	}
	if hasChannels(sp.command) {
		// Its server starts with every Claude, and only one of them can listen.
		return nil, errors.New("another one would take the messages of its channels")
	}
	path, program, args, perr := s.mgr.find(sp.command, sp.cwd, nil)
	if perr != nil {
		return nil, perr
	}
	name := path
	if len(program) > 1 {
		name = sp.command[0]
	}
	args, err := asideArguments(args, conversation, model)
	if err != nil {
		return nil, err
	}
	args, remove, err := claudeArguments(name, args, sp.cwd, "", false, &claudeHooks{})
	if err != nil {
		return nil, err
	}
	defer remove()
	// The command comes first, where no option can take it for its value.
	args = append([]string{"-p", command, "--output-format", "stream-json", "--verbose"}, args...)
	if path, args, err = launchCommand(path, append(program[1:len(program):len(program)], args...)); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, path, args...)
	HideWindow(cmd)
	cmd.Dir, cmd.WaitDelay = sp.cwd, time.Second
	cmd.Env = append(slices.DeleteFunc(slices.Clone(run.cmd.Env), func(entry string) bool {
		key, _, _ := strings.Cut(entry, "=")
		return key == envReport || key == envDaemon || key == envCursor || strings.HasPrefix(key, "WORKY_WORKER_")
	}), "DISABLE_AUTOUPDATER=1")
	var out bytes.Buffer
	cmd.Stdout = &out
	t, err := tie.Start(cmd)
	if err != nil {
		return nil, err
	}
	// Its MCP servers go with it, also when it is ended before it is through.
	defer t.Cut()
	if err := t.Wait(); err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return nil, cmp.Or(ctx.Err(), err)
	}
	return out.Bytes(), nil
}

// asideArguments are those of such a Claude, from the ones the session has.
func asideArguments(args []string, conversation, model string) ([]string, error) {
	args, err := resumeArguments(args, conversation)
	if err != nil {
		return nil, err
	}
	args = slices.DeleteFunc(args, together)
	settings, args, given := inlineSettings(args)
	if given && settings == nil {
		return nil, errors.New("its settings are in a file")
	}
	if settings == nil {
		settings = make(map[string]any)
	}
	settings["disableAllHooks"], settings["remoteControlAtStartup"] = true, false
	inline, err := json.Marshal(settings)
	if err != nil {
		return nil, err
	}
	args = append([]string{"--settings", string(inline)}, append(args, "--fork-session", "--no-session-persistence")...)
	if model != "" {
		args = append(args, "--model", model) // the last one counts
	}
	return args, nil
}
