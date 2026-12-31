package claude

import (
	"bytes"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/guard"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// How often the files are looked at: soon after a hook, for a while, since the
// conversation is written a moment later. Then now and then.
const (
	soonEvery = 60 * time.Millisecond
	soonTimes = 8
	workEvery = 250 * time.Millisecond
	idleEvery = 2 * time.Second
	metaEvery = 5 * time.Second
	// The most that is read of a file at once.
	maxTake = 4 << 20
)

// tail is a conversation that is followed.
type tail struct {
	agent string
	at    int64 // the end of the last line that was read
	uuid  string
	open  map[string]*protocol.AgentStep // calls without a result, by their IDs
	// The last command, and the last step of thinking.
	command, thought *protocol.AgentStep
	message          string
	counted          string // the answer whose tokens are in there
	in, out          int64
}

// Watch follows a conversation.
func (c *Source) Watch(agent string) (string, func(), error) {
	t := &tail{agent: agent, open: make(map[string]*protocol.AgentStep)}
	f, err := c.open(agent)
	if err == nil {
		defer f.Close()
		if t.at, err = ends(f); err != nil {
			return "", nil, err
		}
		if agent == "" {
			c.learn(lastOf(f, t.at))
		}
	} else if agent != "" && !c.knows(agent) {
		return "", nil, agentview.ErrNotFound
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if w := c.watchers[agent]; w != nil {
		t = w // it goes on where it is, and misses nothing
		delete(c.watchers, agent)
	}
	c.tails[agent] = t
	c.look()
	return strconv.FormatInt(t.at, 10), func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.tails[agent] != t {
			return
		}
		delete(c.tails, agent)
		if c.watches(agent) {
			c.watchers[agent] = t
		}
	}, nil
}

// learn takes over what the end of a conversation says, unless a hook has said
// it already.
func (c *Source) learn(l last) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.mode == "" {
		c.setMode(l.mode)
	}
	if l.usage != nil {
		c.setContext(l.usage.total())
	}
	c.a.Set(func(s *agentview.State) {
		if s.Model == "" {
			s.Model = l.model
		}
	})
}

// look has the files looked at soon. The caller holds c.mu.
func (c *Source) look() {
	if !c.closed && !c.loops && c.needed() {
		c.loops = true
		c.wg.Go(c.loop)
	}
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// needed reports whether there is a reason to look at files. Without a view
// there is one only while Claude asks something or has messages to read, because
// the conversation tells first that it was answered in the terminal or has read
// one, and while subagents run, because one that the user has stopped does not
// say so. The caller holds c.mu.
func (c *Source) needed() bool {
	return len(c.tails)+len(c.follow) > 0 || c.watches("") || c.agentsRun()
}

// watches reports whether a conversation is followed although nobody looks at
// it. That of a subagent is while the terminal asks for it: no hook tells of a
// no there, after which it goes on. The caller holds c.mu.
func (c *Source) watches(agent string) bool {
	if agent == "" {
		return len(c.asks)+len(c.queue) > 0 || c.compacts
	}
	for _, a := range c.asks {
		if a.agent == agent && a.shown() {
			return true
		}
	}
	return false
}

func (c *Source) loop() {
	soon := 0
	var meta time.Time
	for {
		c.mu.Lock()
		if c.closed || !c.needed() {
			c.loops = false
			c.mu.Unlock()
			return
		}
		every := idleEvery
		if soon > 0 {
			every = soonEvery
		} else if !c.live {
			every = metaEvery
		} else if len(c.follow) > 0 || len(c.asks) > 0 || c.over != nil || len(c.tails) > 0 && c.agentsRun() {
			every = workEvery
		}
		c.mu.Unlock()
		select {
		case <-c.ctx.Done():
			return
		case <-c.wake:
			soon = soonTimes
			time.Sleep(5 * time.Millisecond) // a file is not there with the call
		case <-time.After(every):
			soon = max(0, soon-1)
		}
		// It has no caller that a mistake would end instead of the daemon.
		guard.Do("the files of an agent", func() {
			c.takeAll()
			c.takeOutputs()
			if time.Since(meta) > metaEvery {
				meta = time.Now()
				c.checkAgents()
			}
		})
	}
}

func (c *Source) takeAll() {
	c.mu.Lock()
	tails := make([]*tail, 0, len(c.tails)+1)
	for _, t := range c.tails {
		tails = append(tails, t)
	}
	unseen := map[string]bool{"": true}
	for _, a := range c.asks {
		unseen[a.agent] = true
	}
	for agent := range unseen {
		if c.tails[agent] == nil && c.watches(agent) {
			tails = append(tails, c.asking(agent))
		}
	}
	c.mu.Unlock()
	for _, t := range tails {
		for c.take(t) {
		}
	}
}

// asking returns the tail that hears whether an ask was answered in the
// terminal, and whether a message was read. The caller holds c.mu.
func (c *Source) asking(agent string) *tail {
	t := c.watchers[agent]
	if t == nil {
		t = &tail{agent: agent, open: make(map[string]*protocol.AgentStep)}
		if path := c.path(agent); path != "" {
			if info, err := os.Stat(path); err == nil {
				t.at = info.Size()
			}
		}
		c.watchers[agent] = t
	}
	return t
}

// line is a record and where it is.
type line struct {
	r       *record
	at, end int64
}

// take reads what is new in a conversation. It reports whether there is more.
func (c *Source) take(t *tail) (more bool) {
	f, err := c.open(t.agent)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() == t.at {
		return false
	}
	if info.Size() < t.at {
		// It is not the file that it was.
		c.a.StartOver(t.agent)
		t.at = info.Size()
		return false
	}
	size := min(info.Size()-t.at, maxTake)
	buf := make([]byte, size)
	n, err := f.ReadAt(buf, t.at)
	if err != nil && err != io.EOF {
		return false
	}
	buf = buf[:n]
	last := bytes.LastIndexByte(buf, '\n')
	if last < 0 {
		if size < maxTake {
			return false // the rest is on its way
		}
		long, err := lineAt(f, t.at)
		if err != nil {
			return false
		}
		buf, last = append(long, '\n'), len(long)
	}
	var lines []line
	at := t.at
	for text := range bytes.Lines(buf[:last+1]) {
		begin := at
		at += int64(len(text))
		text = bytes.TrimSuffix(text, []byte("\n"))
		if holdsSteps(text) || told(text) {
			if r := newRecord(text); r != nil {
				lines = append(lines, line{r, begin, at})
			}
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if t != c.tails[t.agent] && t != c.watchers[t.agent] {
		return false // nobody wants it any more
	}
	for _, l := range lines {
		// One that nobody has thought of costs the view that record, and no more.
		guard.Do("a record of a conversation", func() {
			if c.back(t, f, l) {
				c.a.StartOver(t.agent)
			}
			c.takeRecord(t, f, l) // which also tells that a prompt was read
		})
	}
	t.at = at
	return info.Size() > at
}

// told tells the lines that are about the session and are no steps.
func told(line []byte) bool {
	return bytes.HasPrefix(line, []byte(`{"type":"permission-mode"`)) || bytes.HasPrefix(line, []byte(`{"type":"queue-operation"`)) ||
		bytes.HasPrefix(line, []byte(`{"type":"call-started"`)) || bytes.HasPrefix(line, []byte(`{"type":"declined-call"`))
}

// back reports whether the user went back to an earlier place before a record,
// which leaves steps that are shown out of the conversation.
func (c *Source) back(t *tail, f *os.File, l line) bool {
	if l.r.UUID == "" {
		return false
	}
	was := t.uuid
	t.uuid = l.r.UUID
	if l.r.Type != "user" || l.r.Meta || len(l.r.Result) > 0 {
		return false
	}
	if l.r.Parent == nil {
		return t.agent == "" && l.r.anew() && backFrom(f, l.at).leaves()
	}
	if was == *l.r.Parent {
		return false
	}
	_, ok := backFrom(f, l.at).skip(*l.r.Parent)
	return ok
}

// takeRecord tells what a record says. The caller holds c.mu.
func (c *Source) takeRecord(t *tail, f *os.File, l line) {
	r := l.r
	end := strconv.FormatInt(l.end, 10)
	if r.Type == "call-started" || r.Type == "declined-call" {
		c.answeredThere(r)
		return
	}
	if t.agent == "" {
		if r.Side {
			return
		}
		switch r.Type {
		case "permission-mode":
			c.setMode(r.Mode)
			return
		case "queue-operation":
			c.queued(r)
			return
		case "assistant":
			c.lives(r)
		case "user":
			// What Claude had scheduled, or another agent sent. A prompt that a
			// hook kept from it has no source.
			if r.Meta && r.Source != "" {
				c.lives(r)
			}
		}
	}
	w := where{agent: t.agent, at: l.at, in: c.in}
	for _, it := range items(r, w) {
		switch {
		case it.finish != nil:
			s := t.open[it.result]
			if s == nil {
				// The call began before this was followed.
				if s = call_(f, l.at, it.result, w); s == nil {
					c.ended(it.result)
					continue
				}
			}
			now := *s
			it.finish(&now)
			delete(t.open, it.result)
			c.ended(it.result)
			c.a.Settle(t.agent, end, now)
		case it.output != nil:
			if t.agent == "" {
				c.shortened(r) // or it says why it was not
			}
			if t.command != nil {
				now := *t.command
				now.Text = it.output
				t.command = nil
				c.a.Settle(t.agent, end, now)
			}
		case it.step != nil:
			if t.agent == "" && it.step.Kind == protocol.StepCompaction {
				c.shortened(r)
			}
			c.takeStep(t, it, end)
			if t.agent == "" {
				c.read(r, it.step)
			}
		}
	}
	if m := r.Message; r.Type == "assistant" && m != nil && m.Usage != nil && !r.APIError {
		c.used(t, m.ID, m.Model, m.Usage)
	}
	c.a.Settle(t.agent, end)
}

func (c *Source) takeStep(t *tail, it item, end string) {
	s := it.step
	switch s.Kind {
	case protocol.StepTool:
		if s.State != protocol.AgentRunning {
			break // a hook, which has ended
		}
		if now := c.calls[s.ID]; now != nil && now.step != nil {
			s.Ms = now.step.Ms
			if !going(now.step.State) {
				s.State = now.step.State
			} else {
				s.State = c.stateOf(s.ID)
			}
			now.step = nil
			if now.over {
				delete(c.calls, s.ID)
			}
		} else if now != nil {
			s.State = c.stateOf(s.ID)
		}
		t.open[s.ID] = s
	case protocol.StepText:
		if t.agent == "" {
			s.ID = c.spoken(s)
		}
	case protocol.StepThinking:
		if t.thought != nil && t.message == it.message {
			more := *s
			*s = *t.thought
			join(s, more)
		}
		t.thought, t.message = s, it.message
	case protocol.StepCommand:
		t.command = s
	}
	if s.Kind != protocol.StepThinking {
		t.thought = nil
	}
	if it.note != nil {
		c.note(it.note)
	}
	c.a.Settle(t.agent, end, *s)
}

func going(s protocol.AgentState) bool {
	return s == protocol.AgentRunning || s == protocol.AgentWaiting
}

// used counts the tokens of an answer, whose blocks are records of their own.
func (c *Source) used(t *tail, message, model string, u *usage) {
	if message == t.counted {
		return
	}
	t.counted = message
	if t.agent != "" {
		c.agentTokens(t.agent, u.total())
		return
	}
	t.in += u.In + u.Written
	t.out += u.Out
	c.a.Used(t.in, t.out)
	if !c.status {
		c.setContext(u.total())
	}
}

func (c *Source) setContext(tokens int64) {
	if c.status {
		return
	}
	now := &protocol.AgentContext{Tokens: tokens}
	if c.window > 0 {
		now.UsedPercent = float64(min(100, tokens*100/c.window))
	}
	c.a.Set(func(s *agentview.State) { s.Context = now })
}

var modes = map[string]protocol.AgentMode{
	"default": protocol.ModeAsk, "manual": protocol.ModeAsk, "acceptEdits": protocol.ModeEdits, "plan": protocol.ModePlan,
	"auto": protocol.ModeAuto, "dontAsk": protocol.ModeDeny, "bypassPermissions": protocol.ModeAll,
}

// setMode notes the mode, in Claude's word for it. The caller holds c.mu.
func (c *Source) setMode(mode string) {
	if mode == "" || mode == c.mode {
		return
	}
	if mode == "plan" {
		c.before = c.mode
	}
	c.mode = mode
	c.free = c.free || mode == "bypassPermissions"
	c.offer()
	c.a.Set(func(s *agentview.State) {
		s.Mode = nil
		if m, ok := modes[mode]; ok {
			s.Mode = &m
		}
	})
}

// spoken is a text that was heard while Claude wrote it.
type spoken struct {
	id   string
	text strings.Builder
	at   string
	told int // how much of it the views have
}

// spoken returns the ID that a text was shown by while it was written, or its
// own. The caller holds c.mu.
func (c *Source) spoken(s *protocol.AgentStep) string {
	text := strings.TrimSpace(s.Text.Text)
	for i, t := range c.said {
		heard := strings.TrimSpace(agentview.Clean(t.text.String()))
		if heard == "" {
			continue
		}
		if strings.HasPrefix(text, heard) || strings.HasPrefix(heard, text) {
			c.said = append(c.said[:i:i], c.said[i+1:]...)
			return t.id
		}
	}
	return s.ID
}
