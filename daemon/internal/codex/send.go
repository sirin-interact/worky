package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

func textInput(text string) object {
	return object{"type": "text", "text": text, "text_elements": []any{}}
}

// commands are those of Codex's terminal that the server can carry out.
var commands = []protocol.AgentCommand{
	{Name: "compact", Text: "Summarize the conversation to prevent hitting the context limit"},
	{Name: "review", Text: "Review the current changes and find issues", Hint: "[what to look at]"},
}

// inTerminal are some that only the terminal has. As a message they would be
// read by the model.
var inTerminal = []string{
	"agent", "agents", "apps", "approvals", "archive", "clear", "clean", "config", "copy", "diff", "exit", "experimental", "feedback", "fork", "goal", "hooks",
	"init", "keymap", "logout", "mcp", "memories", "mention", "model", "new", "permissions", "personality", "plan", "plugins", "ps", "quit", "rename",
	"resume", "rewind", "sandbox", "skills", "status", "statusline", "theme", "title", "undo", "usage",
}

var errTerminal = errors.New("this command works in the terminal only")

// skill is one that the user or the project has given Codex.
type skill struct {
	Name    string `json:"name"`
	Text    string `json:"description"`
	Path    string `json:"path"`
	Enabled bool   `json:"enabled"`
}

func (c *Source) skills(ctx context.Context, s *conn) ([]skill, error) {
	var is struct {
		Data []struct {
			Skills []skill `json:"skills"`
		} `json:"data"`
	}
	err := s.ask(ctx, "skills/list", object{"cwds": []string{c.cwd}}, &is)
	var out []skill
	for _, d := range is.Data {
		for _, k := range d.Skills {
			if k.Enabled && k.Name != "" && !strings.ContainsAny(k.Name, " /") {
				out = append(out, k)
			}
		}
	}
	return out, err
}

// Commands returns what a message can begin with.
func (c *Source) Commands(ctx context.Context) ([]protocol.AgentCommand, error) {
	s, err := c.connected()
	if err != nil {
		return nil, err
	}
	out := slices.Clone(commands)
	skills, _ := c.skills(ctx, s) // the others work without them
	for _, k := range skills {
		if !slices.ContainsFunc(out, func(o protocol.AgentCommand) bool { return o.Name == k.Name }) {
			out = append(out, protocol.AgentCommand{Name: k.Name, Text: agentview.Line(k.Text)})
		}
	}
	return out, nil
}

// Refuses returns why Codex never takes a message: it is a command that only its
// terminal has.
func (c *Source) Refuses(m agentview.Message) error {
	if name, _, ok := command(m.Text); ok && slices.Contains(inTerminal, name) {
		return errTerminal
	}
	return nil
}

// Unsent keeps the words of a message that has left the queue without being
// sent.
func (c *Source) Unsent(m agentview.Message, why error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var said *rpcError
	if errors.As(why, &said) {
		why = said // in Codex's own words
	}
	if c.main != nil && !c.over {
		c.unread(c.main, m, why)
	}
}

var errStopped = errors.New("the turn was stopped before that")

// unread says in the conversation that Codex has not had a message, with its
// words. They are nowhere else any more.
func (c *Source) unread(t *thread, m agentview.Message, why error) {
	c.failed(t, turnError{
		Message: "Codex did not get this message: " + why.Error(), More: strings.TrimSpace(m.Text + "\n" + strings.Join(m.Files, "\n")),
	})
}

// sendOn has the messages read that were said into a turn which was interrupted.
// Until then the agent still works, so that what is in the queue comes later.
func (c *Source) sendOn(t *thread, list []agentview.Message) {
	was, _ := c.a.Working()
	c.run(func(ctx context.Context, _ *conn) {
		for i, m := range list {
			m.Now = i > 0 // the first one begins the turn
			ctx, cancel := context.WithTimeout(ctx, answerLimit)
			err := c.sendTo(ctx, t, m)
			cancel()
			if err != nil {
				c.mu.Lock()
				c.unread(t, m, err)
				c.mu.Unlock()
			}
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if now, _ := c.a.Working(); now == was && c.main == t && t.turn == "" && !c.closed {
			c.a.End(false)
		}
	})
}

// Send has Codex begin a turn with a message, or read it at its next step.
func (c *Source) Send(ctx context.Context, m agentview.Message) error {
	c.mu.Lock()
	t := c.main
	c.mu.Unlock()
	if t == nil {
		return agentview.ErrDialog // there is no conversation yet
	}
	err := c.sendTo(ctx, t, m)
	if refused(err) {
		err = fmt.Errorf("%w: %w", agentview.ErrRefused, err)
	}
	return err
}

// sendTo sends a message to a conversation.
func (c *Source) sendTo(ctx context.Context, t *thread, m agentview.Message) error {
	c.mu.Lock()
	s, err := c.connected()
	turn := t.turn
	c.mu.Unlock()
	if err != nil {
		return err
	}
	text := m.Text
	var input []any
	if name, rest, ok := command(text); ok {
		switch {
		case name == "compact":
			return s.call(ctx, "thread/compact/start", object{"threadId": t.id}, nil)
		case name == "review":
			target := object{"type": "uncommittedChanges"}
			if rest != "" {
				target = object{"type": "custom", "instructions": rest}
			}
			return s.call(ctx, "review/start", object{"threadId": t.id, "target": target}, c.begins(t))
		case slices.Contains(inTerminal, name):
			return errTerminal
		}
		skills, _ := c.skills(ctx, s)
		if i := slices.IndexFunc(skills, func(k skill) bool { return k.Name == name }); i >= 0 {
			text = strings.TrimSpace("$" + name + " " + rest)
			input = append(input, object{"type": "skill", "name": name, "path": skills[i].Path})
		}
	}
	for _, path := range m.Files {
		if agentview.PictureType(path) != "" { // which Codex shows to the model
			input = append(input, object{"type": "localImage", "path": path})
		} else {
			text = strings.TrimSpace(text + "\n" + path)
		}
	}
	if strings.TrimSpace(text) != "" {
		input = append([]any{textInput(text)}, input...)
	}
	params := object{"threadId": t.id, "clientUserMessageId": m.ID, "input": input}
	note := func(now bool) {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.main == t {
			c.sent = append(slices.Clone(c.sent), agentview.Message{ID: m.ID, Text: m.Text, Files: m.Files, Now: now})
			c.tellSent()
		}
	}
	if m.Now && turn != "" {
		params["expectedTurnId"] = turn
		err := s.call(ctx, "turn/steer", params, func(json.RawMessage) { note(true) })
		if err == nil || !refused(err) {
			return err
		}
		delete(params, "expectedTurnId") // that turn is over
	}
	begins := c.begins(t)
	return s.call(ctx, "turn/start", params, func(result json.RawMessage) {
		begins(result)
		note(false)
	})
}

// begins notes the turn that an answer names, before anything else is heard.
func (c *Source) begins(t *thread) func(json.RawMessage) {
	return func(result json.RawMessage) {
		var is struct {
			Turn turnInfo `json:"turn"`
		}
		_ = json.Unmarshal(result, &is)
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.main == t {
			c.begin(t, is.Turn.ID)
		}
	}
}

// command takes a message apart that begins with a command.
func command(text string) (name, rest string, ok bool) {
	text, ok = strings.CutPrefix(text, "/")
	if !ok {
		return "", "", false
	}
	name, rest, _ = strings.Cut(text, " ")
	name = strings.TrimSpace(name)
	return name, strings.TrimSpace(rest), name != "" && !strings.ContainsAny(name, "/\n")
}

// Interrupt ends the turn.
func (c *Source) Interrupt(ctx context.Context, turn string) error {
	c.mu.Lock()
	t := c.main
	s, err := c.connected()
	c.mu.Unlock()
	if err != nil {
		return err
	}
	if t == nil {
		return agentview.ErrOver
	}
	err = s.call(ctx, "turn/interrupt", object{"threadId": t.id, "turnId": turn}, nil)
	if refused(err) {
		return agentview.ErrOver
	}
	return err
}
