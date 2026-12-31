package session

import (
	"context"
	"strings"

	"github.com/sirin-interact/worky/daemon/internal/auth"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// A direct task has no run, checkout or scheduler slot. Keep its question
// with its process, even while the desktop disconnects. Only the unanswered
// prompt is published. Closing or restarting the process expires the grant.
type question struct {
	id      string
	message string
	answer  string
	ready   chan struct{}
	// heard says that the answer reached the one who asked.
	heard bool
}

// How long an answer may be, in bytes. That is some 2,700 letters in Korean.
const maxAnswer = 8 << 10

func (m *Manager) Question(ctx context.Context, key, kind, message string) (string, *protocol.Error) {
	for _, s := range m.all() {
		s.mu.Lock()
		run := s.run
		if s.closed || run == nil || !run.direct || s.info.Status != protocol.StatusRunning || !auth.Equal(key, s.spec.key) {
			s.mu.Unlock()
			continue
		}
		q := run.question
		switch kind {
		case "ask", "ask-async":
			if strings.TrimSpace(message) == "" || len(message) > 1024 {
				s.mu.Unlock()
				return "", protocolError(protocol.ErrInvalidRequest, "enter a question of up to 1024 bytes")
			}
			// What asked may have been ended before the answer came, as by the
			// time limit of an agent's tool, and asks again. The question
			// stands, and so does an answer nobody heard.
			again := kind == "ask" && q != nil && q.message == message
			if again && q.answer != "" && !q.heard {
				q.heard = true
				s.mu.Unlock()
				return q.answer, nil
			}
			if again && q.answer == "" {
				next := *s.info.Question
				next.Waiting = true
				s.info.Question = &next
				break
			}
			if q != nil && q.answer == "" {
				s.mu.Unlock()
				return "", protocolError(protocol.ErrConflict, "question %s is still open", q.id)
			}
			q = &question{id: newID("d_"), message: message, ready: make(chan struct{})}
			run.question = q
			s.info.Question = &protocol.SessionQuestion{ID: q.id, Message: message, Waiting: kind == "ask"}
		case "check", "wait":
			if q == nil || q.id != message {
				s.mu.Unlock()
				return "", protocolError(protocol.ErrConflict, "no such question in this task")
			}
			if kind == "check" || q.answer != "" {
				answer := q.answer
				q.heard = q.heard || answer != ""
				s.mu.Unlock()
				return answer, nil
			}
			next := *s.info.Question
			next.Waiting = true
			s.info.Question = &next
		default:
			s.mu.Unlock()
			return "", protocolError(protocol.ErrInvalidRequest, "unsupported direct task action")
		}
		s.mu.Unlock()
		m.emitUpdated(s)
		if kind == "ask-async" {
			return q.id, nil
		}
		select {
		case <-q.ready:
			s.mu.Lock()
			q.heard = true
			s.mu.Unlock()
			return q.answer, nil
		case <-ctx.Done():
			return "", protocolError(protocol.ErrConflict, "client disconnected")
		case <-run.ctx.Done():
			return "", protocolError(protocol.ErrConflict, "task ended")
		}
	}
	return "", protocolError(protocol.ErrUnauthorized, "invalid task grant")
}

// Answer never sends user text to the PTY. An identical transport retry is
// harmless and a stale answer cannot reach the next question or next process.
func (m *Manager) Answer(p protocol.SessionAnswerParams) *protocol.Error {
	if strings.TrimSpace(p.Choice) == "" || len(p.Choice) > maxAnswer {
		return protocolError(protocol.ErrInvalidRequest, "enter an answer of up to %d bytes", maxAnswer)
	}
	s, ok := m.Get(p.SessionID)
	if !ok {
		return protocolError(protocol.ErrNotFound, "no such session")
	}
	s.mu.Lock()
	if s.closed || s.run == nil || s.info.Status != protocol.StatusRunning || s.run.question == nil || s.run.question.id != p.DecisionID {
		s.mu.Unlock()
		return protocolError(protocol.ErrConflict, "question is no longer active")
	}
	q := s.run.question
	if q.answer != "" {
		s.mu.Unlock()
		if q.answer == p.Choice {
			return nil
		}
		return protocolError(protocol.ErrConflict, "question already answered")
	}
	q.answer = p.Choice
	s.info.Question = nil
	close(q.ready)
	s.mu.Unlock()
	m.emitUpdated(s)
	return nil
}
