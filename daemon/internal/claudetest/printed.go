package claudetest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// printed does what claude -p /context does with a conversation, and nothing
// else, since what else is asked that way would cost its user something. It
// fails where the real one would leave traces.
func printed(args []string) int {
	fail := func(why string) int {
		fmt.Fprintln(os.Stderr, "claude -p:", why)
		return 1
	}
	value := func(option string) string {
		for i := len(args) - 2; i >= 0; i-- {
			if args[i] == option {
				return args[i+1]
			}
		}
		return ""
	}
	if len(args) < 2 || args[1] != "/context" || value("--output-format") != "stream-json" || !slices.Contains(args, "--verbose") {
		return fail("only /context as stream-json")
	}
	if !slices.Contains(args, "--fork-session") || !slices.Contains(args, "--no-session-persistence") {
		return fail("it would write into the conversation")
	}
	var settings struct {
		Off bool `json:"disableAllHooks"`
	}
	if data, err := os.ReadFile(value("--settings")); err != nil || json.Unmarshal(data, &settings) != nil || !settings.Off {
		return fail("hooks would run")
	}
	for _, name := range []string{"WORKY_REPORT", "WORKYD", "WORKY_WORKER_TOKEN"} {
		if os.Getenv(name) != "" {
			return fail(name + " is set")
		}
	}
	files, _ := filepath.Glob(filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "projects", "*", value("--resume")+".jsonl"))
	if len(files) != 1 {
		return fail("No conversation found with session ID: " + value("--resume"))
	}
	if f, err := os.OpenFile(filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), AskedFile), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		fmt.Fprintln(f, value("--model"))
		_ = f.Close()
	}
	if d, err := time.ParseDuration(os.Getenv(EnvContext)); err == nil {
		time.Sleep(d)
	}
	data, _ := os.ReadFile(files[0])
	total := 0
	for line := range bytes.Lines(data) {
		var r struct {
			Side    bool `json:"isSidechain"`
			Message struct {
				Usage map[string]any `json:"usage"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &r) != nil || r.Side || r.Message.Usage == nil {
			continue
		}
		total = 0
		for name, n := range r.Message.Usage {
			if n, ok := n.(float64); ok && strings.HasSuffix(name, "_tokens") {
				total += int(n)
			}
		}
	}
	const window, kept = 1_000_000, 33_000
	part := func(id, name, kind string, tokens int) object {
		return object{"id": id, "name": name, "kind": kind, "tokens": tokens}
	}
	parts, rest := []object{}, total
	for _, p := range []object{
		part("system_prompt", "System prompt", "used", 2400), part("system_tools", "System tools", "used", 13100),
		part("mcp_tools", "MCP tools", "used", 5200), part("system_tools_deferred", "System tools (deferred)", "deferred", 11100),
		part("custom_agents", "Custom agents", "used", 300), part("memory_files", "Memory files", "used", 1800),
		part("skills", "Skills", "used", 2100),
	} {
		if p["kind"] == "used" {
			rest -= p["tokens"].(int)
		}
		parts = append(parts, p)
	}
	total += max(0, 1000-rest) // there is always a message
	parts = append(parts, part("messages", "Messages", "used", max(1000, rest)),
		part("autocompact_buffer", "Autocompact buffer", "buffer", kept), part("free_space", "Free space", "free", window-kept-total))
	model := value("--model")
	out := json.NewEncoder(os.Stdout)
	_ = out.Encode(object{"type": "system", "subtype": "init", "model": model})
	_ = out.Encode(object{
		"type": "assistant", "message": object{"role": "assistant", "content": []object{{"type": "text", "text": "## Context Usage"}}},
		"context_usage": object{
			"model": model, "total_tokens": total, "raw_max_tokens": window, "percentage": total * 100 / window, "categories": parts,
			"mcp_tools": []object{
				{"name": "mcp__docs__search", "server_name": "docs", "tokens": 900}, {"name": "mcp__browser__click", "server_name": "browser", "tokens": 2300},
				{"name": "mcp__browser__read", "server_name": "browser", "tokens": 2000},
			},
			"memory_files": []object{{"path": "CLAUDE.md", "type": "Project", "tokens": 1800}},
			"agents":       []object{{"agent_type": "reviewer", "source": "projectSettings", "tokens": 300}},
			"skills":       []object{{"name": "dataviz", "source": "built-in", "tokens": 1200}, {"name": "code-review", "source": "built-in", "tokens": 900}},
		},
	})
	_ = out.Encode(object{"type": "result", "subtype": "success", "is_error": false, "total_cost_usd": 0})
	return 0
}
