package claude

import (
	"bufio"
	"cmp"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// The commands of Claude Code that make sense in a message. Those that show
// something to choose from do that in the terminal.
var builtIn = []protocol.AgentCommand{
	{Name: "clear", Text: "Start a new conversation with empty context"},
	{Name: "compact", Text: "Summarize the conversation to free up context", Hint: "[instructions]"},
	{Name: "context", Text: "Show what uses the context"},
	{Name: "code-review", Text: "Review the current diff for bugs", Hint: "[level]"},
	{Name: "init", Text: "Create a CLAUDE.md for the project"},
	{Name: "security-review", Text: "Review the pending changes for security"},
	{Name: "simplify", Text: "Clean up the changed code"},
	{Name: "agents", Text: "Show how to manage subagents", Terminal: true},
	{Name: "config", Text: "Change settings", Terminal: true},
	{Name: "cost", Text: "Show what the session has used", Terminal: true},
	{Name: "effort", Text: "Set the effort level", Hint: "[level]", Terminal: true},
	{Name: "hooks", Text: "Show the hooks", Terminal: true},
	{Name: "mcp", Text: "Manage MCP servers", Terminal: true},
	{Name: "memory", Text: "Edit memory files", Terminal: true},
	{Name: "model", Text: "Switch the model", Hint: "[model]", Terminal: true},
	{Name: "permissions", Text: "Manage what is allowed without asking", Terminal: true},
	{Name: "plugin", Text: "Manage plugins", Terminal: true},
	{Name: "resume", Text: "Go on with another conversation", Terminal: true},
	{Name: "rewind", Text: "Go back to an earlier point", Terminal: true},
	{Name: "status", Text: "Show version, model and account", Terminal: true},
	{Name: "tasks", Text: "Show subagents and commands in the background", Terminal: true},
	{Name: "usage", Text: "Show the usage limits", Terminal: true},
}

// The most commands and skills that are looked at in one place.
const maxCommands = 300

// commands returns the ones of Claude, and those the user and the project have
// added. Those of plugins are not among them.
func commands(ctx context.Context, home, cwd string) []protocol.AgentCommand {
	found := make(map[string]protocol.AgentCommand)
	for _, dir := range []string{home, filepath.Join(cwd, ".claude")} {
		skills, _ := os.ReadDir(filepath.Join(dir, "skills"))
		for _, e := range skills[:min(len(skills), maxCommands)] {
			if ctx.Err() != nil {
				break
			}
			add(found, e.Name(), filepath.Join(dir, "skills", e.Name(), "SKILL.md"))
		}
		root, n := filepath.Join(dir, "commands"), 0
		_ = filepath.WalkDir(root, func(path string, e os.DirEntry, err error) error {
			if n++; err != nil || ctx.Err() != nil || n > maxCommands {
				return filepath.SkipAll
			}
			if name, ok := strings.CutSuffix(e.Name(), ".md"); ok && !e.IsDir() {
				if rel, err := filepath.Rel(root, filepath.Dir(path)); err == nil && rel != "." {
					name = strings.ReplaceAll(filepath.ToSlash(rel), "/", ":") + ":" + name
				}
				add(found, name, path)
			}
			return nil
		})
	}
	for _, c := range builtIn {
		found[c.Name] = c
	}
	out := make([]protocol.AgentCommand, 0, len(found))
	for _, c := range found {
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b protocol.AgentCommand) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

// add reads the head of a command's file.
func add(found map[string]protocol.AgentCommand, name, path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	c := protocol.AgentCommand{Name: name}
	lines := bufio.NewScanner(f)
	head := false
	for n := 0; lines.Scan() && n < 60; n++ {
		line := strings.TrimSpace(lines.Text())
		if line == "---" {
			if head {
				break
			}
			head = true
			continue
		}
		if !head {
			if line != "" && c.Text == "" {
				c.Text = agentview.Line(strings.TrimLeft(line, "# "))
				break
			}
			continue
		}
		key, value, _ := strings.Cut(line, ":")
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		switch key {
		case "name":
			if value != "" && !strings.ContainsAny(value, " /") {
				c.Name = value
			}
		case "description":
			c.Text = agentview.Line(value)
		case "argument-hint":
			c.Hint = agentview.Line(value)
		case "user-invocable":
			if value == "false" {
				return
			}
		}
	}
	found[c.Name] = c
}
