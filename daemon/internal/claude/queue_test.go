package claude_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/claude"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// watch notes when a view says that Claude is idle before a text is there, and
// when a message is neither in the queue nor in the conversation.
func (c *client) watch(message, answer string) (wrong func() []string) {
	var out []string
	seen := false
	c.mu.Lock()
	defer c.mu.Unlock()
	c.each = func(st *protocol.AgentStatus, steps []protocol.AgentStep) {
		lines := brief(steps)
		has := func(line string) bool {
			return slices.ContainsFunc(lines, func(l string) bool { return strings.HasPrefix(l, line) })
		}
		waits := slices.ContainsFunc(st.Queue, func(m protocol.AgentMessage) bool { return m.Text == message })
		seen = seen || waits
		if seen && !waits && !has("prompt done "+message) {
			out = append(out, message+" is nowhere")
		}
		if (st.Now == nil || st.Now.Turn == "") && !has("text done "+answer) {
			out = append(out, "it is idle after "+strings.Join(lines, ", "))
		}
	}
	return func() []string {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.each = nil
		return out
	}
}

// A message that Claude has and reads after its turn is to be seen all the
// time, and Claude works from the one turn to the next, however long it thinks
// before its first word.
func TestReadAfterTheTurn(t *testing.T) {
	for name, interrupt := range map[string]bool{"at its end": false, "after an interrupt": true} {
		t.Run(name, func(t *testing.T) {
			c := func() *client { d := start(t); return d.open(d.launch(nil)) }()
			c.send("slow 40")
			turn := c.working()
			wrong := c.watch("ponder 5", "I have thought about it.")
			if queued, perr := c.trySend(protocol.AgentSendParams{ID: "for-later", Text: "ponder 5", Now: true}); perr != nil || queued {
				t.Fatal(queued, perr)
			}
			c.queued("ponder 5 (fixed)")
			if st, _, _ := c.now(); st.Queue[0].ID != "for-later" {
				t.Errorf("it waits as %+v", st.Queue)
			}
			if interrupt {
				if perr := c.a.Interrupt(context.Background(), turn); perr != nil {
					t.Fatal(perr)
				}
			}
			c.says("text done I have thought about it.")
			c.idle()
			c.queued()
			if got := wrong(); len(got) > 0 {
				t.Errorf("on the way: %q", got)
			}
			c.again()
		})
	}
}

// The list of sessions says the same while no view is open.
func TestReadAfterTheTurnUnseen(t *testing.T) {
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	c.v.Close()
	var mu sync.Mutex
	var states []protocol.State
	defer d.sessions.Subscribe(func(_ string, data any) {
		if now, ok := data.(protocol.SessionResult); ok && now.Session.State != nil {
			mu.Lock()
			defer mu.Unlock()
			if n := len(states); n == 0 || states[n-1] != *now.Session.State {
				states = append(states, *now.Session.State)
			}
		}
	})()
	c.send("slow 40")
	until(t, "it works", func() bool { _, ok := c.a.Working(); return ok })
	if _, perr := c.trySend(protocol.AgentSendParams{Text: "ponder 6", Now: true}); perr != nil {
		t.Fatal(perr)
	}
	until(t, "it is done", func() bool { _, ok := c.a.Working(); return !ok })
	other := view(t, c.a, "")
	other.says("text done I have thought about it.")
	mu.Lock()
	defer mu.Unlock()
	if want := []protocol.State{protocol.StateWorking, protocol.StateDone}; !slices.Equal(states, want) {
		t.Errorf("the session was %v", states)
	}
}

// Turns that are shorter than a look at the conversation do not leave one
// behind that never ends.
func TestShortTurns(t *testing.T) {
	claude.SetLimits(t, time.Hour, time.Hour)
	d := start(t)
	c := d.open(d.launch(nil))
	const rounds = 15
	for i := range rounds {
		c.send(fmt.Sprintf("a%d", i))
		for _, name := range []string{"b", "c", "c"} { // the same twice
			if _, perr := c.trySend(protocol.AgentSendParams{Text: fmt.Sprintf("%s%d", name, i), Now: true}); perr != nil {
				t.Fatal(perr)
			}
		}
		c.idle()
		c.queued()
	}
	// The last of them can come after the word that the turn is over.
	c.wait("all messages are there", func(_ *protocol.AgentStatus, steps []protocol.AgentStep, _ []protocol.AgentTask) bool {
		n := 0
		for _, line := range brief(steps) {
			if strings.HasPrefix(line, "prompt done ") {
				n++
			}
		}
		return n >= 4*rounds
	})
	_, steps, _ := c.now()
	said := brief(steps)
	for i := range rounds {
		for name, want := range map[string]int{"a": 1, "b": 1, "c": 2} {
			n := 0
			for _, line := range said {
				if line == fmt.Sprintf("prompt done %s%d", name, i) {
					n++
				}
			}
			if n != want {
				t.Errorf("%s%d is there %d times", name, i, n)
			}
		}
	}
}

// A message that Claude lost keeps it busy no longer than that.
func TestLostMessage(t *testing.T) {
	claude.SetLimits(t, 700*time.Millisecond, 500*time.Millisecond)
	d := start(t)
	c := d.open(d.launch(nil))
	c.send("slow 40")
	c.working()
	if _, perr := c.trySend(protocol.AgentSendParams{Text: "lost for ever", Now: true}); perr != nil {
		t.Fatal(perr)
	}
	c.queued("lost for ever (fixed)")
	c.says("text done This is line 1")
	c.idle()
	c.queued()
	c.send("hello")
	c.says("text done You said:|hello")
	c.idle()
}

// What the user takes back in the terminal begins no turn.
func TestTakenBackInTheTerminal(t *testing.T) {
	claude.SetLimits(t, time.Hour, time.Hour)
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	c.send("slow 60")
	c.working()
	if _, perr := c.trySend(protocol.AgentSendParams{Text: "changed my mind", Now: true}); perr != nil {
		t.Fatal(perr)
	}
	c.queued("changed my mind (fixed)")
	screen(t, s, "Try \"fix the tests\"")
	s.Typed([]byte("\x1b[A"))
	s.Input([]byte("\x1b[A"))
	c.queued()
	c.idle()
	screen(t, s, "changed my mind")
}
