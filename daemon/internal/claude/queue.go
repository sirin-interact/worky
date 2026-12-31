package claude

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/session"
)

// Claude keeps messages itself: what was sent to be read at its next step, and
// what was typed in the terminal while it worked. It calls its hook for one when
// it is typed, and none when it begins a turn with it. Until its first tool or
// word, which can be a minute later, only the conversation tells of that turn.
// So a turn that ends while a message waits is followed by the next one at once.

// waiting is a message that Claude has and has not read.
type waiting struct {
	id, text string
	at       time.Time // when it came
	note     bool      // of a task, which nobody sees
	prompt   bool      // a hook told of it, so Claude reads it in this turn or the next
	queued   bool      // the conversation says that it waits
	taken    bool      // Claude has taken it, and it is not in the conversation yet
	missed   bool      // no turn began with it when one should have
	// begun is for one that a turn began with, as the hook said. It waits for
	// nothing. But if the turn before had just ended, Claude queued it first,
	// and what the conversation says of that must not be taken for another one.
	begun bool
	typed string // the text of such a one as Claude got it
}

var (
	// How long after a turn the next one may take to begin. Then the message
	// that it should begin with holds nothing up any more.
	nextLimit = 10 * time.Second
	// And how long such a message is shown still.
	missedLimit = time.Minute
)

// interruptLate is how much later than the next turn Claude can call the hook
// Interrupt, which it does not wait for.
const interruptLate = 2 * time.Second

func same(a, b string) bool { return squeeze(a) == squeeze(b) }

func isCommand(text string) bool { return strings.HasPrefix(text, "/") || strings.HasPrefix(text, "!") }

// waits takes in a message that Claude was sent while it works. The caller
// holds c.mu, and Claude waits.
func (c *Source) waits(id, text string) {
	text = strings.TrimSpace(text)
	id = cmp.Or(id, c.sent[text])
	delete(c.sent, text)
	text = session.Asked(text) // as the conversation is read
	for _, m := range c.queue {
		if m.queued && !m.prompt && !m.note && same(m.text, text) {
			m.prompt, m.id = true, cmp.Or(id, m.id)
			c.tellQueue()
			return
		}
	}
	c.wait(&waiting{id: id, text: text, prompt: true})
}

// beginsWith takes in a message that a turn begins with. The caller holds c.mu,
// and Claude waits.
func (c *Source) beginsWith(text string) {
	// With anything else that waited it would have begun before.
	c.unwait(func(m *waiting) bool { return !m.begun })
	m := &waiting{text: session.Asked(strings.TrimSpace(text)), prompt: true, begun: true, typed: text}
	c.wait(m)
	turn := c.turns
	c.later(missedLimit, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if !slices.Contains(c.queue, m) {
			return
		}
		c.unwait(func(o *waiting) bool { return o == m }) // nothing was said of it
		if c.turns == turn {
			c.notBegun()
		}
		c.quiet()
	})
}

// notBegun ends a turn that Claude never had: a hook of the user's kept the
// prompt from it, or the user stopped it before all of the hooks were through.
// Claude tells of neither.
func (c *Source) notBegun() {
	if c.over != nil && !c.proved {
		c.end(false)
	}
}

func (c *Source) wait(m *waiting) {
	if c.tails[""] == nil {
		c.asking("") // from here on, before Claude writes more
	}
	defer c.tellQueue()
	if len(c.queue) >= 100 {
		return
	}
	if m.id == "" {
		c.queues++
		m.id = "k" + strconv.Itoa(c.queues)
	}
	m.at = time.Now().Truncate(time.Millisecond)
	c.queue = append(c.queue, m)
}

// tellQueue tells the views what waits.
func (c *Source) tellQueue() {
	var out []protocol.AgentMessage
	for _, m := range c.queue {
		if !m.note && !m.begun && m.text != "" {
			out = append(out, protocol.AgentMessage{ID: m.id, Text: m.text, Fixed: true})
		}
	}
	c.a.Fixed(out)
	c.quiet()
}

// unwait drops messages from the queue.
func (c *Source) unwait(which func(m *waiting) bool) { c.queue = slices.DeleteFunc(c.queue, which) }

// handsOn reports whether Claude has a message to begin a turn with.
func (c *Source) handsOn() bool {
	return slices.ContainsFunc(c.queue, func(m *waiting) bool { return m.prompt && !m.taken && !m.missed && !m.begun })
}

// queued follows what the conversation says of the queue.
func (c *Source) queued(r *record) {
	sent, _ := texts(r.Content)
	sent = strings.TrimSpace(sent)
	text := session.Asked(sent)
	switch r.Operation {
	case "enqueue":
		if n := asNote(text); n != nil {
			c.note(n)
			c.wait(&waiting{note: true, queued: true})
			break
		}
		// It was told by the hook just before, if in other words at times.
		i := slices.IndexFunc(c.queue, func(m *waiting) bool { return m.prompt && !m.queued && same(m.text, text) })
		if i < 0 && !isCommand(text) {
			i = slices.IndexFunc(c.queue, func(m *waiting) bool { return m.prompt && !m.queued })
		}
		if i >= 0 {
			c.queue[i].queued = true
			break
		}
		c.wait(&waiting{id: c.sent[sent], text: text, queued: true})
		delete(c.sent, sent)
	case "dequeue":
		at, _ := time.Parse(time.RFC3339, r.Time)
		// The first that the conversation has as queued, or what was queued
		// before it was followed.
		first := slices.IndexFunc(c.queue, func(m *waiting) bool { return m.queued && !m.taken })
		if first < 0 {
			first = slices.IndexFunc(c.queue, func(m *waiting) bool { return !m.taken && !m.begun })
		}
		if first < 0 {
			break
		}
		m := c.queue[first]
		if !m.prompt {
			c.unwait(func(o *waiting) bool { return o == m }) // a command, or of a task
			break
		}
		m.taken = true // and stays until the conversation has it
		if at.After(c.takenAt) {
			c.takenAt = at
		}
		if m.begun {
			c.beganAt = at
			break
		}
		c.goesOn(at, true)
	case "remove":
		for _, m := range c.queue {
			if !m.taken && !m.note && !m.begun && same(m.text, text) {
				m.taken = true          // it comes in the middle of the turn
				if len(r.Reason) == 0 { // it was taken back
					c.unwait(func(o *waiting) bool { return o == m })
				}
				break
			}
		}
	case "popAll": // back to the input
		one := func(m *waiting) bool { return !m.taken && !m.note && !m.begun && same(m.text, text) }
		if !slices.ContainsFunc(c.queue, one) {
			one = func(m *waiting) bool { return !m.taken && !m.note && !m.begun }
		}
		c.unwait(one)
	}
	c.tellQueue()
	c.inVain()
}

// read hears that the conversation has a prompt, or a command.
func (c *Source) read(r *record, s *protocol.AgentStep) {
	text := s.Title
	at, _ := time.Parse(time.RFC3339, r.Time)
	switch s.Kind {
	case protocol.StepPrompt:
		if s.Text != nil {
			text = s.Text.Text
		}
		if r.Type == "user" {
			c.goesOn(at, false)
		}
	case protocol.StepCommand:
	default:
		return
	}
	if len(c.queue) == 0 {
		return
	}
	all := strings.Join(strings.Fields(joined(text)), "")
	for _, is := range []func(m *waiting) bool{
		func(m *waiting) bool { return m.taken && same(m.text, text) },
		// Another one can have said the same before this came.
		func(m *waiting) bool { return !m.note && (m.begun || !at.Before(m.at)) && same(m.text, text) },
		// Some may have become one, or it is written in another way.
		func(m *waiting) bool { return m.taken && strings.Contains(all, squeeze(m.text)) },
		func(m *waiting) bool { return m.taken || m.begun },
	} {
		if i := slices.IndexFunc(c.queue, is); i >= 0 {
			c.queue = slices.Delete(c.queue, i, i+1)
			break
		}
	}
	// What else became part of it is gone with the end of the turn.
	c.tellQueue()
	c.inVain()
}

// goesOn hears from the conversation that a turn began at a time. It can be read
// after that turn has ended as well, and then says nothing about now.
func (c *Source) goesOn(at time.Time, begins bool) {
	if at.Before(c.endedAt) {
		return
	}
	c.proved = true
	if c.over == nil && begins {
		c.begin()
		c.due = true
	}
	if c.due {
		c.next, c.beganAt = false, at
	}
	c.due = c.due && !begins
}

// inVain ends a turn that was only expected, when there is nothing any more
// that it could begin with.
func (c *Source) inVain() {
	if c.next && c.due && !c.handsOn() {
		c.end(c.limited)
	}
}

// follows has the next turn begin. due says that it is one for a message that
// waits. If Claude does not go on with it, the turn ends by itself.
func (c *Source) follows(due, limited bool) {
	c.begin()
	c.next, c.due, c.limited = true, due, limited
	turn := c.turns
	c.later(nextLimit, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if !c.next || c.turns != turn {
			return
		}
		for _, m := range c.queue {
			m.missed = m.missed || m.prompt && !m.taken
		}
		c.end(limited)
		c.later(missedLimit, func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.unwait(func(m *waiting) bool { return m.missed })
			c.tellQueue()
		})
	})
}

// ends hears that Claude has ended a turn.
func (c *Source) ends(e event, limited bool) {
	c.moved("")
	at := e.at.Truncate(time.Millisecond) // as exact as the conversation is
	if e.Event == "Interrupt" {
		// Claude may have begun the next turn before this was told. That one is
		// over then, and this is not about the next.
		if c.over != nil && c.takenAt.After(c.beganAt) && at.Sub(c.takenAt) < interruptLate {
			close(c.over)
			c.over = nil
			c.follows(false, limited)
			c.beganAt, c.endedAt = c.takenAt, c.takenAt
			return
		}
		if !c.due { // else it is not known yet when this one began
			at = at.Add(-interruptLate)
			if taken := c.takenAt.Add(time.Millisecond); at.Before(taken) {
				at = taken
			}
		}
	}
	c.endedAt = at
	c.unwait(func(m *waiting) bool { return m.taken && !m.begun })
	c.tellQueue()
	c.end(limited)
}
