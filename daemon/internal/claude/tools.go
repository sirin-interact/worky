package claude

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// cutter returns the start of a text. part says which one it is, for a ref.
type cutter func(text string, limit int, part string) *protocol.AgentText

// toolInput is what is used of the inputs of all tools.
type toolInput struct {
	Command     string `json:"command"`
	Description string `json:"description"`
	FilePath    string `json:"file_path"`
	Notebook    string `json:"notebook_path"`
	Path        string `json:"path"`
	Pattern     string `json:"pattern"`
	Query       string `json:"query"`
	URL         string `json:"url"`
	Prompt      string `json:"prompt"`
	Kind        string `json:"subagent_type"`
	Skill       string `json:"skill"`
	Plan        string `json:"plan"`
	Old         string `json:"old_string"`
	New         string `json:"new_string"`
	Content     string `json:"content"`
	Subject     string `json:"subject"`
	TaskID      string `json:"taskId"`
	Stops       string `json:"task_id"`
	Shell       string `json:"shell_id"`
	Status      string `json:"status"`
	Background  bool   `json:"run_in_background"`
	Todos       []struct {
		Content string `json:"content"`
		Status  string `json:"status"`
		Doing   string `json:"activeForm"`
	} `json:"todos"`
	Questions []question `json:"questions"`
}

type question struct {
	Question string `json:"question"`
	Header   string `json:"header"`
	Many     bool   `json:"multiSelect"`
	Options  []struct {
		Label       string `json:"label"`
		Description string `json:"description"`
	} `json:"options"`
}

// decode reads what it can of an input. A field of another type than expected
// must not cost the others.
func decode(raw json.RawMessage) (in toolInput) {
	if json.Unmarshal(raw, &in) == nil {
		return in
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return in
	}
	for name, value := range fields {
		one, _ := json.Marshal(map[string]json.RawMessage{name: value})
		_ = json.Unmarshal(one, &in)
	}
	return in
}

func isShell(name string) bool { return name == "Bash" || name == "PowerShell" }
func isAgent(name string) bool { return name == "Agent" || name == "Task" }

// asksUser tells the tools that are a question to the user themselves.
func asksUser(name string) bool { return name == "AskUserQuestion" || name == "ExitPlanMode" }

// What the terminal calls two of the tools.
const (
	nameStop = "Stop Task"
	nameWait = "Waited for background work"
)

// describe says what a call of a tool is about.
func describe(name string, raw json.RawMessage, cwd string, cut cutter) *protocol.AgentTool {
	in := decode(raw)
	t := &protocol.AgentTool{Name: name, Type: protocol.ToolOther}
	input := func(text string) { t.Input = cut(text, agentview.MaxInOut, "in") }
	file := func(path string) {
		t.Path, t.What = path, relative(path, cwd)
	}
	switch {
	case isShell(name) || name == "Monitor":
		t.Type, t.What = protocol.ToolCommand, agentview.Line(in.Command)
		input(in.Command)
	case name == "Read":
		t.Type = protocol.ToolRead
		file(in.FilePath)
		input(plainInput(raw))
	case name == "Edit" || name == "MultiEdit":
		t.Name, t.Type = "Update", protocol.ToolEdit
		file(in.FilePath)
		setPatch(t, roughPatch(in.Old, in.New), cut)
	case name == "Write":
		t.Type = protocol.ToolEdit
		file(in.FilePath)
		setPatch(t, roughPatch("", in.Content), cut)
	case name == "NotebookEdit":
		t.Type = protocol.ToolEdit
		file(in.Notebook)
		input(plainInput(raw))
	case name == "Grep" || name == "Glob" || name == "LSP":
		t.Type, t.What = protocol.ToolSearch, agentview.Line(first(in.Pattern, in.Query, in.FilePath))
		input(plainInput(raw))
	case name == "WebSearch":
		t.Type, t.What = protocol.ToolWeb, agentview.Line(in.Query)
		input(plainInput(raw))
	case name == "WebFetch":
		t.Type, t.What = protocol.ToolWeb, agentview.Line(in.URL)
		input(plainInput(raw))
	case isAgent(name):
		t.Name, t.Type, t.What = first(in.Kind, "Agent"), protocol.ToolAgent, agentview.Line(in.Description)
		input(in.Prompt)
	case name == "TodoWrite":
		t.Name, t.Type = "Update Todos", protocol.ToolTodos
		for _, todo := range in.Todos {
			t.Todos = append(t.Todos, protocol.AgentTodo{Text: agentview.Line(todo.Content), State: todoState(todo.Status)})
		}
	case name == "TaskCreate":
		t.Name, t.Type, t.What = "Update Todos", protocol.ToolTodos, agentview.Line(in.Subject)
		t.Todos = []protocol.AgentTodo{{Text: agentview.Line(in.Subject), State: protocol.AgentTodoOpen}}
	case name == "TaskUpdate":
		t.Name, t.Type, t.What = "Update Todos", protocol.ToolTodos, agentview.Line("#"+in.TaskID+" "+first(in.Status, in.Subject))
	case name == "AskUserQuestion":
		t.Type = protocol.ToolQuestion
		var heads, texts []string
		for _, q := range in.Questions {
			heads, texts = append(heads, q.Header), append(texts, q.Question)
		}
		t.What = agentview.Line(strings.Join(heads, " · "))
		input(strings.Join(texts, "\n"))
	case name == "ExitPlanMode":
		t.Type = protocol.ToolPlan
		input(in.Plan)
	case name == "Skill":
		t.What = agentview.Line(in.Skill)
		input(plainInput(raw))
	case name == "TaskStop":
		t.Name, t.What = nameStop, agentview.Line(first(in.Stops, in.Shell))
	case name == "Yield":
		t.Name = nameWait
	case strings.HasPrefix(name, "mcp__"):
		server, tool, _ := strings.Cut(strings.TrimPrefix(name, "mcp__"), "__")
		t.Name, t.Type = server, protocol.ToolMCP
		t.What = agentview.Line(tool + "(" + strings.Join(values(raw), ", ") + ")")
		input(plainInput(raw))
	default:
		t.What = agentview.Line(first(in.Description, in.Command, in.FilePath, in.Path, in.Query, in.Pattern, in.URL, in.Prompt))
		input(plainInput(raw))
	}
	return t
}

func first(texts ...string) string {
	for _, text := range texts {
		if strings.TrimSpace(text) != "" {
			return text
		}
	}
	return ""
}

func todoState(status string) protocol.AgentTodoState {
	switch status {
	case "completed":
		return protocol.AgentTodoDone
	case "in_progress":
		return protocol.AgentTodoDoing
	}
	return protocol.AgentTodoOpen
}

// relative returns a path as it is written in the directory cwd.
func relative(path, cwd string) string {
	if path == "" {
		return ""
	}
	if rel, err := filepath.Rel(cwd, path); err == nil && filepath.IsAbs(path) && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		path = rel
	}
	return agentview.Line(filepath.ToSlash(path))
}

// plainInput writes an input as one line for every field, in its order.
func plainInput(raw json.RawMessage) string {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return string(raw)
	}
	var out []string
	for d.More() {
		name, err := d.Token()
		if err != nil {
			break
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			break
		}
		out = append(out, fmt.Sprintf("%v: %s", name, value))
	}
	return strings.Join(out, "\n")
}

// values returns the short plain values of an input, the first ones only.
func values(raw json.RawMessage) (out []string) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return nil
	}
	for d.More() && len(out) < 3 {
		if _, err := d.Token(); err != nil {
			return out
		}
		var value any
		if d.Decode(&value) != nil {
			return out
		}
		switch value := value.(type) {
		case string:
			if value != "" && len(value) <= 80 {
				out = append(out, value)
			}
		case json.Number:
			out = append(out, value.String())
		}
	}
	return out
}

// hunk is a part of a patch as Claude Code keeps it.
type hunk struct {
	OldStart int      `json:"oldStart"`
	OldLines int      `json:"oldLines"`
	NewStart int      `json:"newStart"`
	NewLines int      `json:"newLines"`
	Lines    []string `json:"lines"`
}

func writePatch(hunks []hunk) string {
	var out strings.Builder
	for _, h := range hunks {
		fmt.Fprintf(&out, "@@ -%d,%d +%d,%d @@\n", h.OldStart, h.OldLines, h.NewStart, h.NewLines)
		for _, line := range h.Lines {
			out.WriteString(line)
			out.WriteByte('\n')
		}
	}
	return out.String()
}

// roughPatch is for before a change is made. Where it is in the file is not
// known.
func roughPatch(old, now string) string {
	lines := func(text string) []string {
		if text == "" {
			return nil
		}
		return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	}
	before, after := lines(old), lines(now)
	h := hunk{OldStart: 1, OldLines: len(before), NewStart: 1, NewLines: len(after)}
	if len(before) == 0 {
		h.OldStart = 0
	}
	for _, line := range before {
		h.Lines = append(h.Lines, "-"+line)
	}
	for _, line := range after {
		h.Lines = append(h.Lines, "+"+line)
	}
	if len(h.Lines) == 0 {
		return ""
	}
	return writePatch([]hunk{h})
}

func setPatch(t *protocol.AgentTool, patch string, cut cutter) {
	t.Patch, t.Added, t.Removed = nil, 0, 0
	if patch == "" {
		return
	}
	for line := range strings.SplitSeq(patch, "\n") {
		switch {
		case strings.HasPrefix(line, "+"):
			t.Added++
		case strings.HasPrefix(line, "-"):
			t.Removed++
		}
	}
	t.Patch = cut(patch, agentview.MaxPatch, "patch")
}

// toolResult is what is used of what Claude Code keeps about a result.
type toolResult struct {
	Stdout     string            `json:"stdout"`
	Stderr     string            `json:"stderr"`
	Background string            `json:"backgroundTaskId"`
	Agent      string            `json:"agentId"`
	Status     string            `json:"status"`
	Type       string            `json:"type"`
	Content    any               `json:"content"`
	Matches    *int              `json:"numMatches"`
	Files      *int              `json:"numFiles"`
	Lines      *int              `json:"numLines"`
	Mode       string            `json:"mode"`
	Patch      []hunk            `json:"structuredPatch"`
	Answers    map[string]string `json:"answers"`
	Command    string            `json:"command"` // or the title of a subagent
}

var exitCode = regexp.MustCompile(`(?i)\bexit(?:ed with)? code:? (-?\d+)`)

func codeIn(text string) *int {
	m := exitCode.FindStringSubmatch(text)
	if m == nil {
		return nil
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return nil
	}
	return &n
}

// finish puts the result of a call into its step. text is what the agent was
// told, and raw what Claude Code keeps beside it.
func finish(t *protocol.AgentTool, tool, text string, raw json.RawMessage, failed bool, cut cutter) {
	var r toolResult
	if json.Unmarshal(raw, &r) != nil {
		var loose map[string]json.RawMessage
		if json.Unmarshal(raw, &loose) == nil {
			for name, value := range loose {
				one, _ := json.Marshal(map[string]json.RawMessage{name: value})
				_ = json.Unmarshal(one, &r)
			}
		}
	}
	output := func(text string) {
		if strings.TrimSpace(text) != "" {
			t.Output = cut(text, agentview.MaxInOut, "out:"+tool)
		}
	}
	switch {
	case isShell(tool):
		out := strings.TrimRight(r.Stdout, "\n")
		if r.Stderr != "" {
			out = strings.TrimLeft(out+"\n"+r.Stderr, "\n")
		}
		if t.TaskID = r.Background; t.TaskID != "" {
			return // the output goes on in the task
		}
		if failed {
			t.ExitCode = codeIn(firstLine(text))
			if t.ExitCode != nil {
				_, text, _ = strings.Cut(text, "\n")
			}
			output(first(out, text))
			return
		}
		zero := 0
		t.ExitCode = &zero
		output(first(out, r.Stderr))
	case tool == "Edit" || tool == "MultiEdit" || tool == "Write":
		if failed {
			setPatch(t, "", cut)
			output(text)
		} else if len(r.Patch) > 0 {
			setPatch(t, writePatch(r.Patch), cut)
		}
	case isAgent(tool):
		t.TaskID = r.Agent
		if r.Status != "async_launched" {
			output(text)
		}
	case tool == "AskUserQuestion" && !failed:
		var asked string
		if t.Input != nil {
			asked = t.Input.Text
		}
		questions := slices.SortedFunc(maps.Keys(r.Answers), func(a, b string) int {
			return cmp.Or(cmp.Compare(strings.Index(asked, a), strings.Index(asked, b)), cmp.Compare(a, b))
		})
		var lines []string
		for _, q := range questions {
			lines = append(lines, q+" → "+r.Answers[q])
		}
		if len(lines) == 0 {
			lines = []string{text}
		}
		output(strings.Join(lines, "\n"))
	case tool == "TaskStop" && !failed:
		t.What = agentview.Line(first(r.Command, t.What))
	case tool == "Yield": // what it says is for the agent
	case tool == "TodoWrite" || tool == "TaskCreate" || tool == "TaskUpdate" || tool == "ExitPlanMode":
		if failed {
			output(text)
		}
	default:
		switch tool {
		case "Grep":
			t.Count = r.Files
			if r.Mode == "content" && r.Lines != nil {
				t.Count = r.Lines
			} else if r.Matches != nil {
				t.Count = r.Matches
			}
		case "Glob":
			t.Count = r.Files
		case "WebSearch":
			if n := strings.Count(string(raw), `"url":`); n > 0 {
				t.Count = &n
			}
		}
		output(text)
	}
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(text, "\n")
	return line
}
