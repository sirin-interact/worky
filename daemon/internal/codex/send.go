package codex

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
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

// pictures are the files that Codex shows to the model.
var pictures = []string{".gif", ".jpeg", ".jpg", ".png", ".webp"}

// Send has Codex begin a turn with a message, or read it at its next step.
func (c *Source) Send(ctx context.Context, m agentview.Message) error {
	c.mu.Lock()
	t := c.main
	s, err := c.connected()
	var turn string
	if t != nil {
		turn = t.turn
	}
	c.mu.Unlock()
	if err != nil {
		return err
	}
	if t == nil {
		return agentview.ErrDialog // there is no conversation yet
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
		if slices.Contains(pictures, strings.ToLower(filepath.Ext(path))) {
			input = append(input, object{"type": "localImage", "path": path})
		} else {
			text = strings.TrimSpace(text + "\n" + path)
		}
	}
	if strings.TrimSpace(text) != "" {
		input = append([]any{textInput(text)}, input...)
	}
	params := object{"threadId": t.id, "clientUserMessageId": m.ID, "input": input}
	note := func() {
		c.mu.Lock()
		c.sent = append(slices.Clone(c.sent), protocol.AgentMessage{ID: m.ID, Text: m.Text, Files: len(m.Files), Fixed: true})
		c.a.Fixed(c.sent)
		c.mu.Unlock()
	}
	if m.Now && turn != "" {
		params["expectedTurnId"] = turn
		err := s.call(ctx, "turn/steer", params, func(json.RawMessage) { note() })
		if err == nil || !refused(err) {
			return err
		}
		delete(params, "expectedTurnId") // that turn is over
	}
	begins := c.begins(t)
	return s.call(ctx, "turn/start", params, func(result json.RawMessage) {
		begins(result)
		note()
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
