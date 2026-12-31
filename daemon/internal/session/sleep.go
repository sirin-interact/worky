package session

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// An agent that waits for its user takes as much memory as one that works. A
// Claude can end and go on with its conversation later, so one that has had
// nothing to do for a while is put to sleep: its program ends, and the session
// stays as it was until a client starts it again.
//
// Nothing may be lost by that. So only a Claude is put to sleep that has said
// that nothing goes on in the background and nothing is scheduled, that nobody
// looks at, and that has no text or settings which it alone knows of.

const (
	defaultSleepAfter = 30 // minutes
	maxSleepAfter     = 7 * 24 * 60

	dozeEvery = time.Minute
	quietFor  = 30 * time.Second
)

// SetSleepAfter sets how many minutes an agent rests before it is put to
// sleep. With 0 none is.
func (m *Manager) SetSleepAfter(minutes int) *protocol.Error {
	if minutes < 0 || minutes > maxSleepAfter {
		return protocolError(protocol.ErrInvalidRequest, "%d minutes are out of range", minutes)
	}
	m.mu.Lock()
	m.sleepAfter = minutes
	m.mu.Unlock()
	m.saveSoon()
	return nil
}

// Doze puts agents to sleep once they have rested long enough, until ctx ends.
func (m *Manager) Doze(ctx context.Context) {
	tick := time.NewTicker(dozeEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		m.mu.Lock()
		after := time.Duration(m.sleepAfter) * time.Minute
		m.mu.Unlock()
		if after > 0 {
			m.DozeOff(after)
		}
	}
}

// DozeOff puts the agents to sleep that have rested for that long.
func (m *Manager) DozeOff(after time.Duration) {
	for _, s := range m.all() {
		s.mu.Lock()
		rests := s.rests(after)
		s.mu.Unlock()
		if rests {
			m.sleep(s, after)
		}
	}
}

// sleep ends a session's agent, if it can go on later.
func (m *Manager) sleep(s *Session, after time.Duration) {
	if !s.restartMu.TryLock() {
		return // someone is about to start it, or to move it
	}
	defer s.restartMu.Unlock()

	info := s.Info()
	if _, err := resumeArguments(info.Command[1:], info.Conversation); err != nil {
		return
	}
	login, perr := m.login(info.Command, info.Account, info.Cwd)
	if perr != nil {
		return
	}
	home := claudeHome(login)
	saved := conversationIn(home, info.Conversation)
	login.Done()
	if !saved || remoteControlled(info.Command, home) {
		return
	}

	s.mu.Lock()
	if !s.rests(after) || s.spec.conversation != info.Conversation {
		s.mu.Unlock()
		return
	}
	s.dozing = true
	run := s.run
	s.mu.Unlock()
	run.end()
	select {
	case <-run.told:
	case <-time.After(closeLimit):
	}
}

// rests reports whether a session has had an agent with nothing to do for that
// long, and nothing that would be lost with it. The caller holds s.mu.
func (s *Session) rests(after time.Duration) bool {
	if s.closed || s.dozing || s.info.Status != protocol.StatusRunning || !isClaude(s.info.Command[0]) ||
		s.info.Limited || s.viewers > 0 || s.typing.alone(s.info.Command) {
		return false
	}
	// One that has slept had nothing left to do, and has not begun anything since.
	if !(s.info.State != nil && s.settled) && !(s.woken && s.run.heard) {
		return false
	}
	if _, perr := s.carries(false); perr != nil {
		return false
	}
	// A status line can write now and then without anything going on.
	return time.Since(s.reported) >= after && time.Since(s.left) >= after && time.Since(s.run.wroteAt()) >= min(after, quietFor)
}

// Shown notes that a client begins to show the session, be it the terminal or
// the conversation, or stops with -1.
func (s *Session) Shown(by int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.viewers += by
	s.left = time.Now()
}

// Settle notes whether the agent has said that nothing goes on by itself. It
// goes with the state that was reported last, for an agent that is heard in
// another way than by a Report of its own.
func (s *Session) Settle(yes bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settled = yes
}

// Submits notes a text that the daemon is about to send for the user. It can be
// a command as well as one that was typed.
func (s *Session) Submits(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.typing.line = ""
	s.typing.typed(text)
	s.typing.enter()
}

// Moded notes that the daemon has changed the mode, with the user's own key.
func (s *Session) Moded() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.typing.mode, s.typing.moded = true, true
}

// Remoded notes that an answer has changed the mode. Claude saves that at once.
func (s *Session) Remoded() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.typing.moded = true
}

// Tuned notes that something was set or allowed, or is about to be, that only
// this Claude will know of.
func (s *Session) Tuned() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.typing.tuned = true
}

// remoteControlled reports whether a Claude can be reached from elsewhere, as
// from its user's phone, where nobody could wake it.
func remoteControlled(command []string, home string) bool {
	return hasChannels(command) || slices.ContainsFunc(command, func(arg string) bool {
		return arg == "--rc" || strings.HasPrefix(arg, "--remote-control")
	}) || readSettings(home, "settings.json").RemoteControl
}

// hasChannels reports whether a Claude hears messages from a chat, say.
func hasChannels(command []string) bool {
	return slices.ContainsFunc(command, func(arg string) bool {
		name, _, _ := strings.Cut(arg, "=")
		return name == "--channels" || name == "--dangerously-load-development-channels"
	})
}

// quietCommands are those of Claude that change nothing which it would not know
// any more when it goes on with the conversation.
var quietCommands = []string{
	"/clear", "/compact", "/context", "/copy", "/cost", "/diff", "/export", "/help", "/rename", "/resume", "/rewind",
	"/stats", "/status", "/usage",
}

// alone reports whether the user set something that only this Claude knows of.
// The mode that Shift+Tab chooses is saved with the next message, but an option
// for it comes first.
func (t *typing) alone(command []string) bool {
	return t.tuned || t.command || t.mode || t.moded && slices.ContainsFunc(command, func(arg string) bool {
		return arg == "--dangerously-skip-permissions" || strings.HasPrefix(arg, "--permission-mode")
	})
}

// enter notes that a line was sent. A command can change the model, say, or run
// something. Those that Claude is given to work on are messages, see sent.
func (t *typing) enter() {
	name, _, _ := strings.Cut(strings.TrimSpace(t.line), " ")
	if t.line = ""; strings.HasPrefix(name, "!") || strings.HasPrefix(name, "/") && !slices.Contains(quietCommands, name) {
		t.command = true
	}
}
