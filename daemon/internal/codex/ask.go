package codex

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// When Codex needs its user, the server sends a request to every client, the
// terminal included. The first answer counts, and the others are told that the
// request is resolved. Requests that wait are sent again to a client that
// connects anew.

// asked is an ask that is open.
type asked struct {
	ask     protocol.AgentAsk
	request json.RawMessage // its ID, or nil when no request is behind it
	thread  *thread
	item    string
	answers map[string]any // what to answer, by the choice
	plan    bool
	async   bool
	trust   bool
	labels  map[string][]string // of the options, by the question
}

// openAsk notes an ask and tells of it.
func (c *Source) openAsk(a *asked) {
	a.ask.ID = agentview.NewID("q_")
	if a.thread != nil {
		a.ask.TaskID = a.thread.agent
	}
	c.asks[a.ask.ID] = a
	if a.thread != nil {
		if w := a.thread.works[a.item]; w != nil && !a.ask.Optional {
			a.ask.StepID = a.item
			w.step.State = protocol.AgentWaiting
			c.a.Live(a.thread.agent, w.step)
		}
	}
	c.a.Ask(a.ask)
}

// settle takes an ask away, whoever answered it.
func (c *Source) settle(id string) {
	a := c.asks[id]
	if a == nil {
		return
	}
	delete(c.asks, id)
	if a.thread != nil {
		if w := a.thread.works[a.item]; w != nil && w.step.State == protocol.AgentWaiting {
			w.step.State = protocol.AgentRunning
			c.a.Live(a.thread.agent, w.step)
		}
	}
	c.a.Settled(id)
}

func (c *Source) resolved(request string) {
	for id, a := range c.asks {
		if a.request != nil && string(a.request) == request {
			c.settle(id)
		}
	}
}

// answered takes the asks away that a message of the user's is an answer to.
func (c *Source) answered() {
	for id, a := range c.asks {
		if a.async {
			c.settle(id)
		}
	}
}

// amendment is a rule that Codex offers to keep.
type amendment struct {
	Command *struct {
		Rule []string `json:"execpolicy_amendment"`
	} `json:"acceptWithExecpolicyAmendment"`
	Network *struct {
		Rule struct {
			Action string `json:"action"`
			Host   string `json:"host"`
		} `json:"network_policy_amendment"`
	} `json:"applyNetworkPolicyAmendment"`
}

// request takes a request of the server's. What is not for a user is left to
// the terminal, which has to answer it as well.
func (c *Source) request(m message, p told) {
	t := c.known(p.Thread)
	if t == nil {
		return
	}
	a := &asked{request: m.ID, thread: t, item: p.ID, answers: make(map[string]any)}
	a.ask = protocol.AgentAsk{Kind: protocol.AskPermission, At: agentview.Now(), Here: true}
	if w := t.works[p.ID]; w != nil {
		a.ask.Tool = w.step.Tool
	}
	switch m.Method {
	case "item/commandExecution/requestApproval":
		c.askCommand(a, m.Params)
	case "item/fileChange/requestApproval":
		var is struct{ Reason string }
		_ = json.Unmarshal(m.Params, &is)
		a.say(is.Reason)
		a.choice(protocol.AgentChoice{ID: "allow", Decision: protocol.Allow}, "accept")
		files := ""
		if a.ask.Tool != nil {
			files = a.ask.Tool.What
		}
		a.choice(protocol.AgentChoice{ID: "session", Decision: protocol.Allow, Rule: files, Scope: protocol.ScopeSession}, "acceptForSession")
		a.deny("cancel")
	case "item/permissions/requestApproval":
		c.askMore(a, m.Params)
	case "item/tool/requestUserInput":
		c.askQuestions(a, m.Params)
	case "mcpServer/elicitation/request":
		var is struct{ Message string }
		_ = json.Unmarshal(m.Params, &is)
		a.ask.Kind, a.ask.Here, a.ask.Tool = protocol.AskOther, false, nil
		a.say(is.Message)
	default:
		return
	}
	c.openAsk(a)
}

func (a *asked) say(text string) {
	if strings.TrimSpace(text) != "" {
		a.ask.Text = agentview.Cut(text, agentview.MaxPatch, "")
	}
}

func (a *asked) choice(choice protocol.AgentChoice, decision any) {
	a.ask.Choices = append(a.ask.Choices, choice)
	a.answers[choice.ID] = object{"decision": decision}
}

// deny adds the choice that says no. Without a word it does what it does in
// the terminal, and ends the turn. A subagent cannot be told anything.
func (a *asked) deny(decision any) {
	a.choice(protocol.AgentChoice{ID: "deny", Decision: protocol.Deny, Reply: a.thread.agent == ""}, decision)
}

func (c *Source) askCommand(a *asked, params json.RawMessage) {
	var is struct {
		Reason    string            `json:"reason"`
		Command   string            `json:"command"`
		Actions   []action          `json:"commandActions"`
		Decisions []json.RawMessage `json:"availableDecisions"`
		Network   *struct {
			Host     string `json:"host"`
			Protocol string `json:"protocol"`
		} `json:"networkApprovalContext"`
	}
	_ = json.Unmarshal(params, &is)
	a.say(is.Reason)
	switch {
	case is.Network != nil:
		// This is about where the command connects to.
		a.ask.Tool = &protocol.AgentTool{Name: "Network", Type: protocol.ToolOther, What: agentview.Line(is.Network.Protocol + "://" + is.Network.Host)}
	case a.ask.Tool == nil:
		it := item{ID: a.item, Type: "commandExecution", Command: is.Command, Actions: is.Actions}
		if step, ok := it.step(c.cwd, func(_, text string, limit int) *protocol.AgentText { return agentview.Cut(text, limit, "") }); ok {
			a.ask.Tool = step.Tool
		}
	}
	if is.Decisions == nil {
		is.Decisions = []json.RawMessage{json.RawMessage(`"accept"`), json.RawMessage(`"acceptForSession"`), json.RawMessage(`"cancel"`)}
	}
	var no any
	for i, raw := range is.Decisions {
		var word string
		if json.Unmarshal(raw, &word) == nil {
			switch word {
			case "accept":
				a.choice(protocol.AgentChoice{ID: "allow", Decision: protocol.Allow}, word)
			case "acceptForSession":
				what := ""
				if a.ask.Tool != nil {
					what = a.ask.Tool.What
				}
				a.choice(protocol.AgentChoice{ID: "session", Decision: protocol.Allow, Rule: what, Scope: protocol.ScopeSession}, word)
			case "cancel":
				no = word
			case "decline":
				no = cmp.Or(no, any(word))
			}
			continue
		}
		var rule amendment
		if json.Unmarshal(raw, &rule) != nil {
			continue
		}
		id := "rule-" + strconv.Itoa(i)
		switch {
		case rule.Command != nil && len(rule.Command.Rule) > 0:
			a.choice(protocol.AgentChoice{ID: id, Decision: protocol.Allow, Rule: agentview.Line(ruleText(rule.Command.Rule)), Scope: protocol.ScopeUser}, raw)
		case rule.Network != nil:
			decision := protocol.Allow
			if rule.Network.Rule.Action == "deny" {
				decision = protocol.Deny
			}
			a.choice(protocol.AgentChoice{ID: id, Decision: decision, Rule: agentview.Line(rule.Network.Rule.Host), Scope: protocol.ScopeUser}, raw)
		}
	}
	a.deny(cmp.Or(no, any("cancel")))
}

// ruleText shows the beginning of a command, without the shell that runs it.
func ruleText(words []string) string {
	if n := len(words); n == 3 && slices.Contains([]string{"-Command", "-lc", "-c"}, words[1]) {
		return words[2]
	}
	return strings.Join(words, " ")
}

// askMore asks whether Codex gets more than its sandbox gives, for a while.
func (c *Source) askMore(a *asked, params json.RawMessage) {
	var is struct {
		Reason      string `json:"reason"`
		Permissions json.RawMessage
	}
	_ = json.Unmarshal(params, &is)
	a.say(is.Reason)
	a.ask.Tool = &protocol.AgentTool{Name: "More permissions", Type: protocol.ToolOther}
	if text := fields(is.Permissions); text != "" {
		a.ask.Tool.Input = agentview.Cut(text, agentview.MaxInOut, "")
		a.ask.Tool.What = agentview.Line(text)
	}
	give := func(id string, choice protocol.AgentChoice, permissions any, scope string) {
		choice.ID = id
		a.ask.Choices = append(a.ask.Choices, choice)
		a.answers[id] = object{"permissions": permissions, "scope": scope}
	}
	give("allow", protocol.AgentChoice{Decision: protocol.Allow}, is.Permissions, "turn")
	give("session", protocol.AgentChoice{Decision: protocol.Allow, Rule: a.ask.Tool.What, Scope: protocol.ScopeSession}, is.Permissions, "session")
	give("deny", protocol.AgentChoice{Decision: protocol.Deny}, object{}, "turn")
}

func (c *Source) askQuestions(a *asked, params json.RawMessage) {
	var is struct {
		Questions []struct {
			ID       string `json:"id"`
			Header   string `json:"header"`
			Question string `json:"question"`
			Other    bool   `json:"isOther"`
			Secret   bool   `json:"isSecret"`
			Options  []struct {
				Label string `json:"label"`
				Text  string `json:"description"`
			} `json:"options"`
		} `json:"questions"`
	}
	_ = json.Unmarshal(params, &is)
	a.ask.Kind, a.ask.Tool, a.labels = protocol.AskQuestion, nil, make(map[string][]string)
	for _, q := range is.Questions {
		next := protocol.AgentQuestion{
			ID: q.ID, Title: agentview.Line(q.Header), Text: agentview.Clean(q.Question), Other: q.Other || len(q.Options) == 0, Options: []protocol.AgentOption{},
		}
		for i, o := range q.Options {
			next.Options = append(next.Options, protocol.AgentOption{ID: strconv.Itoa(i + 1), Label: agentview.Line(o.Label), Text: agentview.Clean(o.Text)})
			a.labels[q.ID] = append(a.labels[q.ID], o.Label)
		}
		a.ask.Questions = append(a.ask.Questions, next)
		// What is typed for a secret is hidden in the terminal, and not here.
		a.ask.Here = a.ask.Here && !q.Secret
	}
	if len(a.ask.Questions) == 0 || !a.ask.Here {
		a.ask.Kind, a.ask.Here, a.ask.Questions = protocol.AskOther, false, nil
	}
}

// asks reports whether an item has questions that Codex does not wait for.
func (it item) asks() bool {
	return it.Type == "agentMessage" && it.Delivery == "async" && len(it.Questions) > 0
}

// askAsync tells of questions that Codex does not wait for. The answer is a
// message, and so is anything else that is said.
func (c *Source) askAsync(t *thread, it item) {
	for _, a := range c.asks {
		if a.async && a.thread == t && a.item == it.ID {
			return // it was heard as it was said, and is in the record too
		}
	}
	a := &asked{thread: t, item: it.ID, async: true, labels: make(map[string][]string)}
	a.ask = protocol.AgentAsk{Kind: protocol.AskQuestion, At: agentview.Now(), Here: t.agent == "", Optional: true}
	for i, q := range it.Questions {
		id := strconv.Itoa(i + 1)
		next := protocol.AgentQuestion{ID: id, Text: agentview.Clean(q.Title), Other: true, Options: []protocol.AgentOption{}}
		for j, o := range q.Options {
			next.Options = append(next.Options, protocol.AgentOption{ID: strconv.Itoa(j + 1), Label: agentview.Line(o)})
		}
		a.labels[id] = q.Options
		a.ask.Questions = append(a.ask.Questions, next)
	}
	c.openAsk(a)
}

// planSays is what the terminal has Codex do when its user agrees to a plan.
const planSays = "Implement the plan."

// askPlan asks whether to carry out a plan. The terminal does the same by
// itself, and does not hear when it is answered here.
func (c *Source) askPlan(t *thread) {
	a := &asked{thread: t, plan: true}
	a.ask = protocol.AgentAsk{Kind: protocol.AskPlan, At: agentview.Now(), Here: true, Optional: true, Text: agentview.Cut(t.plan, agentview.MaxPatch, "")}
	is := c.is
	is.Way = nil
	a.ask.Choices = []protocol.AgentChoice{{ID: "allow", Decision: protocol.Allow}, {ID: "deny", Decision: protocol.Deny, Reply: true}}
	if mode := is.mode(); mode != nil {
		a.ask.Choices[0].Mode = *mode
	}
	c.openAsk(a)
}

// askTrust asks what the terminal waits for before Codex starts.
func (c *Source) askTrust() {
	gate := c.srv.gate
	select {
	case <-gate.Done():
		return
	default:
	}
	a := &asked{trust: true}
	a.ask = protocol.AgentAsk{Kind: protocol.AskTrust, At: agentview.Now(), Here: true, Text: agentview.Cut(c.srv.folder, agentview.MaxInOut, ""), Choices: slices.Clone(trustChoices)}
	a.ask.Choices[trustIt].Rule = c.srv.folder
	c.a.Set(func(s *agentview.State) { s.Shown = true })
	c.a.Converse("new")
	c.mu.Lock()
	c.openAsk(a)
	c.mu.Unlock()
	c.wg.Go(func() {
		select {
		case <-gate.Done():
			c.mu.Lock()
			c.settle(a.ask.ID)
			c.mu.Unlock()
		case <-c.ctx.Done():
		}
	})
}

// HandBack has nothing to do: the terminal shows every ask.
func (c *Source) HandBack(string) {}

// Answer passes an answer on.
func (c *Source) Answer(ctx context.Context, ask protocol.AgentAsk, p protocol.AgentAnswerParams) error {
	c.mu.Lock()
	a := c.asks[ask.ID]
	s, err := c.connected()
	turn := ""
	if a != nil && a.thread != nil {
		turn = a.thread.turn
	}
	c.mu.Unlock()
	switch {
	case a == nil:
		return agentview.ErrOver
	case err != nil:
		return err
	case a.trust:
		i := slices.IndexFunc(trustChoices, func(o protocol.AgentChoice) bool { return o.ID == p.Choice })
		if i < 0 || !c.srv.gate.Answer(i) {
			return agentview.ErrOver
		}
		return nil
	case a.async:
		return c.Send(ctx, agentview.Message{ID: agentview.NewID("a_"), Text: a.words(p), Now: turn != ""})
	case a.plan:
		if p.Choice == "deny" {
			if text := strings.TrimSpace(p.Text); text != "" {
				return c.Send(ctx, agentview.Message{ID: agentview.NewID("a_"), Text: text})
			}
			c.mu.Lock()
			delete(c.asks, ask.ID)
			c.mu.Unlock()
			return nil // the next message goes on with the plan
		}
		if err := c.carryOut(ctx); err != nil {
			return err
		}
		return c.Send(ctx, agentview.Message{ID: agentview.NewID("a_"), Text: planSays})
	case ask.Kind == protocol.AskQuestion:
		answers := object{}
		for _, one := range p.Answers {
			answers[one.QuestionID] = object{"answers": a.chosen(one)}
		}
		return s.answer(a.request, object{"answers": answers})
	}
	answer, ok := a.answers[p.Choice]
	if !ok {
		return agentview.ErrOver
	}
	text := strings.TrimSpace(p.Text)
	if p.Choice != "deny" || text == "" {
		return s.answer(a.request, answer)
	}
	// Codex goes on with the turn, and reads why.
	if err := s.answer(a.request, object{"decision": "decline"}); err != nil {
		return err
	}
	return s.call(ctx, "turn/steer", object{
		"threadId": a.thread.id, "expectedTurnId": turn, "clientUserMessageId": agentview.NewID("a_"), "input": []any{textInput(text)},
	}, nil)
}

// chosen returns the words of an answer to one question.
func (a *asked) chosen(one protocol.AgentAnswer) []string {
	out := []string{}
	labels := a.labels[one.QuestionID]
	for _, id := range one.Options {
		if n, err := strconv.Atoi(id); err == nil && n >= 1 && n <= len(labels) {
			out = append(out, labels[n-1])
		}
	}
	if text := strings.TrimSpace(one.Text); text != "" {
		out = append(out, text)
	}
	return out
}

// words makes a message of the answers.
func (a *asked) words(p protocol.AgentAnswerParams) string {
	var out []string
	for _, q := range a.ask.Questions {
		i := slices.IndexFunc(p.Answers, func(o protocol.AgentAnswer) bool { return o.QuestionID == q.ID })
		if i < 0 {
			continue
		}
		says := strings.Join(a.chosen(p.Answers[i]), ", ")
		if len(a.ask.Questions) > 1 {
			says = q.Text + "\n" + says
		}
		out = append(out, says)
	}
	return strings.Join(out, "\n\n")
}
