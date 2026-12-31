package session

import (
	"strings"
	"time"
	"unicode"

	"github.com/sirin-interact/worky/daemon/internal/auth"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

const maxModel = 100

// A program that says it works, and then writes nothing for this long, has
// stopped without saying so: its user interrupted it, or it was killed. Tests
// lower it.
var lapseAfter = 30 * time.Second

// Report takes what a session's program says about itself. key is the one the
// program was given in its environment, and is good for nothing else.
func (m *Manager) Report(key string, r protocol.Report) *protocol.Error {
	if r.State != nil {
		switch *r.State {
		case protocol.StateWorking, protocol.StateWaiting, protocol.StateDone, protocol.StateNone:
		default:
			return protocolError(protocol.ErrInvalidRequest, "no such state: %q", *r.State)
		}
	}
	talk := ""
	if r.Conversation != nil {
		if talk = *r.Conversation; !isConversation(talk) {
			return protocolError(protocol.ErrInvalidRequest, "no such conversation: %q", talk)
		}
	}
	for _, s := range m.all() {
		s.mu.Lock()
		if !auth.Equal(key, s.spec.key) || s.closed || s.info.Status != protocol.StatusRunning {
			s.mu.Unlock()
			continue
		}
		changed := false
		if r.State != nil && *r.State == protocol.StateNone {
			changed = s.info.State != nil || s.info.Model != ""
			s.info.State, s.info.StateAt, s.info.Model = nil, nil, ""
		} else if r.State != nil {
			s.reported, s.woken = time.Now(), false
			s.settled = r.Settled != nil && *r.Settled
			state, at := *r.State, s.reported.UTC().Format(time.RFC3339Nano)
			s.info.State, s.info.StateAt = &state, &at
			changed = true
			if s.info.Activity == protocol.ActivityIdle {
				s.quiet.Reset(lapseAfter)
			}
		}
		if r.Model != nil {
			if model := cleanModel(*r.Model); model != s.info.Model {
				s.info.Model = model
				changed = true
			}
		}
		// One that was started from a shell does not come back with the session.
		moved := talk != "" && talk != s.spec.conversation && isClaude(s.info.Command[0])
		if moved {
			s.typing.spoken = false
			s.spec.conversation, s.info.Conversation = talk, talk
			changed = true
		}
		if talk != "" && r.State != nil && *r.State == protocol.StateWorking {
			s.typing.sent()
		}
		if talk != "" && !s.run.heard {
			s.run.heard, changed = true, true
		}
		limited := s.info.Limited
		if r.Limited != nil {
			limited = *r.Limited
		} else if r.State != nil && *r.State == protocol.StateWorking {
			limited = false
		}
		if limited != s.info.Limited {
			s.info.Limited = limited
			changed = true
		}
		s.mu.Unlock()
		if moved {
			m.saveSoon()
		}
		if changed {
			m.emitUpdated(s)
		}
		return nil
	}
	return protocolError(protocol.ErrNotFound, "no such session")
}

func cleanModel(name string) string {
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(name, "")))
	if runes := []rune(name); len(runes) > maxModel {
		name = string(runes[:maxModel])
	}
	return name
}
