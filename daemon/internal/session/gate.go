package session

import (
	"slices"
	"strings"
	"sync"
	"unicode/utf8"
)

// Gate is a question that is answered before the program of a session starts.
// The session counts as running meanwhile. Its terminal shows the question and
// takes the answer, and so can a client that has the question from elsewhere.
// Whoever is first has it.
type Gate struct {
	text string
	keys []string // what stands for each answer, on a line of its own

	mu     sync.Mutex
	choice int
	line   []rune // what is typed
	passed bool   // the program runs, or never will
	done   chan struct{}
}

// noAnswer is the choice when the session ended before there was one.
const noAnswer = -1

// NewGate returns a gate that shows a text. keys are what a user types for each
// of the answers.
func NewGate(text string, keys ...string) *Gate {
	return &Gate{text: text, keys: keys, choice: noAnswer, done: make(chan struct{})}
}

// Answer passes on the choice with an index. It reports whether that was the
// first one.
func (g *Gate) Answer(choice int) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	select {
	case <-g.done:
		return false
	default:
	}
	g.choice = choice
	close(g.done)
	return true
}

// Done is closed once there is an answer, or none will come.
func (g *Gate) Done() <-chan struct{} { return g.done }

// Choice returns the answer, or less than 0 without one.
func (g *Gate) Choice() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.choice
}

// pass says that what is typed is for the program from now on.
func (g *Gate) pass() {
	g.mu.Lock()
	g.passed = true
	g.mu.Unlock()
}

// typed takes keys, and returns what the terminal shows for them. Only a line
// that is exactly one of the answers is one: a user can begin to type a message
// before the question is there. ok is false when the keys are not for the gate.
func (g *Gate) typed(p string) (show string, ok bool) {
	g.mu.Lock()
	if g.passed {
		g.mu.Unlock()
		return "", false
	}
	if strings.HasPrefix(p, "\x1b") {
		g.mu.Unlock()
		return "", true // an arrow, or what a terminal says by itself
	}
	var out strings.Builder
	choice := noAnswer
	for _, r := range p {
		switch {
		case r == '\r' || r == '\n':
			choice = slices.Index(g.keys, strings.ToLower(strings.TrimSpace(string(g.line))))
			g.line = nil
			out.WriteString("\r\n")
			if choice < 0 {
				out.WriteString("> ")
			}
		case r == '\b' || r == '\x7f':
			if n := len(g.line); n > 0 {
				g.line = g.line[:n-1]
				out.WriteString("\b \b")
			}
		case r >= ' ' && r != utf8.RuneError && len(g.line) < 60:
			g.line = append(g.line, r)
			out.WriteRune(r)
		}
		if choice >= 0 {
			break
		}
	}
	g.mu.Unlock()
	if choice >= 0 {
		g.Answer(choice)
	}
	return out.String(), true
}
