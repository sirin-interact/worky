package claude

import (
	"encoding/json"
	"hash/fnv"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

const (
	// A question that is not told as one within this time is one that only the
	// terminal shows.
	tellLimit = 1500 * time.Millisecond
	// What was heard and is not in the conversation this long after the turn
	// did not come to be.
	settleLimit = 3 * time.Second
	// A conversation that is not shorter after this long will not be, most likely.
	compactLimit = 5 * time.Minute
)

// event is a call of a hook.
type event struct {
	at         time.Time // when it came
	Event      string
	Session    string `json:"session_id"`
	Agent      string `json:"agent_id"`
	Kind       string `json:"agent_type"`
	Mode       string `json:"permission_mode"`
	Model      string `json:"model"`
	Effort     struct{ Level string }
	Window     struct{ Size int64 }
	Tool       string
	ToolUse    string
	Input      json.RawMessage
	Response   json.RawMessage
	Ms         int64
	Error      string
	Prompt     string
	PromptID   string
	Message    string
	Final      bool
	Delta      string
	Notice     string
	Trigger    string
	Suggest    json.RawMessage
	Background []background
	Tasks      bool // that Background was told
	Scheduled  []json.RawMessage
	Percent    *float64
	Tokens     int64
}

type background struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Description string `json:"description"`
	Command     string `json:"command"`
	Agent       string `json:"agent_type"`
}

var wanted = map[string]bool{
	"hook_event_name": true, "session_id": true, "agent_id": true, "agent_type": true, "permission_mode": true, "model": true,
	"effort": true, "context_window": true, "tool_name": true, "tool_use_id": true, "tool_input": true, "tool_response": true,
	"duration_ms": true, "error": true, "prompt": true, "prompt_id": true, "message_id": true, "final": true, "delta": true,
	"notification_type": true, "permission_suggestions": true, "background_tasks": true,
	"session_crons": true, "trigger": true,
}

func readEvent(body io.Reader) (e event, err error) {
	fields, err := readFields(body, wanted)
	if err != nil {
		return e, err
	}
	var window struct {
		Size int64    `json:"context_window_size"`
		Used *float64 `json:"used_percentage"`
		In   int64    `json:"total_input_tokens"`
		Out  int64    `json:"total_output_tokens"`
	}
	for name, to := range map[string]any{
		"hook_event_name": &e.Event, "session_id": &e.Session, "agent_id": &e.Agent, "agent_type": &e.Kind,
		"permission_mode": &e.Mode, "effort": &e.Effort, "context_window": &window, "tool_name": &e.Tool,
		"tool_use_id": &e.ToolUse, "duration_ms": &e.Ms, "error": &e.Error, "prompt": &e.Prompt, "prompt_id": &e.PromptID, "message_id": &e.Message,
		"final": &e.Final, "delta": &e.Delta, "notification_type": &e.Notice, "trigger": &e.Trigger, "background_tasks": &e.Background,
		"session_crons": &e.Scheduled,
	} {
		if raw := fields[name]; raw != nil {
			// One that is not as expected is left out, and does not cost the
			// others.
			_ = json.Unmarshal(raw, to)
		}
	}
	// A hook has the model as its name, and the status line as an object.
	var model struct {
		ID string `json:"id"`
	}
	if raw := fields["model"]; raw != nil && json.Unmarshal(raw, &e.Model) != nil {
		_ = json.Unmarshal(raw, &model)
		e.Model = model.ID
	}
	e.Input, e.Response, e.Suggest = fields["tool_input"], fields["tool_response"], fields["permission_suggestions"]
	_, e.Tasks = fields["background_tasks"]
	e.Window.Size, e.Percent, e.Tokens = window.Size, window.Used, window.In+window.Out
	return e, nil
}

// Hook hears one call. It answers at once, except while keys go to the
// terminal and while the user is asked.
func (c *Source) Hook(w http.ResponseWriter, r *http.Request, body io.Reader) {
	at := time.Now()
	e, err := readEvent(body)
	if err != nil {
		return // which is an empty answer, as good as none
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	typing := c.typing
	c.mu.Unlock()
	e.at = at
	if e.Event == "PreToolUse" && typing != nil {
		// Before a tool there can be a dialog, and none may open under the
		// keys.
		select {
		case <-typing:
		case <-time.After(typingLimit):
		case <-r.Context().Done():
		}
		// The keys can have changed these since it was called.
		e.Mode, e.Model, e.Effort.Level = "", "", ""
	}
	if e.Event == "PermissionRequest" {
		c.permission(w, r, e)
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hear(e)
	c.look()
}

// hear takes in an event. The caller holds c.mu.
func (c *Source) hear(e event) {
	main := e.Agent == ""
	if main {
		c.setMode(e.Mode)
		if e.Window.Size > 0 && e.Event != "StatusLine" {
			c.window = e.Window.Size
		}
		if e.Model != "" {
			c.changes(e.Model)
		}
		if e.Window.Size > 0 && e.Event != "StatusLine" {
			c.sized = plain(c.a.Model())
		}
		if e.Effort.Level != "" {
			c.a.Set(func(s *agentview.State) { s.Effort = e.Effort.Level })
		}
	}
	if (e.Event == "MessageDisplay" || e.Event == "PreToolUse") && main && e.PromptID != "" && e.PromptID == c.stopped {
		return // sent before Claude was stopped, and the record has what came of it
	}
	if e.Event == "MessageDisplay" && main && c.over == nil && e.Message != "" && e.Message == c.message {
		return // the rest of what it said last, shown late, is no new turn
	}
	switch e.Event {
	case "StatusLine":
		if e.Percent != nil {
			c.status = true
			now := &protocol.AgentContext{Tokens: e.Tokens, UsedPercent: *e.Percent}
			c.a.Set(func(s *agentview.State) { s.Context = now })
		}
	case "UserPromptSubmit":
		if !main {
			return
		}
		c.prompted(e)
	case "PreToolUse":
		if main {
			c.begin()
			c.proved = true
			c.a.Doing(protocol.DoingTool, "")
			c.passed()
		}
		c.called(e)
	case "PostToolUse", "PostToolUseFailure":
		if main {
			c.passed()
		}
		state := protocol.AgentDone
		if e.Event == "PostToolUseFailure" {
			state = protocol.AgentFailed
		}
		c.finished(e, state)
	case "MessageDisplay":
		if main {
			c.begin()
			c.proved, c.message = true, e.Message
			c.speaks(e)
		}
	case "SubagentStart":
		c.agentStarts(e)
	case "SubagentStop":
		c.agentStops(e)
	case "PreCompact":
		if main {
			c.compact(e.Trigger == "manual")
		}
	case "PostCompact":
		if main {
			c.compacted(true)
			c.a.Doing(protocol.DoingThink, "") // if it was in a turn
		}
	case "Notification":
		if len(c.asks) == 0 && c.live && e.Notice != "" {
			c.unknownAsk("", "", nil)
		}
	case "Stop", "StopFailure":
		if !main {
			return
		}
		if e.Tasks {
			c.runs(e.Background)
		}
		// Older versions do not tell of both, and then it is not known.
		settled := e.Background != nil && e.Scheduled != nil && len(e.Background)+len(e.Scheduled) == 0
		c.a.Set(func(s *agentview.State) { s.Settled = settled })
		c.ends(e, e.Event == "StopFailure" && e.Error == "rate_limit")
	case "Interrupt":
		if main {
			c.stopped = e.PromptID
			c.ends(e, false)
		}
	case "SessionEnd":
		if main {
			c.queue = nil
			c.ends(e, false)
		}
	}
}

// begin notes that Claude works, if it did not. Not every turn begins with a
// prompt: a queued one was told when it was typed. The caller holds c.mu.
func (c *Source) begin() {
	c.next, c.compacts = false, false
	if c.over != nil {
		return
	}
	c.beganAt, c.proved = time.Now(), false
	c.turns++
	c.over = make(chan struct{})
	if t := c.tails[""]; t != nil {
		t.in, t.out = 0, 0
	}
	c.a.Begin("t" + strconv.Itoa(c.turns) + "_" + strconv.FormatInt(time.Now().UnixMilli(), 36))
}

// end ends the turn, and has the next one follow when there is one. The caller
// holds c.mu.
func (c *Source) end(limited bool) {
	if c.over != nil {
		close(c.over)
		c.over = nil
	}
	turn := c.turns
	if c.next, c.due = false, false; c.handsOn() {
		c.follows(true, limited)
	} else {
		c.a.End(limited)
	}
	c.later(settleLimit, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.over == nil {
			clear(c.sent)
		}
		if c.turns != turn && c.over != nil {
			return // the next one ends as well
		}
		// Tools of a turn that is over have ended with it.
		for id, now := range c.calls {
			if now.agent == "" && time.Since(now.at) > settleLimit {
				c.drop(id)
			}
		}
		for _, t := range c.said {
			c.a.Gone("", t.id)
		}
		c.said = nil
	})
}

// prompted hears a prompt: one that begins a turn, or that waits behind it.
func (c *Source) prompted(e event) {
	n := asNote(e.Prompt)
	if n != nil {
		c.note(n)
	}
	c.sess.Report(protocol.Report{Conversation: &e.Session})
	c.sess.Sent()
	x, id := c.expect, ""
	if x != nil && x.fits(e.Prompt) {
		id = x.id
	} else {
		x = nil
	}
	switch {
	case c.over == nil:
		c.moved("")
		c.begin()
		if n == nil {
			c.beginsWith(e.Prompt)
		}
	case n != nil:
		c.next = false // it is told of one when a turn begins with it
	default:
		c.waits(id, e.Prompt)
	}
	if x != nil {
		c.expect = nil
		close(x.came)
	}
	draft := c.sess.Unsent()
	c.a.Set(func(s *agentview.State) { s.Draft = draft })
}

// compact hears that Claude makes the conversation shorter. In a turn that is a
// part of it. When the user has asked for it, it is one alone, since it can take
// minutes. Nobody waits for what Claude does by itself while it rests.
func (c *Source) compact(asked bool) {
	if c.over == nil {
		if !asked {
			return
		}
		c.a.Set(func(s *agentview.State) { c.rested = s.Settled })
		c.full = c.sess.Info().Limited
		c.begin()
		c.compacts = true
		turn := c.turns
		c.later(compactLimit, func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			if c.turns == turn {
				c.compacted(false)
			}
		})
	} else if !asked && len(c.mine()) > 0 {
		return // Claude gets it ready in the background, and works on
	}
	c.a.Doing(protocol.DoingCompact, "")
	c.look()
}

// compacted ends a turn that was for that alone. Unless it is done, a limit that
// was reached before is still there.
func (c *Source) compacted(done bool) {
	if !c.compacts {
		return
	}
	c.compacts = false
	c.a.Set(func(s *agentview.State) { s.Settled = c.rested })
	c.end(c.full && !done)
	c.quiet()
}

// shortened hears from the conversation that it was made shorter, or why not. No
// hook tells when the user stops that, or a hook of theirs does.
func (c *Source) shortened(r *record) {
	if at, _ := time.Parse(time.RFC3339, r.Time); c.compacts && !at.Before(c.beganAt.Truncate(time.Millisecond)) {
		c.compacted(r.Subtype == "compact_boundary")
	}
}

// lives hears from the conversation that Claude has answered in this turn.
func (c *Source) lives(r *record) {
	if at, _ := time.Parse(time.RFC3339, r.Time); !at.Before(c.beganAt.Truncate(time.Millisecond)) {
		c.proved = true
	}
}

func printOf(name, agent string, input json.RawMessage) string {
	h := fnv.New64a()
	_, _ = h.Write(input)
	return name + "/" + agent + "/" + strconv.FormatUint(h.Sum64(), 36)
}

// called hears that a tool is about to be used.
func (c *Source) called(e event) {
	if e.ToolUse == "" || len(c.calls) > 1000 {
		return
	}
	now := &call{id: e.ToolUse, name: e.Tool, agent: e.Agent, print: printOf(e.Tool, e.Agent, e.Input), at: time.Now()}
	if isAgent(e.Tool) {
		now.in = decode(e.Input)
	}
	c.calls[e.ToolUse] = now
	if e.Agent != "" {
		c.agentUses(e.Agent)
	}
	if t := c.tails[e.Agent]; t != nil && t.open[e.ToolUse] == nil {
		now.step = &protocol.AgentStep{
			ID: e.ToolUse, Kind: protocol.StepTool, State: protocol.AgentRunning, At: agentview.Now(),
			Tool: describe(e.Tool, e.Input, c.in, noRef),
		}
		c.a.Live(e.Agent, *now.step)
	}
	if asksUser(e.Tool) {
		input := e.Input
		c.later(tellLimit, func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			if c.calls[now.id] == now && !now.asked && !now.over {
				c.unknownAsk(now.agent, now.id, &permission{tool: now.name, input: input})
			}
		})
	}
}

// noRef cuts a text of something that is in no file yet.
func noRef(text string, limit int, _ string) *protocol.AgentText {
	return agentview.Cut(text, limit, "")
}

// change tells how far a call is. The caller holds c.mu.
func (c *Source) change(now *call, change func(s *protocol.AgentStep)) {
	if t := c.tails[now.agent]; t != nil {
		if s := t.open[now.id]; s != nil {
			next := *s
			change(&next)
			t.open[now.id] = &next
			c.a.Settle(now.agent, "", next)
			return
		}
	}
	if now.step != nil {
		next := *now.step
		change(&next)
		now.step = &next
		c.a.Live(now.agent, next)
	}
}

// finished hears the end of a call.
func (c *Source) finished(e event, state protocol.AgentState) {
	now := c.calls[e.ToolUse]
	if now == nil {
		return
	}
	var r toolResult
	if json.Unmarshal(e.Response, &r) != nil {
		r = toolResult{}
	}
	if isShell(e.Tool) && r.Background != "" {
		c.commandRuns(r.Background, now, e.Input, e.Response)
	}
	if isAgent(e.Tool) && r.Agent != "" {
		c.agentKnown(r.Agent, now, r.Status == "async_launched")
	}
	c.change(now, func(s *protocol.AgentStep) {
		s.State, s.Ms = state, e.Ms
		if s.Tool == nil {
			return
		}
		t := *s.Tool
		if state == protocol.AgentFailed {
			t.ExitCode = codeIn(firstLine(e.Error))
			t.Output = noRef(e.Error, agentview.MaxInOut, "")
		} else if t.TaskID = first(r.Background, r.Agent); t.TaskID == "" && isShell(e.Tool) {
			zero := 0
			t.ExitCode = &zero
		}
		s.Tool = &t
	})
	if e.Tool == "ExitPlanMode" && state == protocol.AgentDone {
		c.sess.Tuned() // it may do things now that it would ask about after another start
	}
	c.stray(now, e.Input)
	c.ended(e.ToolUse)
	if e.Agent == "" && !slices.ContainsFunc(c.mine(), func(o *call) bool { return o != now }) {
		c.a.Doing(protocol.DoingThink, "")
	}
}

// mine returns the calls of the conversation itself that go on.
func (c *Source) mine() (out []*call) {
	for _, now := range c.calls {
		if now.agent == "" && !now.over {
			out = append(out, now)
		}
	}
	return out
}

// ended forgets a call that has ended, with its ask. If its step is not in the
// conversation yet, it stays until then.
func (c *Source) ended(id string) {
	now := c.calls[id]
	if now == nil {
		return
	}
	c.settled(id)
	now.over = true
	c.strays(now)
	if now.step == nil {
		delete(c.calls, id)
		return
	}
	c.later(4*settleLimit, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.calls[id] == now {
			c.drop(id)
		}
	})
}

// drop forgets a call, and takes back a step that is in no conversation.
func (c *Source) drop(id string) {
	now := c.calls[id]
	if now == nil {
		return
	}
	if now.step != nil {
		c.a.Gone(now.agent, id)
	}
	c.settled(id)
	delete(c.calls, id)
}

// answeredThere hears from the conversation that the terminal had an answer.
func (c *Source) answeredThere(r *record) {
	if now := c.calls[r.ToolUse]; now != nil && now.ask != "" {
		c.settled(now.id)
	} else if now != nil {
		c.stray(now, r.Input)
	}
}

// stray ends the ask of a call that is not known to be its own, because a hook of
// the user's has changed the input. It is told by the input that the call has now.
func (c *Source) stray(now *call, input json.RawMessage) {
	if now.ask != "" || len(input) == 0 {
		return
	}
	print := printOf(now.name, now.agent, input)
	if id, _ := c.oldest(func(a *asked) bool { return a.call == "" && a.print == print }); id != "" {
		c.forgetAsk(id)
	}
}

// strays does so when a call has ended and more is asked than there are calls to
// ask about. The terminal shows one after the other, so the oldest was answered.
func (c *Source) strays(ended *call) {
	open := 0
	for _, now := range c.calls {
		if now.name == ended.name && now.agent == ended.agent && now.ask == "" && !now.over {
			open++
		}
	}
	for {
		id, n := c.oldest(func(a *asked) bool { return a.call == "" && a.agent == ended.agent && a.tool == ended.name })
		if n <= open {
			return
		}
		c.forgetAsk(id)
	}
}

// oldest returns the first of the asks that are meant, and how many there are.
func (c *Source) oldest(which func(a *asked) bool) (first string, n int) {
	for id, a := range c.asks {
		if !which(a) {
			continue
		}
		if n++; first == "" || a.at.Before(c.asks[first].at) {
			first = id
		}
	}
	return first, n
}

// forgetAsk ends an ask that no call is known to wait for.
func (c *Source) forgetAsk(id string) {
	c.asks[id].release(nil)
	delete(c.asks, id)
	c.a.Settled(id)
	c.quiet()
}

// settled ends the ask of a call, whoever answered it. The caller holds c.mu.
func (c *Source) settled(id string) {
	now := c.calls[id]
	if now == nil || now.ask == "" {
		return
	}
	ask := now.ask
	now.ask, now.at = "", time.Now()
	if a := c.asks[ask]; a != nil {
		if there := a.release(nil) || a.out == nil || a.back; there && slices.ContainsFunc(a.rules, func(r rule) bool {
			return r.Type != "setMode" && r.Destination == "session"
		}) {
			c.sess.Tuned() // that may be what was chosen, and another start does not know of it
		}
		delete(c.asks, ask)
	}
	c.a.Settled(ask)
	c.change(now, func(s *protocol.AgentStep) {
		if s.State == protocol.AgentWaiting {
			s.State = protocol.AgentRunning
		}
	})
	c.quiet()
}

// moved ends the asks of an agent that does something else now. The caller
// holds c.mu.
func (c *Source) moved(agent string) {
	for id, a := range c.asks {
		if a.agent != agent {
			continue
		}
		if a.call != "" && c.calls[a.call] != nil {
			c.settled(a.call)
			continue
		}
		c.forgetAsk(id)
	}
	c.quiet()
}

// passed ends the asks that only the terminal knew more about: Claude goes on.
// It can do that beside one that the hook told of.
func (c *Source) passed() {
	for id, a := range c.asks {
		if a.call == "" && a.agent == "" && a.out == nil {
			c.forgetAsk(id)
		}
	}
	c.quiet()
}

func (c *Source) quiet() {
	for agent := range c.watchers {
		if !c.watches(agent) {
			delete(c.watchers, agent)
		}
	}
}

// speaks hears a piece of a text.
func (c *Source) speaks(e event) {
	if e.Message == "" {
		return
	}
	c.a.Doing(protocol.DoingWrite, "")
	id := "m_" + e.Message
	i := slices.IndexFunc(c.said, func(t *spoken) bool { return t.id == id })
	if i < 0 {
		if len(c.said) > 50 {
			c.said = c.said[1:]
		}
		c.said = append(c.said, &spoken{id: id, at: agentview.Now()})
		i = len(c.said) - 1
	}
	t := c.said[i]
	before := t.text.Len()
	if before < agentview.MaxSaid {
		t.text.WriteString(e.Delta)
	}
	if c.tails[""] != nil {
		text := t.text.String()
		switch {
		case strings.TrimSpace(text) == "":
		case before == 0 || e.Final || t.told != before:
			s := protocol.AgentStep{ID: id, Kind: protocol.StepText, State: protocol.AgentRunning, At: t.at, Text: agentview.Growing(text, agentview.MaxSaid)}
			if e.Final {
				s.State, s.Text = protocol.AgentDone, noRef(text, agentview.MaxSaid, "")
			}
			c.a.Live("", s)
			t.told = len(text)
		case before < agentview.MaxSaid: // or the rest comes with the record
			c.a.Append("", id, agentview.Clean(e.Delta))
			t.told = len(text)
		}
	}
	if e.Final {
		c.a.Doing(protocol.DoingThink, "")
	}
}
