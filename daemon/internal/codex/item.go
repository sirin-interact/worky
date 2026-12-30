package codex

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// item is what is used of the parts that a conversation of Codex has. Which
// fields there are depends on Type.
type item struct {
	ID          string          `json:"id"`
	Type        string          `json:"type"`
	Status      string          `json:"status"`
	Started     int64           `json:"startedAtMs"`
	Completed   int64           `json:"completedAtMs"`
	Client      string          `json:"clientId"`
	Content     json.RawMessage `json:"content"`
	Text        string          `json:"text"`
	Delivery    string          `json:"delivery"`
	Questions   []asyncQuestion `json:"questions"`
	Summary     []string        `json:"summary"`
	Fragments   []fragment      `json:"fragments"`
	Command     string          `json:"command"`
	Actions     []action        `json:"commandActions"`
	Output      json.RawMessage `json:"aggregatedOutput"`
	ExitCode    *int            `json:"exitCode"`
	Took        *int64          `json:"durationMs"`
	Changes     []change        `json:"changes"`
	Server      string          `json:"server"`
	Tool        string          `json:"tool"`
	Arguments   json.RawMessage `json:"arguments"`
	Result      json.RawMessage `json:"result"`
	Failure     json.RawMessage `json:"error"`
	Items       []content       `json:"contentItems"`
	Prompt      string          `json:"prompt"`
	Receivers   []string        `json:"receiverThreadIds"`
	Kind        string          `json:"kind"`
	AgentThread string          `json:"agentThreadId"`
	AgentPath   string          `json:"agentPath"`
	Query       string          `json:"query"`
	Action      webAction       `json:"action"`
	Path        string          `json:"path"`
	Saved       string          `json:"savedPath"`
	Revised     string          `json:"revisedPrompt"`
	Review      string          `json:"review"`
}

type asyncQuestion struct {
	Title   string   `json:"title"`
	Options []string `json:"options"`
}

type fragment struct {
	Text string `json:"text"`
}

type content struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// action is what Codex makes of a part of a command.
type action struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Name    string `json:"name"`
	Path    string `json:"path"`
	Query   string `json:"query"`
}

type change struct {
	Path string `json:"path"`
	Diff string `json:"diff"`
	Kind struct {
		Type string `json:"type"`
		Move string `json:"move_path"`
	} `json:"kind"`
}

type webAction struct {
	Type    string   `json:"type"`
	Query   string   `json:"query"`
	Queries []string `json:"queries"`
	URL     string   `json:"url"`
	Pattern string   `json:"pattern"`
}

// readItem takes an item apart. A field that has become something else than it
// was is left out, and the rest stands.
func readItem(raw json.RawMessage) (it item, ok bool) {
	if err := json.Unmarshal(raw, &it); err != nil {
		if _, wrong := err.(*json.UnmarshalTypeError); !wrong {
			return it, false
		}
	}
	return it, it.ID != "" && it.Type != ""
}

// The parts of an item that have a text which can be cut.
const (
	partText   = "t"
	partInput  = "i"
	partOutput = "o"
	partPatch  = "p"
)

// text returns all of a part.
func (it *item) text(part, cwd string) string {
	switch it.Type + " " + part {
	case "userMessage " + partText:
		texts, _ := it.said()
		return texts
	case "agentMessage " + partText, "plan " + partInput:
		return it.Text
	case "agentMessage " + partInput:
		var out []string
		for _, q := range it.Questions {
			out = append(out, q.Title)
			for _, o := range q.Options {
				out = append(out, "- "+o)
			}
		}
		return strings.Join(out, "\n")
	case "hookPrompt " + partText:
		var out []string
		for _, f := range it.Fragments {
			out = append(out, f.Text)
		}
		return strings.Join(out, "\n")
	case "reasoning " + partText:
		if thoughts := strings.Join(it.Summary, "\n\n"); strings.TrimSpace(thoughts) != "" {
			return thoughts
		}
		var raw []string
		_ = json.Unmarshal(it.Content, &raw)
		return strings.Join(raw, "\n\n")
	case "commandExecution " + partInput:
		return it.script()
	case "commandExecution " + partOutput:
		var out string
		_ = json.Unmarshal(it.Output, &out)
		return out
	case "fileChange " + partPatch:
		return it.patch(cwd)
	case "mcpToolCall " + partInput, "dynamicToolCall " + partInput:
		return fields(it.Arguments)
	case "mcpToolCall " + partOutput:
		var failure struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(it.Failure, &failure); failure.Message != "" {
			return failure.Message
		}
		var result struct {
			Content []content `json:"content"`
		}
		_ = json.Unmarshal(it.Result, &result)
		return texts(result.Content)
	case "dynamicToolCall " + partOutput:
		return texts(it.Items)
	case "collabAgentToolCall " + partInput:
		return it.Prompt
	case "enteredReviewMode " + partText, "exitedReviewMode " + partText:
		return it.Review
	}
	return ""
}

func texts(list []content) string {
	var out []string
	for _, c := range list {
		if c.Text != "" {
			out = append(out, c.Text)
		} else {
			out = append(out, "["+c.Type+"]")
		}
	}
	return strings.Join(out, "\n")
}

// said returns the words of a message, and how many pictures came with it.
func (it *item) said() (text string, images int) {
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
		Path string `json:"path"`
	}
	_ = json.Unmarshal(it.Content, &parts)
	var out []string
	for _, p := range parts {
		switch p.Type {
		case "text":
			out = append(out, p.Text)
		case "image", "localImage":
			images++
		}
	}
	return strings.Join(out, "\n"), images
}

// cutter returns the start of a part of an item.
type cutter func(part, text string, limit int) *protocol.AgentText

// step returns what a client sees of an item. ok is false for what is not
// shown.
func (it *item) step(cwd string, cut cutter) (s protocol.AgentStep, ok bool) {
	s = protocol.AgentStep{ID: it.ID, State: protocol.AgentDone, At: agentview.Now()}
	if it.Started > 0 {
		s.At = time.UnixMilli(it.Started).UTC().Format(time.RFC3339Nano)
	}
	if it.Took != nil {
		s.Ms = max(0, *it.Took)
	} else if it.Completed > it.Started {
		s.Ms = it.Completed - it.Started
	}
	switch it.Status {
	case "inProgress":
		s.State = protocol.AgentRunning
	case "failed":
		s.State = protocol.AgentFailed
	case "declined":
		s.State = protocol.AgentRefused
	}
	part := func(name string, limit int) *protocol.AgentText {
		text := it.text(name, cwd)
		if strings.TrimSpace(text) == "" {
			return nil
		}
		return cut(name, text, limit)
	}
	tool := func(name string, kind protocol.AgentToolType, what string) *protocol.AgentTool {
		s.Kind, s.Tool = protocol.StepTool, &protocol.AgentTool{Name: name, Type: kind, What: agentview.Line(what)}
		return s.Tool
	}

	switch it.Type {
	case "userMessage":
		s.Kind, s.Text = protocol.StepPrompt, part(partText, agentview.MaxText)
		_, s.Images = it.said()
	case "agentMessage":
		if len(it.Questions) > 0 {
			var titles []string
			for _, q := range it.Questions {
				titles = append(titles, q.Title)
			}
			tool("Question", protocol.ToolQuestion, strings.Join(titles, " · ")).Input = part(partInput, agentview.MaxInOut)
			break
		}
		s.Kind, s.Text = protocol.StepText, part(partText, agentview.MaxSaid)
	case "reasoning":
		s.Kind, s.Text = protocol.StepThinking, part(partText, agentview.MaxText)
		s.Quiet = s.Text == nil && s.State != protocol.AgentRunning
	case "plan":
		tool("Plan", protocol.ToolPlan, heading(it.Text)).Input = part(partInput, agentview.MaxPatch)
	case "commandExecution":
		t := it.command(tool, cwd)
		t.Input, t.Output, t.ExitCode = part(partInput, agentview.MaxInOut), part(partOutput, agentview.MaxInOut), it.ExitCode
	case "fileChange":
		it.edit(tool, cwd)
		s.Tool.Patch = part(partPatch, agentview.MaxPatch)
	case "mcpToolCall":
		t := tool(it.Server, protocol.ToolMCP, it.Tool+"("+strings.Join(short(it.Arguments), ", ")+")")
		t.Input, t.Output = part(partInput, agentview.MaxInOut), part(partOutput, agentview.MaxInOut)
	case "dynamicToolCall":
		t := tool(it.Tool, protocol.ToolOther, strings.Join(short(it.Arguments), ", "))
		t.Input, t.Output = part(partInput, agentview.MaxInOut), part(partOutput, agentview.MaxInOut)
	case "collabAgentToolCall":
		switch it.Tool {
		case "spawnAgent":
			t := tool("Agent", protocol.ToolAgent, it.Prompt)
			if len(it.Receivers) > 0 {
				t.TaskID = agentID(it.Receivers[0])
			}
		case "wait":
			tool("Wait for agents", protocol.ToolOther, "")
			s.Quiet = s.State != protocol.AgentRunning
		default:
			tool(spaced(it.Tool), protocol.ToolOther, it.Prompt)
		}
		s.Tool.Input = part(partInput, agentview.MaxInOut)
	case "subAgentActivity":
		if it.Kind != "started" {
			return s, false // the task says so
		}
		tool("Agent", protocol.ToolAgent, taskName(it.AgentPath)).TaskID = agentID(it.AgentThread)
	case "webSearch":
		switch a := it.Action; a.Type {
		case "openPage":
			tool("Open page", protocol.ToolWeb, a.URL)
		case "findInPage":
			tool("Find in page", protocol.ToolWeb, a.Pattern+" in "+a.URL)
		default:
			what := it.Query
			if what == "" {
				what = strings.Join(append([]string{a.Query}, a.Queries...), " ")
			}
			tool("Web search", protocol.ToolWeb, what)
		}
	case "imageView":
		tool("View image", protocol.ToolRead, relative(it.Path, cwd)).Path = it.Path
	case "imageGeneration":
		tool("Image", protocol.ToolOther, it.Revised).Path = it.Saved
	case "sleep":
		tool("Sleep", protocol.ToolOther, "")
		s.Quiet = true
	case "enteredReviewMode", "exitedReviewMode":
		s.Kind, s.Title = protocol.StepNotice, spaced(it.Type)
		s.Text = part(partText, agentview.MaxText)
	case "contextCompaction":
		s.Kind = protocol.StepCompaction
	case "hookPrompt":
		s.Kind, s.Title, s.Quiet = protocol.StepNotice, "Hook", true
		s.Text = part(partText, agentview.MaxText)
	default:
		s.Kind, s.Title, s.Quiet = protocol.StepNotice, spaced(it.Type), true
	}
	return s, true
}

type newTool func(name string, kind protocol.AgentToolType, what string) *protocol.AgentTool

// command says what a command does, as far as Codex can tell. A command of
// several parts is of a kind only when all of them are.
func (it *item) command(tool newTool, cwd string) *protocol.AgentTool {
	kind := ""
	var what []string
	for _, a := range it.Actions {
		if kind != "" && a.Type != kind {
			kind = "unknown"
			break
		}
		switch kind = a.Type; kind {
		case "read":
			what = append(what, relative(a.Path, cwd))
		case "search":
			where := ""
			if a.Path != "" {
				where = " in " + relative(a.Path, cwd)
			}
			what = append(what, a.Query+where)
		case "listFiles":
			what = append(what, relative(a.Path, cwd))
		}
	}
	line := strings.TrimSpace(strings.Join(what, ", "))
	switch {
	case kind == "read" && line != "":
		t := tool("Read", protocol.ToolRead, line)
		if len(it.Actions) == 1 && filepath.IsAbs(it.Actions[0].Path) {
			t.Path = it.Actions[0].Path
		}
		return t
	case kind == "search" && line != "":
		return tool("Search", protocol.ToolSearch, line)
	case kind == "listFiles":
		return tool("List", protocol.ToolSearch, strings.TrimSpace(line))
	}
	return tool("Run", protocol.ToolCommand, it.script())
}

// script returns what a command has its shell do. Codex tells the whole line.
func (it *item) script() string {
	if len(it.Actions) == 1 && it.Actions[0].Command != "" && it.Actions[0].Type == "unknown" {
		return it.Actions[0].Command
	}
	return unwrap(it.Command)
}

// unwrap takes a script out of the call of the shell that runs it.
func unwrap(line string) string {
	for _, flag := range []string{" -Command ", " -lc ", " -c "} {
		shell, script, ok := strings.Cut(line, flag)
		if !ok || strings.ContainsAny(strings.Trim(shell, `"'`), "\n'|;&") {
			continue
		}
		script = strings.TrimSpace(script)
		if n := len(script); n >= 2 && script[0] == '\'' && script[n-1] == '\'' {
			return strings.ReplaceAll(script[1:n-1], `'\''`, `'`)
		} else if n >= 2 && script[0] == '"' && script[n-1] == '"' {
			return strings.NewReplacer(`\"`, `"`, `\\`, `\`, `\$`, `$`, "\\`", "`").Replace(script[1 : n-1])
		}
		return script
	}
	return line
}

// edit says which files were changed. All that one call of the tool changes is
// one step.
func (it *item) edit(tool newTool, cwd string) {
	name := "Edit"
	var files []string
	for i, c := range it.Changes {
		path := relative(c.Path, cwd)
		if c.Kind.Move != "" {
			path += " → " + relative(c.Kind.Move, cwd)
		}
		files = append(files, path)
		is := map[string]string{"add": "Add", "delete": "Delete"}[c.Kind.Type]
		if i == 0 && is != "" {
			name = is
		} else if i > 0 && name != is {
			name = "Edit"
		}
	}
	t := tool(name, protocol.ToolEdit, strings.Join(files, ", "))
	if len(it.Changes) == 1 {
		t.Path = it.Changes[0].Path
	}
	for _, c := range it.Changes {
		for line := range strings.SplitSeq(c.hunks(), "\n") {
			switch {
			case strings.HasPrefix(line, "+"):
				t.Added++
			case strings.HasPrefix(line, "-"):
				t.Removed++
			}
		}
	}
}

// hunks returns what changed in one file. Of a file that is new or gone Codex
// gives the text.
func (c change) hunks() string {
	text := strings.ReplaceAll(c.Diff, "\r\n", "\n")
	if c.Kind.Type != "add" && c.Kind.Type != "delete" || strings.HasPrefix(text, "@@ ") || text == "" {
		return text
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	sign, head := "+", fmt.Sprintf("@@ -0,0 +1,%d @@", len(lines))
	if c.Kind.Type == "delete" {
		sign, head = "-", fmt.Sprintf("@@ -1,%d +0,0 @@", len(lines))
	}
	return head + "\n" + sign + strings.Join(lines, "\n"+sign) + "\n"
}

// patch returns what changed in all files. With more than one, each begins with
// the two lines that name it.
func (it *item) patch(cwd string) string {
	if len(it.Changes) == 1 {
		return it.Changes[0].hunks()
	}
	var out strings.Builder
	for _, c := range it.Changes {
		before, after := "a/"+relative(c.Path, cwd), "b/"+relative(c.Path, cwd)
		if c.Kind.Move != "" {
			after = "b/" + relative(c.Kind.Move, cwd)
		}
		switch c.Kind.Type {
		case "add":
			before = "/dev/null"
		case "delete":
			after = "/dev/null"
		}
		out.WriteString("--- " + before + "\n+++ " + after + "\n" + strings.TrimSuffix(c.hunks(), "\n") + "\n")
	}
	return out.String()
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

// heading returns the first line of a Markdown text that says something.
func heading(text string) string {
	for line := range strings.SplitSeq(text, "\n") {
		if line = strings.TrimSpace(strings.TrimLeft(line, "# ")); line != "" {
			return line
		}
	}
	return ""
}

// spaced makes words of a name such as sendInput.
func spaced(name string) string {
	var out strings.Builder
	for i, r := range name {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				out.WriteByte(' ')
			}
			r += 'a' - 'A'
		} else if i == 0 && r >= 'a' && r <= 'z' {
			r -= 'a' - 'A'
		}
		out.WriteRune(r)
	}
	return out.String()
}

// taskName returns the last part of the path that Codex names a subagent by,
// such as /root/look_around.
func taskName(path string) string {
	return strings.ReplaceAll(path[strings.LastIndexByte(path, '/')+1:], "_", " ")
}

// agentID returns the ID that a subagent has here: the end of the one of its
// conversation. All that began at about the same time begin with the same.
func agentID(thread string) string {
	return thread[strings.LastIndexByte(thread, '-')+1:]
}

// fields writes an input as one line for every field, in its order.
func fields(raw json.RawMessage) string {
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		if string(raw) == "null" {
			return ""
		}
		return string(raw)
	}
	var out []string
	for d.More() {
		name, err := d.Token()
		var value json.RawMessage
		if err != nil || d.Decode(&value) != nil {
			break
		}
		out = append(out, fmt.Sprintf("%v: %s", name, value))
	}
	return strings.Join(out, "\n")
}

// short returns the first plain values of an input that are not long.
func short(raw json.RawMessage) (out []string) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return nil
	}
	for d.More() && len(out) < 3 {
		var value any
		if _, err := d.Token(); err != nil || d.Decode(&value) != nil {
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
