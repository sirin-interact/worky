package agentview

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/ptytest"
	"github.com/sirin-interact/worky/daemon/internal/session"
	"github.com/sirin-interact/worky/daemon/internal/termlog"
)

// picky is a remote whose agent says no to some messages: to "never" at once,
// and to "no" when it gets it.
type picky struct {
	remote
	unsent []string
}

func (p *picky) Refuses(m Message) error {
	if m.Text == "never" {
		return errors.New("not here")
	}
	return nil
}

func (p *picky) Send(ctx context.Context, m Message) error {
	if m.Text == "no" {
		return fmt.Errorf("%w: it says so", ErrRefused)
	}
	return p.remote.Send(ctx, m)
}

func (p *picky) Unsent(m Message, _ error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.unsent = append(p.unsent, m.Text)
}

// A message that the agent does not take keeps nobody else waiting, and its
// words are not lost.
func TestRefused(t *testing.T) {
	first := retryFirst
	retryFirst = 20 * time.Millisecond
	t.Cleanup(func() { retryFirst = first })
	work, files := t.TempDir(), t.TempDir() // which outlast the session
	m := session.NewManager(termlog.Options{})
	t.Cleanup(m.Shutdown)
	p := &picky{}
	h := New(m, files, func(_ *session.Session, a *Agent) Source { p.a = a; return p })
	t.Cleanup(h.Close)
	argv, env := ptytest.Command(ptytest.Echo)
	s, perr := m.Create(protocol.SessionCreateParams{Cwd: work, Cols: 80, Rows: 24, Command: argv, Env: env})
	if perr != nil {
		t.Fatal(perr)
	}
	a, perr := h.Agent(s.Info().ID)
	if perr != nil {
		t.Fatal(perr)
	}
	// The folder is told once, when the view opens, which can be before the agent
	// takes anything.
	if a.Files() == "" {
		t.Error("there is no folder for files while the agent is not ready")
	}
	a.Set(func(s *State) { s.Can = []protocol.AgentAbility{protocol.CanSend} })
	a.Converse("one")
	a.Begin("t1")
	send := func(text string) *protocol.Error {
		_, perr := a.Send(context.Background(), protocol.AgentSendParams{ID: "message-" + text, Text: text})
		return perr
	}
	wantCode(t, "what the agent never takes", send("never"), protocol.ErrUnavailable)
	for _, text := range []string{"no", "yes"} {
		if perr := send(text); perr != nil {
			t.Fatal(perr)
		}
	}
	a.End(false)
	for i := range 2 * mostRefused { // which has the first one tried each time
		if perr := send(fmt.Sprint("more", i)); perr != nil {
			t.Fatal(perr)
		}
	}
	if p.get(func(*remote) bool { return len(p.unsent) > 0 }) {
		t.Error("tries at the same time count as many")
	}
	until(t, "the others are sent", func() bool { return p.get(func(*remote) bool { return len(p.sent) == 1+2*mostRefused }) })
	if !p.get(func(*remote) bool { return p.sent[0] == "yes" && slices.Equal(p.unsent, []string{"no"}) }) {
		t.Errorf("sent are %q, and not sent %q", p.sent, p.unsent)
	}
	_, perr = a.TakeBack("message-no")
	wantCode(t, "taking back what has left the queue", perr, protocol.ErrNotFound)
}
