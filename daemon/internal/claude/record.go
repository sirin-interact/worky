package claude

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/session"
)

// record is a line of a conversation of Claude Code, as of 2.1.354. The format
// is its own and changes: what is not known here is passed over, or shown as
// it is.
type record struct {
	Type      string          `json:"type"`
	Subtype   string          `json:"subtype"`
	Operation string          `json:"operation"`
	Reason    json.RawMessage `json:"reason"`
	UUID      string          `json:"uuid"`
	Parent    *string         `json:"parentUuid"`
	Time      string          `json:"timestamp"`
	Meta      bool            `json:"isMeta"`
	Source    string          `json:"promptSource"`
	Side      bool            `json:"isSidechain"`
	Summary   bool            `json:"isCompactSummary"`
	APIError  bool            `json:"isApiErrorMessage"`
	Level     string          `json:"level"`
	Mode      string          `json:"permissionMode"`
	Denial    string          `json:"toolDenialKind"`
	Ended     string          `json:"toolCallEnded"`
	ToolUse   string          `json:"toolUseId"`
	Input     json.RawMessage `json:"input"`
	Thought   int64           `json:"thinkingDurationMs"`
	Content   json.RawMessage `json:"content"`
	Result    json.RawMessage `json:"toolUseResult"`
	Message   *struct {
		ID      string          `json:"id"`
		Model   string          `json:"model"`
		Content json.RawMessage `json:"content"`
		Usage   *usage          `json:"usage"`
	} `json:"message"`
	Attachment *struct {
		Type     string          `json:"type"`
		Hook     string          `json:"hookName"`
		Command  string          `json:"command"`
		Content  json.RawMessage `json:"content"`
		Stdout   string          `json:"stdout"`
		Stderr   string          `json:"stderr"`
		Exit     int             `json:"exitCode"`
		Ms       int64           `json:"durationMs"`
		Prompt   json.RawMessage `json:"prompt"`
		Blocking json.RawMessage `json:"blockingError"`
	} `json:"attachment"`
	Compact *struct {
		Before int64 `json:"preTokens"`
		After  int64 `json:"postTokens"`
		Ms     int64 `json:"durationMs"`
	} `json:"compactMetadata"`
}

type usage struct {
	In      int64 `json:"input_tokens"`
	Written int64 `json:"cache_creation_input_tokens"`
	Read    int64 `json:"cache_read_input_tokens"`
	Out     int64 `json:"output_tokens"`
}

type block struct {
	Type     string          `json:"type"`
	Text     string          `json:"text"`
	Thinking string          `json:"thinking"`
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Input    json.RawMessage `json:"input"`
	ToolUse  string          `json:"tool_use_id"`
	Content  json.RawMessage `json:"content"`
	Failed   bool            `json:"is_error"`
	Source   *source         `json:"source"`
}

// The kinds of lines that can hold a step. Most lines are others, and some of
// those are large, so they are told apart before they are decoded.
var kinds = [][]byte{
	[]byte(`"type":"assistant"`), []byte(`"type":"user"`), []byte(`"type":"system"`), []byte(`"type":"queued_command"`),
	[]byte(`"type":"hook_`),
}

var notShown = [][]byte{[]byte(`{"type":"api-request`), []byte(`{"type":"data-flow`), []byte(`{"type":"file-history`)}

func holdsSteps(line []byte) bool {
	for _, p := range notShown {
		if bytes.HasPrefix(line, p) {
			return false
		}
	}
	for _, k := range kinds {
		if bytes.Contains(line, k) {
			return true
		}
	}
	return false
}

// item is what a record comes to: a step, or something about an earlier one.
type item struct {
	step *protocol.AgentStep
	// message is the ID of the answer that a step of thinking is a part of.
	message string
	// result ends the call with this ID.
	result string
	finish func(s *protocol.AgentStep)
	// output is what the last command put out.
	output *protocol.AgentText
	// note is what became of a task.
	note *taskNote
	// tool is the name of the tool that a step calls.
	tool string
}

// taskNote is what Claude is told when a subagent or a command in the
// background has ended.
type taskNote struct {
	id, status, summary string
}

// where is what a record's texts are read by later.
type where struct {
	agent string
	at    int64
	in    agentview.Folder
	// catch, when it is set, gets the texts instead.
	catch func(block int, part, text string)
}

// cutter returns what cuts the texts of one part of a record.
func (w where) cutter(block int) cutter {
	return func(text string, limit int, part string) *protocol.AgentText {
		if w.catch != nil {
			w.catch(block, part, text)
			return &protocol.AgentText{}
		}
		return agentview.Cut(text, limit, ref{w.agent, w.at, block, part, 0}.String())
	}
}

// ref names a part of a text in a conversation.
type ref struct {
	agent string
	at    int64 // of the record in the file
	block int
	part  string
	from  int
}

func (r ref) String() string {
	return strings.Join([]string{"c", r.agent, strconv.FormatInt(r.at, 10), strconv.Itoa(r.block), strconv.Itoa(r.from), r.part}, "/")
}

func parseRef(text string) (r ref, ok bool) {
	parts := strings.SplitN(text, "/", 6)
	if len(parts) != 6 || parts[0] != "c" {
		return r, false
	}
	at, err1 := strconv.ParseInt(parts[2], 10, 64)
	block, err2 := strconv.Atoi(parts[3])
	from, err3 := strconv.Atoi(parts[4])
	r = ref{parts[1], at, block, parts[5], from}
	return r, err1 == nil && err2 == nil && err3 == nil && at >= 0 && block >= 0 && from >= 0
}

var (
	reminder = regexp.MustCompile(`(?s)<system-reminder>.*?</system-reminder>\s*`)
	pasted   = regexp.MustCompile(`\n*</?pasted_content[^>]*>\n*`)
	tag      = func(name string) *regexp.Regexp { return regexp.MustCompile(`(?s)<` + name + `>(.*?)</` + name + `>`) }

	commandName, commandArgs    = tag("command-name"), tag("command-args")
	commandOut, commandErr      = tag("local-command-stdout"), tag("local-command-stderr")
	shellIn, shellOut, shellErr = tag("bash-input"), tag("bash-stdout"), tag("bash-stderr")
	noteID, noteState, noteSum  = tag("task-id"), tag("status"), tag("summary")
)

func inTag(re *regexp.Regexp, text string) (string, bool) {
	m := re.FindStringSubmatch(text)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// asNote reads what Claude is told of a task.
func asNote(text string) *taskNote {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "<task-notification>") {
		return nil
	}
	n := &taskNote{}
	n.id, _ = inTag(noteID, text)
	n.status, _ = inTag(noteState, text)
	n.summary, _ = inTag(noteSum, text)
	return n
}

func (n *taskNote) state() protocol.AgentState {
	switch n.status {
	case "completed":
		return protocol.AgentDone
	case "failed":
		return protocol.AgentFailed
	case "killed", "stopped":
		return protocol.AgentStopped
	}
	return protocol.AgentRunning
}

// texts returns the texts in a content, which is a string or a list of blocks.
func texts(content json.RawMessage) (text string, blocks []block) {
	if json.Unmarshal(content, &text) == nil {
		return text, nil
	}
	_ = json.Unmarshal(content, &blocks)
	var out []string
	named := false // the text has a mark for its images already
	for _, b := range blocks {
		if b.Type == "text" {
			out = append(out, b.Text)
			named = named || strings.Contains(b.Text, "[Image #")
		} else if b.Type == "image" && !named {
			out = append(out, "[image]")
		}
	}
	return strings.Join(out, "\n"), blocks
}

// items returns what a record comes to. The Pos of a step is where the record
// is.
func items(r *record, w where) []item {
	step := func(kind protocol.AgentStepKind, block int) *protocol.AgentStep {
		id := r.UUID
		if id == "" {
			id = "r" + strconv.FormatInt(w.at, 10)
		}
		if block > 0 {
			id += "." + strconv.Itoa(block)
		}
		return &protocol.AgentStep{
			ID: id, Pos: float64(w.at) + float64(block)/1000, Kind: kind, State: protocol.AgentDone, At: r.Time,
		}
	}
	said := func(kind protocol.AgentStepKind, text string) []item {
		s := step(kind, 0)
		s.Text = w.cutter(0)(text, agentview.MaxText, "text")
		return []item{{step: s}}
	}

	switch r.Type {
	case "assistant":
		if r.Message == nil {
			return nil
		}
		_, blocks := texts(r.Message.Content)
		var out []item
		for i, b := range blocks {
			switch b.Type {
			case "text":
				kind := protocol.StepText
				if r.APIError {
					kind = protocol.StepError
				}
				if strings.TrimSpace(b.Text) == "" {
					continue
				}
				s := step(kind, i)
				s.Text = w.cutter(i)(b.Text, agentview.MaxSaid, "text")
				out = append(out, item{step: s})
			case "thinking", "redacted_thinking":
				s := step(protocol.StepThinking, i)
				s.Ms = r.Thought
				if strings.TrimSpace(b.Thinking) != "" {
					s.Text = w.cutter(i)(b.Thinking, agentview.MaxText, "text")
				} else if s.Ms < 1000 {
					continue // there is nothing to say about it
				}
				out = append(out, item{step: s, message: r.Message.ID})
			case "tool_use", "server_tool_use":
				s := step(protocol.StepTool, i)
				s.ID, s.State = b.ID, protocol.AgentRunning
				s.Tool = describe(b.Name, b.Input, w.in, w.cutter(i))
				out = append(out, item{step: s, tool: b.Name})
			}
		}
		return out

	case "user":
		if r.Message == nil || r.Summary {
			return nil
		}
		text, blocks := texts(r.Message.Content)
		var out []item
		images := 0
		pictures := w.pictures(blocks, func(i int) (int, int) { return i, 0 })
		for i, b := range blocks {
			switch b.Type {
			case "tool_result":
				out = append(out, r.result(b, i, w))
			case "image":
				images++
			}
		}
		if len(out) > 0 || r.Meta {
			return out
		}
		return pictured(r.prompt(text, images, step, w), pictures)

	case "system":
		text, _ := texts(r.Content)
		switch r.Subtype {
		case "compact_boundary":
			s := step(protocol.StepCompaction, 0)
			if r.Compact != nil {
				s.TokensBefore, s.TokensAfter, s.Ms = r.Compact.Before, r.Compact.After, r.Compact.Ms
			}
			return []item{{step: s}}
		case "local_command":
			return r.prompt(text, 0, step, w)
		case "turn_duration", "stop_hook_summary", "away_summary", "file_snapshot":
			return nil
		}
		if strings.TrimSpace(text) == "" {
			return nil
		}
		out := said(protocol.StepNotice, text)
		out[0].step.Quiet = r.Level != "error" && r.Level != "warning"
		if r.Level == "error" {
			out[0].step.Kind = protocol.StepError
		}
		return out

	case "attachment":
		a := r.Attachment
		if a == nil {
			return nil
		}
		if a.Type == "queued_command" {
			text, blocks := texts(a.Prompt)
			images := 0
			for _, b := range blocks {
				if b.Type == "image" {
					images++
				}
			}
			if r.Meta {
				return nil
			}
			return pictured(r.prompt(text, images, step, w), w.pictures(blocks, func(i int) (int, int) { return i, 0 }))
		}
		return r.hook(step, w)
	}
	return nil
}

// prompt returns what the user said, or what stands in its place.
func (r *record) prompt(text string, images int, step func(protocol.AgentStepKind, int) *protocol.AgentStep, w where) []item {
	cut := w.cutter(0)
	command := func(title string) []item {
		s := step(protocol.StepCommand, 0)
		s.Title = agentview.Line(title)
		return []item{{step: s}}
	}
	trimmed := strings.TrimSpace(text)
	if strings.HasPrefix(trimmed, "<") {
		if n := asNote(trimmed); n != nil {
			s := step(protocol.StepNotice, 0)
			s.State, s.Text = n.state(), cut(n.summary, agentview.MaxText, "note")
			if s.State == protocol.AgentRunning {
				s.State = protocol.AgentDone
			}
			return []item{{step: s, note: n}}
		}
		if name, ok := inTag(commandName, trimmed); ok {
			args, _ := inTag(commandArgs, trimmed)
			return command(name + " " + args)
		}
		if in, ok := inTag(shellIn, trimmed); ok {
			return command("! " + in)
		}
		for _, pair := range [][2]*regexp.Regexp{{commandOut, commandErr}, {shellOut, shellErr}} {
			out, ok1 := inTag(pair[0], trimmed)
			bad, ok2 := inTag(pair[1], trimmed)
			if !ok1 && !ok2 {
				continue
			}
			all := strings.TrimSpace(strings.TrimRight(out, "\n") + "\n" + bad)
			if all == "" {
				return nil
			}
			return []item{{output: cut(all, agentview.MaxInOut, "cmd")}}
		}
	}
	if strings.HasPrefix(trimmed, "[Request interrupted by user") {
		s := step(protocol.StepNotice, 0)
		s.State, s.Text = protocol.AgentStopped, cut(strings.Trim(trimmed, "[]"), agentview.MaxText, "text")
		return []item{{step: s}}
	}
	text = said(text)
	if text == "" && images == 0 {
		return nil
	}
	s := step(protocol.StepPrompt, 0)
	s.Images = images
	if text != "" {
		s.Text = cut(text, agentview.MaxText, "prompt")
	}
	return []item{{step: s}}
}

// said returns a prompt without what Claude Code and Worky have put around it.
func said(text string) string {
	if strings.Contains(text, "<system-reminder>") {
		text = reminder.ReplaceAllString(text, "")
	}
	if strings.Contains(text, "pasted_content") {
		text = pasted.ReplaceAllString(text, "\n")
	}
	return session.Asked(strings.TrimSpace(text))
}

// result returns what ends a call.
func (r *record) result(b block, i int, w where) item {
	text, parts := texts(b.Content)
	if strings.Contains(text, "<system-reminder>") {
		text = reminder.ReplaceAllString(text, "")
	}
	pictures := w.pictures(parts, func(n int) (int, int) { return i, n + 1 })
	raw, denial, ended, at := r.Result, r.Denial, r.Ended, r.Time
	return item{result: b.ToolUse, finish: func(s *protocol.AgentStep) {
		if s.Tool == nil {
			return
		}
		t := *s.Tool
		s.State = protocol.AgentDone
		switch {
		case denial == "interrupted" || denial == "cancelled" || strings.HasPrefix(ended, "stopped"):
			s.State = protocol.AgentStopped
		case denial != "":
			s.State = protocol.AgentRefused
			text = refused(text)
		case b.Failed:
			s.State = protocol.AgentFailed
		}
		if s.Ms == 0 {
			s.Ms = between(s.At, at)
		}
		finish(&t, toolName(s), text, raw, b.Failed || s.State != protocol.AgentDone, w.cutter(i))
		t.Pictures = pictures
		s.Tool = &t
	}}
}

// toolName returns the name that Claude has for a tool that is shown by
// another one.
func toolName(s *protocol.AgentStep) string {
	t := s.Tool
	switch t.Type {
	case protocol.ToolAgent:
		return "Agent"
	case protocol.ToolEdit:
		if t.Name == "Update" {
			return "Edit"
		}
	case protocol.ToolTodos:
		return "TodoWrite"
	case protocol.ToolMCP:
		return "mcp"
	case protocol.ToolOther:
		if t.Name == nameStop {
			return "TaskStop"
		} else if t.Name == nameWait {
			return "Yield"
		}
	}
	return t.Name
}

func between(from, to string) int64 {
	a, err1 := time.Parse(time.RFC3339Nano, from)
	b, err2 := time.Parse(time.RFC3339Nano, to)
	if err1 != nil || err2 != nil || b.Before(a) {
		return 0
	}
	return b.Sub(a).Milliseconds()
}

// hook returns a step for a hook of the user's that had something to say. Most
// have not, and there can be several for each tool.
func (r *record) hook(step func(protocol.AgentStepKind, int) *protocol.AgentStep, w where) []item {
	a := r.Attachment
	if a.Hook == "" || strings.Contains(a.Command, " report -hook") {
		return nil
	}
	content, _ := texts(a.Content)
	text := first(content, a.Stdout, a.Stderr)
	state := protocol.AgentDone
	switch a.Type {
	case "hook_success":
		if text == "" {
			return nil
		}
	case "hook_cancelled":
		state = protocol.AgentStopped
	case "hook_blocking_error", "hook_non_blocking_error", "hook_error_during_execution":
		state = protocol.AgentFailed
	default:
		return nil
	}
	event, _, _ := strings.Cut(a.Hook, ":")
	s := step(protocol.StepTool, 0)
	s.State, s.Ms, s.Quiet = state, a.Ms, state == protocol.AgentDone
	s.Tool = &protocol.AgentTool{Name: "Hook", Type: protocol.ToolHook, What: agentview.Line(strings.TrimSuffix(event+" · "+hookProgram(a.Command), " · "))}
	if a.Command != "" {
		s.Tool.Input = w.cutter(0)(a.Command, agentview.MaxInOut, "hook")
	}
	if text != "" {
		s.Tool.Output = w.cutter(0)(text, agentview.MaxInOut, "hooked")
	}
	return []item{{step: s}}
}

// hookProgram returns the name of what a hook runs.
func hookProgram(command string) string {
	word, _, _ := strings.Cut(strings.TrimSpace(command), " ")
	word = strings.Trim(word, `"'`)
	if i := strings.LastIndexAny(word, `/\`); i >= 0 {
		word = word[i+1:]
	}
	return word
}
