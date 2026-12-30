package session

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// A conversation of Claude is in a file that every account finds, and Claude
// can go on with it when it starts. So a session moves to another account by
// ending its Claude and starting one that has the other account.
//
// Codex keeps to the account that began a conversation, so there is no moving
// it.

const noConversation = "the conversation is not saved, or not any more"

// isConversation tells the ID of a conversation of Claude, which is a UUID. It
// comes from a program, and becomes an argument and the name of a file.
func isConversation(id string) bool {
	return len(id) == 36 && id[0] != '-' && strings.Trim(id, "0123456789abcdefABCDEF-") == ""
}

// conversationIn reports whether a Claude with the directory home has a
// conversation. It makes the file with the first message, and moves it when it
// goes to work in another directory.
func conversationIn(home, id string) bool {
	projects, err := os.ReadDir(filepath.Join(home, "projects"))
	return err == nil && slices.ContainsFunc(projects, func(project os.DirEntry) bool {
		info, err := os.Stat(filepath.Join(home, "projects", project.Name(), id+".jsonl"))
		return err == nil && info.Mode().IsRegular()
	})
}

// claudeHome returns the directory of a Claude that is started with a login.
func claudeHome(login Login) string {
	if dir := cmp.Or(login.Env[envClaudeConfig], os.Getenv(envClaudeConfig)); dir != "" {
		return dir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude")
}

// The command line of Claude Code, as of 2.1.354.
var (
	// Options that begin or choose a conversation, or a place for it.
	claudeBegins = []string{
		"--cloud", "--continue", "--fork-session", "--from-pr", "--resume", "--session-id", "--teleport", "--tmux",
		"--worktree", "-c", "-r", "-w",
	}
	// Those that take no value from the next argument.
	claudeAlone = []string{
		"--allow-dangerously-skip-permissions", "--ax-screen-reader", "--bare", "--brief", "--chrome",
		"--dangerously-skip-permissions", "--debug", "--disable-slash-commands", "--exclude-dynamic-system-prompt-sections",
		"--forward-subagent-text", "--ide", "--no-chrome", "--prompt-suggestions", "--remote-control", "--restricted",
		"--safe-mode", "--strict-mcp-config", "--verbose", "-d",
	}
	// Those that take one, and those that take any number.
	claudeTakes = []string{
		"--advisor", "--agent", "--agents", "--append-system-prompt", "--append-system-prompt-file", "--autocompact",
		"--debug-file", "--effort", "--fallback-model", "--max-budget-usd", "--model", "--name", "--permission-mode",
		"--permission-prompts", "--plugin-dir", "--plugin-url", "--remote-control-session-name-prefix",
		"--setting-sources", "--settings", "--system-prompt", "--system-prompt-file", "--system-prompt-snapshot",
		"--teammate-mode", "-n",
	}
	claudeTakesMore = []string{
		"--add-dir", "--allowed-tools", "--allowedTools", "--betas", "--channels",
		"--dangerously-load-development-channels", "--disallowed-tools", "--disallowedTools", "--file", "--mcp-config",
		"--tools",
	}
)

// resumeArguments returns the arguments of a Claude that goes on with a
// conversation, from those it was started with. A prompt is left out, or Claude
// would do again what it was asked first. It fails when it cannot tell a prompt
// from the value of an option.
func resumeArguments(args []string, id string) ([]string, error) {
	out := []string{"--resume", id}
	for i := 0; i < len(args) && args[i] != "--"; i++ {
		name, _, joined := strings.Cut(args[i], "=")
		if !strings.HasPrefix(name, "-") || slices.Contains(claudeBegins, name) {
			continue
		}
		out = append(out, args[i])
		word := i+1 < len(args) && !strings.HasPrefix(args[i+1], "-")
		switch {
		case joined, slices.Contains(claudeAlone, name):
		case slices.Contains(claudeTakes, name):
			if i+1 < len(args) {
				i++
				out = append(out, args[i])
			}
		case slices.Contains(claudeTakesMore, name):
			for i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				out = append(out, args[i])
			}
		case word:
			return nil, fmt.Errorf("cannot tell whether %q belongs to the option %s", args[i+1], name)
		}
	}
	return out, nil
}

// isWord tells what can be a command of Claude from a prompt or an option. Not
// all of the commands are in its help.
func isWord(arg string) bool {
	return arg != "" && arg[0] != '-' && strings.Trim(arg, "abcdefghijklmnopqrstuvwxyz-") == ""
}

// hookCommand returns the command by which Claude tells the daemon what goes on
// in it, or "" for another program and when nobody listens.
func (m *Manager) hookCommand(program string, managed bool) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.reportURL == "" || managed || !isClaude(program) || !filepath.IsAbs(m.executable) {
		return ""
	}
	// Claude runs it in Git Bash or, without that, in PowerShell. Only a path
	// that needs no quotes means the same to both.
	for _, path := range []string{m.executable, settingsArgument(m.executable)} {
		path = filepath.ToSlash(path)
		if !strings.ContainsFunc(path, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("/:._-~+", r)
		}) {
			return path + " report -hook"
		}
	}
	quoted, ok := strings.CutSuffix(claudeStatusLine(m.executable), " usage claude")
	if !ok {
		return ""
	}
	return quoted + " report -hook"
}

// addHooks has Claude tell what it does at the events that say so, beside the
// hooks that are there. See hooked in cmd/workyd for what becomes of the
// command, and package claude for the calls.
func addHooks(settings map[string]any, h claudeHooks) {
	hooks, _ := settings["hooks"].(map[string]any)
	if hooks == nil {
		hooks = make(map[string]any)
		settings["hooks"] = hooks
	}
	calls := map[string]map[string]any{}
	if h.url != "" {
		calls = h.calls()
	}
	add := func(event, matcher string, hook map[string]any) {
		group := map[string]any{"hooks": []any{hook}}
		if matcher != "" {
			group["matcher"] = matcher
		}
		there, _ := hooks[event].([]any)
		hooks[event] = append(there, group)
	}
	for _, at := range []struct {
		event, matcher string
		wait           bool // so that the turns are told in their order
	}{
		// There is one for an interrupted turn too, which would have older
		// versions of Claude warn about it at every start. See Typed.
		{event: "SessionStart"}, {event: "UserPromptSubmit", wait: true},
		{event: "Notification", matcher: "permission_prompt|elicitation_dialog|elicitation_url_dialog"},
		{event: "Stop", wait: true}, {event: "StopFailure", wait: true},
	} {
		if call := calls[at.event]; call != nil {
			add(at.event, at.matcher, call)
			delete(calls, at.event)
			continue
		}
		// SessionStart can only run a command.
		add(at.event, at.matcher, map[string]any{"type": "command", "command": h.command, "timeout": 5, "async": !at.wait})
	}
	for event, call := range calls {
		add(event, "", call)
	}
}

// typing is what is known of the text a user types to an agent.
type typing struct {
	unsent  bool // some of it was not sent
	spoken  bool // some of it was, or the agent was started with a task
	mention bool // it ends in the name of a file, for which Enter can stand too
	entered bool // nothing was typed since Enter
	last    rune

	// What only this Claude knows, see alone.
	line    string // how the text begins that is in the input
	command bool   // a line was sent that Claude may have taken as a command
	tuned   bool   // so it did, or a key changed a setting
	mode    bool   // Shift+Tab was pressed since the last message
	moded   bool   // and at any time
}

// Typed notes what a user types. Whether there is text that was not sent can
// only be told from the keys, so it is a guess that errs on the side of the
// text.
//
// What is typed while Claude waits for an answer is the answer, and a key that
// can interrupt a turn may have done so. Claude says nothing about either, so
// its state changes here.
func (s *Session) Typed(p []byte) {
	s.mu.Lock()
	var was protocol.State
	if s.info.State != nil && isClaude(s.info.Command[0]) {
		was = *s.info.State
	}
	unsent := s.typing.unsent
	now := s.typing.add(string(p), was)
	flipped := unsent != s.typing.unsent
	if now != was {
		s.reported = time.Now()
		at := s.reported.UTC().Format(time.RFC3339Nano)
		if s.info.State, s.info.StateAt = nil, nil; now != "" {
			s.info.State, s.info.StateAt = &now, &at
		}
		if s.info.Activity == protocol.ActivityIdle {
			s.quiet.Reset(lapseAfter)
		}
	}
	id := s.info.ID
	s.mu.Unlock()
	if now != was {
		s.mgr.emitUpdated(s)
	}
	if flipped {
		s.mgr.mu.Lock()
		fn := s.mgr.onTyped
		s.mgr.mu.Unlock()
		if fn != nil {
			fn(id)
		}
	}
}

// add takes what is typed while Claude has a state, and returns the state it
// has then: "" is for not known.
func (t *typing) add(text string, state protocol.State) protocol.State {
	waiting, working := state == protocol.StateWaiting, state == protocol.StateWorking
	if working && (text == "\x1b" || text == "\x03") {
		return "" // what is in the input stays there
	}
	if pasted, ok := strings.CutPrefix(text, "\x1b[200~"); ok {
		// Lines in it do not send it.
		pasted, text, _ = strings.Cut(pasted, "\x1b[201~")
		t.unsent, t.entered = true, false
		t.typed(pasted)
	}
	if strings.HasPrefix(text, "\x1b") {
		// Escape, Shift+Tab and a click can answer. The others are keys such as
		// an arrow.
		if waiting && (text == "\x1b" || text == "\x1b[Z" || strings.HasPrefix(text, "\x1b[<0;") && strings.HasSuffix(text, "M")) {
			return protocol.StateWorking
		}
		if text == "\x1b[Z" {
			t.mode, t.moded = true, true
		} else if text == "\x1bp" || text == "\x1bt" || text == "\x1bo" {
			t.tuned = true // Alt with these is for the model, thinking and fast mode
		}
		return state
	}
	for _, r := range text {
		typed := r > ' ' && r != '\x7f'
		switch {
		case waiting && (r == '\r' || typed):
			return protocol.StateWorking
		case r == '\r':
			// After a backslash it is a new line.
			if !t.mention && t.last != '\\' {
				t.unsent = false
			}
			if t.last != '\\' {
				t.enter()
			}
			t.mention, t.entered = false, t.last != '\\'
		case r == '\x03': // Ctrl+C
			t.unsent, t.mention, t.line = false, false, ""
		case r == '\x7f' && t.line != "":
			_, size := utf8.DecodeLastRuneInString(t.line)
			t.line = t.line[:len(t.line)-size]
		case r == ' ':
			t.mention = false
			t.typed(" ")
		case working && !t.unsent && len(text) == 1 && unicode.IsDigit(r):
			// Claude tells a question only once it has waited for a while, so
			// this can be the answer to one.
		case typed:
			t.unsent, t.mention, t.entered = true, t.mention || r == '@', false
			t.typed(string(r))
		}
		t.last = r
	}
	return state
}

// typed notes text that goes to the input. The beginning is enough.
func (t *typing) typed(text string) {
	if t.command {
		// What was sent before did not become a message.
		t.command, t.tuned = false, true
	}
	if len(t.line) < 64 {
		t.line += text
	}
}

// sent notes that Claude was sent something.
func (t *typing) sent() {
	t.spoken = true
	t.command, t.mode = false, false
	if t.entered {
		t.unsent, t.mention = false, false
	}
}

// Move has a session's Claude go on with its conversation in another account.
// The session stays the same one, in its place and with its name. Whatever can
// be wrong is found out while the Claude it has still runs.
func (m *Manager) Move(p protocol.SessionMoveParams) (*Session, *protocol.Error) {
	s, ok := m.Get(p.SessionID)
	if !ok {
		return nil, protocolError(protocol.ErrNotFound, "no session %q", p.SessionID)
	}
	if p.Account == "" {
		return nil, protocolError(protocol.ErrInvalidRequest, "name the account to go on with")
	}
	s.restartMu.Lock()
	defer s.restartMu.Unlock()

	id, perr := s.movable(p.Force)
	if perr != nil {
		return nil, perr
	}
	info := s.Info()
	if (p.ExpectedAccount != nil && *p.ExpectedAccount != info.Account) ||
		(p.ExpectedConversation != nil && *p.ExpectedConversation != id) {
		return nil, protocolError(protocol.ErrConflict, "the conversation or account changed")
	}
	running := info.Status == protocol.StatusRunning
	if running && info.Account == p.Account {
		return s, nil
	}
	if _, _, _, perr := m.find(info.Command, info.Cwd, nil); perr != nil {
		return nil, perr
	}
	args, err := resumeArguments(info.Command[1:], id)
	if err != nil {
		return nil, protocolError(protocol.ErrInvalidRequest, "%v", err)
	}
	// The account stays until the session has it.
	login, perr := m.login(info.Command, p.Account, info.Cwd)
	if perr != nil {
		return nil, perr
	}
	defer login.Done()
	if login.SignedOut {
		return nil, protocolError(protocol.ErrInvalidRequest, "nobody is signed in to the account")
	}
	home := claudeHome(login)
	saved := conversationIn(home, id)
	if !saved {
		// Nothing is there before the first message. Then Claude can start
		// anew, unless that is what would send a message.
		s.mu.Lock()
		silent := running && !s.typing.spoken && len(args) == len(info.Command)+1
		s.mu.Unlock()
		if !silent {
			return nil, protocolError(protocol.ErrNotFound, "%s", noConversation)
		}
	}

	if running {
		// It may have gone on meanwhile, or begun something else.
		now, perr := s.movable(p.Force)
		if perr != nil {
			return nil, perr
		}
		if now != id {
			return nil, protocolError(protocol.ErrBusy, "the agent has just begun another conversation")
		}
		run := s.process()
		run.end()
		select {
		case <-run.told:
		case <-time.After(closeLimit):
			return nil, protocolError(protocol.ErrBusy, "the agent does not end")
		}
	}
	// A report about another conversation can be the last thing it did. One
	// that is not saved had no message.
	s.mu.Lock()
	if p.ExpectedConversation != nil && s.spec.conversation != id {
		s.mu.Unlock()
		return nil, protocolError(protocol.ErrConflict, "the conversation changed")
	}
	if now := s.spec.conversation; now != id && conversationIn(home, now) {
		id = now
	}
	s.spec.conversation = id
	s.mu.Unlock()
	return m.restart(s, protocol.SessionRestartParams{SessionID: p.SessionID, Account: p.Account, Resume: saved || conversationIn(home, id)})
}

// movable returns the conversation that a session can go on with elsewhere, or
// why it cannot now. With force only what makes it impossible counts.
func (s *Session) movable(force bool) (conversation string, perr *protocol.Error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.carries(force)
}

// carries does the work of movable. The caller holds s.mu.
func (s *Session) carries(force bool) (conversation string, perr *protocol.Error) {
	info := &s.info
	switch {
	case info.Managed != nil:
		return "", protocolError(protocol.ErrInUse, "the session belongs to a run")
	case AgentOf(info.Command[0]) == protocol.AgentCodex:
		return "", protocolError(protocol.ErrInvalidRequest, "Codex goes on with a conversation only in the account that began it")
	case s.spec.conversation == "":
		return "", protocolError(protocol.ErrInvalidRequest, "the session has no conversation that is known")
	case info.Status != protocol.StatusRunning, force:
	case info.State != nil && *info.State != protocol.StateDone, info.Activity == protocol.ActivityBusy, info.Question != nil:
		// One that is done can go on by itself, which its output tells. And a
		// question goes with the Claude that asked it.
		return "", protocolError(protocol.ErrBusy, "the agent is in the middle of something")
	case s.typing.unsent:
		return "", protocolError(protocol.ErrConflict, "there is text that was not sent, which would be lost")
	}
	return s.spec.conversation, nil
}
