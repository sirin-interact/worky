package claude

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// Claude asks with the hook PermissionRequest: whether it may use a tool, and
// the questions and plans that are tools themselves. The call stays open until
// there is an answer, so an answer can reach nothing else. For its own calls
// Claude shows a dialog in the terminal at the same time, and whoever is first
// has it. For a subagent in the background it shows none before the call is
// over, which is why an ask is handed back when no client can answer it.

// asked is an ask that is open.
type asked struct {
	call, agent string
	tool, print string    // of the request, to tell its call by when call is ""
	at          time.Time // when it came
	given       time.Time // when the terminal got it
	input       json.RawMessage
	rules       []rule
	modes       map[string]string // by the choice, in Claude's words
	out         chan []byte       // nil when only the terminal can answer
	once        sync.Once
	back        bool // the terminal asks, since no client can
}

// shown reports whether the terminal shows a dialog for the ask. For a subagent
// it does so only once the ask was handed back.
func (a *asked) shown() bool { return a.agent == "" || a.out == nil || a.back }

// release ends the call of the hook, with an answer or none.
func (a *asked) release(answer []byte) (first bool) {
	if a.out == nil {
		return false
	}
	a.once.Do(func() {
		first = true
		a.out <- answer // it has room for one
	})
	return first
}

// permission is a request, by whatever hook it was told.
type permission struct {
	tool    string
	input   json.RawMessage
	suggest json.RawMessage
}

// rule is something Claude offers to remember.
type rule struct {
	raw         json.RawMessage
	Type        string   `json:"type"`
	Behavior    string   `json:"behavior"`
	Destination string   `json:"destination"`
	Mode        string   `json:"mode"`
	Directories []string `json:"directories"`
	Rules       []struct {
		Tool    string `json:"toolName"`
		Content string `json:"ruleContent"`
	} `json:"rules"`
}

var scopes = map[string]protocol.AgentScope{
	"session": protocol.ScopeSession, "localSettings": protocol.ScopeProject, "userSettings": protocol.ScopeUser,
}

// describeAsk returns what a client sees of a request.
func (c *Source) describeAsk(a *asked, p permission) protocol.AgentAsk {
	in := decode(p.input)
	ask := protocol.AgentAsk{
		ID: agentview.NewID("q_"), Kind: protocol.AskPermission, At: agentview.Now(), TaskID: a.agent, StepID: a.call,
	}
	switch p.tool {
	case "AskUserQuestion":
		ask.Kind = protocol.AskQuestion
		for i, q := range in.Questions {
			next := protocol.AgentQuestion{
				ID: strconv.Itoa(i + 1), Title: agentview.Line(q.Header), Text: agentview.Clean(q.Question), Many: q.Many, Other: true,
				Options: []protocol.AgentOption{},
			}
			for j, o := range q.Options {
				next.Options = append(next.Options, protocol.AgentOption{ID: strconv.Itoa(j + 1), Label: agentview.Line(o.Label), Text: agentview.Clean(o.Description)})
			}
			ask.Questions = append(ask.Questions, next)
		}
		return ask
	case "ExitPlanMode":
		ask.Kind, ask.Text = protocol.AskPlan, noRef(in.Plan, agentview.MaxPatch, "")
		a.modes = make(map[string]string)
		add := func(mode string) {
			m, ok := modes[mode]
			if !ok || mode == "plan" || slices.ContainsFunc(ask.Choices, func(c protocol.AgentChoice) bool { return c.Mode == m }) {
				return
			}
			id := "allow-" + string(m)
			a.modes[id] = mode
			ask.Choices = append(ask.Choices, protocol.AgentChoice{ID: id, Decision: protocol.Allow, Mode: m})
		}
		// The mode of before the plan comes first.
		for _, mode := range []string{c.before, "acceptEdits", "default"} {
			add(mode)
		}
	default:
		ask.Tool = describe(p.tool, p.input, c.in, noRef)
		if in.Description != "" {
			ask.Text = noRef(in.Description, agentview.MaxInOut, "")
		}
		ask.Choices = append(ask.Choices, protocol.AgentChoice{ID: "allow", Decision: protocol.Allow})
		var raws []json.RawMessage
		_ = json.Unmarshal(p.suggest, &raws)
		for _, raw := range raws {
			r := rule{raw: raw}
			if json.Unmarshal(raw, &r) != nil {
				continue
			}
			choice, ok := r.choice()
			if !ok || len(a.rules) >= 5 {
				continue
			}
			a.rules = append(a.rules, r)
			choice.ID = "allow-" + strconv.Itoa(len(a.rules))
			ask.Choices = append(ask.Choices, choice)
		}
	}
	ask.Choices = append(ask.Choices, protocol.AgentChoice{ID: "deny", Decision: protocol.Deny, Reply: true})
	return ask
}

// choice says what a rule comes to, if that can be said in full.
func (r rule) choice() (c protocol.AgentChoice, ok bool) {
	c.Decision = protocol.Allow
	if c.Scope, ok = scopes[r.Destination]; !ok {
		return c, false
	}
	switch r.Type {
	case "setMode":
		c.Mode, ok = modes[r.Mode]
		c.Scope = ""
		return c, ok
	case "addDirectories":
		c.Rule = strings.Join(r.Directories, ", ")
	case "addRules":
		if r.Behavior != "allow" {
			return c, false
		}
		var rules []string
		for _, one := range r.Rules {
			if isShell(one.Tool) && one.Content != "" {
				rules = append(rules, one.Content)
			} else if one.Content != "" {
				rules = append(rules, one.Tool+"("+one.Content+")")
			} else {
				rules = append(rules, one.Tool)
			}
		}
		c.Rule = strings.Join(rules, ", ")
	default:
		return c, false
	}
	return c, c.Rule != ""
}

// permission has the user asked, and answers the hook.
func (c *Source) permission(w http.ResponseWriter, r *http.Request, e event) {
	c.mu.Lock()
	if e.Agent == "" {
		c.begin()
		c.setMode(e.Mode)
	}
	a := &asked{agent: e.Agent, tool: e.Tool, print: printOf(e.Tool, e.Agent, e.Input), input: e.Input, out: make(chan []byte, 1)}
	now := c.callOf(e.Tool, e.Agent, a.print)
	if now != nil {
		c.settled(now.id) // what was only guessed of it
		a.call = now.id
	}
	ask := c.describeAsk(a, permission{e.Tool, e.Input, e.Suggest})
	ask.Here = len(e.Input) > 0 && !(e.Tool == "AskUserQuestion" && len(ask.Questions) == 0)
	if !ask.Here {
		a.out = nil
	}
	c.open_(ask.ID, a, now)
	held := c.a.Ask(ask)
	c.look()
	c.mu.Unlock()
	if !held {
		c.HandBack(ask.ID)
		return // Claude asks in the terminal, and the ask stays until it is over
	}
	// The user can take their time, which the server gives nobody else.
	_ = http.NewResponseController(w).SetReadDeadline(time.Time{})
	select {
	case answer := <-a.out:
		if answer != nil {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(answer)
		}
	case <-r.Context().Done():
		// Claude does not wait any more.
		c.mu.Lock()
		if c.asks[ask.ID] == a {
			if now != nil && now.ask == ask.ID {
				c.settled(now.id)
			} else {
				delete(c.asks, ask.ID)
				c.a.Settled(ask.ID)
			}
		}
		c.mu.Unlock()
	case <-c.ctx.Done():
	}
}

// open_ notes an ask. The caller holds c.mu.
func (c *Source) open_(id string, a *asked, now *call) {
	c.asks[id] = a
	a.at = time.Now()
	a.given = a.at
	if now != nil {
		now.ask, now.asked = id, true
		c.change(now, func(s *protocol.AgentStep) { s.State = protocol.AgentWaiting })
	}
}

// callOf returns the call that a request is about. The request does not name
// it, and came right after it. A hook of the user's can have changed the input in
// between. Then it is the only call that it can be about, or not known.
func (c *Source) callOf(tool, agent, print string) *call {
	var found, other *call
	others := 0
	for _, now := range c.calls {
		if now.name != tool || now.agent != agent || now.over || now.ask != "" && c.asks[now.ask] != nil && c.asks[now.ask].out != nil {
			continue
		}
		if now.print != print {
			other = now
			others++
		} else if found == nil || now.at.After(found.at) {
			found = now
		}
	}
	if found == nil && others == 1 {
		return other
	}
	return found
}

// unknownAsk tells of something that only the terminal shows. The caller holds
// c.mu.
func (c *Source) unknownAsk(agent, id string, p *permission) {
	a := &asked{agent: agent, call: id}
	ask := protocol.AgentAsk{ID: agentview.NewID("q_"), Kind: protocol.AskOther, At: agentview.Now(), TaskID: agent, StepID: id}
	if p != nil {
		ask = c.describeAsk(a, *p)
	}
	c.open_(ask.ID, a, c.calls[id])
	c.a.Ask(ask)
	c.look()
}

// HandBack has Claude ask in its terminal.
func (c *Source) HandBack(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if a := c.asks[id]; a != nil && !a.back {
		a.back, a.given = true, time.Now()
		if c.tails[a.agent] == nil {
			c.asking(a.agent) // from here on, before there is an answer
		}
		a.release(nil)
		c.look()
	}
}

// What Claude Code tells Claude after a No in the terminal, as of 2.1.354. What
// the user said about it comes behind it. On its own Claude takes that for what
// the tool gave back, and tries the tool again.
const (
	refusal     = "The user doesn't want to proceed with this tool use. The tool use was rejected (eg. if it was a file edit, the new_string was NOT written to the file). "
	refusalSaid = "To tell you how to proceed, the user said:\n"
	refusalStop = "STOP what you are doing and wait for the user to tell you how to proceed."
)

// refused returns what the user said when they refused a call.
func refused(text string) string {
	rest, ok := strings.CutPrefix(text, refusal)
	if !ok {
		return text
	}
	said, _ := strings.CutPrefix(rest, refusalSaid)
	if strings.HasPrefix(said, refusalStop) {
		return ""
	}
	return said
}

type decision struct {
	Behavior    string            `json:"behavior"`
	Input       json.RawMessage   `json:"updatedInput,omitempty"`
	Permissions []json.RawMessage `json:"updatedPermissions,omitempty"`
	Message     string            `json:"message,omitempty"`
	Interrupt   bool              `json:"interrupt,omitempty"`
}

// Answer passes an answer on.
func (c *Source) Answer(ctx context.Context, ask protocol.AgentAsk, p protocol.AgentAnswerParams) error {
	if ask.Kind == protocol.AskTrust {
		return c.answerTrust(ctx, p.Choice)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	a := c.asks[ask.ID]
	if a == nil {
		return agentview.ErrOver
	}
	d := decision{Behavior: "allow"}
	switch {
	case ask.Kind == protocol.AskQuestion:
		input, err := answered(a.input, ask, p)
		if err != nil {
			return err
		}
		d.Input = input
	case p.Choice == "deny":
		// Without a word it is as if No was chosen in the terminal, which ends
		// the turn.
		d.Behavior, d.Message = "deny", refusal+refusalSaid+p.Text
		if strings.TrimSpace(p.Text) == "" {
			d.Message, d.Interrupt = refusal+refusalStop, true
		}
	case ask.Kind == protocol.AskPlan:
		d.Input = a.input
		mode, _ := json.Marshal(map[string]string{"type": "setMode", "mode": a.modes[p.Choice], "destination": "session"})
		d.Permissions = []json.RawMessage{mode}
	default:
		if n, err := strconv.Atoi(strings.TrimPrefix(p.Choice, "allow-")); err == nil && n >= 1 && n <= len(a.rules) {
			r := a.rules[n-1]
			d.Permissions = []json.RawMessage{r.raw}
			if r.Type == "setMode" {
				c.sess.Remoded()
			} else if r.Destination == "session" {
				c.sess.Tuned() // another start does not know of it
			}
		}
	}
	var out struct {
		Output struct {
			Event    string   `json:"hookEventName"`
			Decision decision `json:"decision"`
		} `json:"hookSpecificOutput"`
	}
	out.Output.Event, out.Output.Decision = "PermissionRequest", d
	data, err := json.Marshal(out)
	if err != nil {
		return err
	}
	if !a.release(data) {
		return agentview.ErrOver
	}
	delete(c.asks, ask.ID)
	if now := c.calls[a.call]; now != nil && now.ask == ask.ID {
		now.ask, now.at = "", time.Now()
		c.change(now, func(s *protocol.AgentStep) { s.State = protocol.AgentRunning })
	}
	c.quiet()
	c.look()
	return nil
}

// answered returns the input of a question with the answers in it.
func answered(input json.RawMessage, ask protocol.AgentAsk, p protocol.AgentAnswerParams) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(input, &fields); err != nil {
		return nil, err
	}
	asked := decode(input).Questions
	answers := make(map[string]string)
	for i, q := range ask.Questions {
		at := slices.IndexFunc(p.Answers, func(a protocol.AgentAnswer) bool { return a.QuestionID == q.ID })
		if at < 0 || i >= len(asked) {
			return nil, agentview.ErrOver
		}
		var chosen []string
		for _, id := range p.Answers[at].Options {
			n, _ := strconv.Atoi(id)
			if n < 1 || n > len(asked[i].Options) {
				return nil, agentview.ErrOver
			}
			chosen = append(chosen, asked[i].Options[n-1].Label)
		}
		if text := strings.TrimSpace(p.Answers[at].Text); text != "" {
			chosen = append(chosen, text)
		}
		answers[asked[i].Question] = strings.Join(chosen, ", ")
	}
	fields["answers"], _ = json.Marshal(answers)
	return json.Marshal(fields)
}
