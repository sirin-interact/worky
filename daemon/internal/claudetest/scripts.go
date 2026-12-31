package claudetest

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/showtest"
)

// Script says what the stand-in does when a message begins with a word.
var Script = map[string]string{
	"work":       "think, read, edit, keep a list, run a command for a while, and tell of it",
	"ask":        "ask for leave to run a command, with rules to choose from, or with one for the session, as in ask session",
	"rewritten":  "run three commands at once that a hook has changed, and ask for leave for each",
	"question":   "ask two questions, one with several answers, or after a slow hook, as in question late",
	"mute":       "ask a question that only the terminal shows",
	"plan":       "make a plan and ask for leave to carry it out",
	"agents":     "start two subagents in the background, one of which asks for leave to run a command that puts out so many lines, as in agents 30",
	"wait":       "wait for a subagent",
	"background": "run a command in the background",
	"twins":      "run two commands at the same moment",
	"fail":       "run a command that fails",
	"run":        "run a command that puts out so many lines, as in run 30",
	"tools":      "use a search, the web, an MCP server and a tool nobody knows",
	"show":       "look at two pictures, make files and tell of them with formulas and code",
	"slow":       "write for a while",
	"ponder":     "think for so many seconds before the first word, as in ponder 20",
	"lost":       "forget the message, if it is sent while Claude works",
	"blocked":    "forget the message, as a hook that blocks it does",
	"checked":    "have a hook look at the message for a while, which Escape ends",
	"stall":      "do nothing at all for some seconds before it takes the message",
	"trail":      "show the end of the text after the turn",
	"long":       "say something long",
	"history":    "make a conversation with that many steps, as in history 500",
	"limit":      "end the turn because of a limit",
	"stop":       "stop a subagent or a command by its name, as in stop explore-a426",
	"/compact":   "make the conversation shorter, in so many seconds, as in /compact 9, or not at all, as in /compact blocked",
	"/clear":     "begin another conversation",
	"/rewind":    "go back to before the first message",
	"/context":   "put something out",
	"/menu":      "open a menu that has nothing to do with a tool",
	"/model":     "choose a model and an effort",
}

func randomHex(n int) string {
	b := make([]byte, n/2)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *standin) command(text string) {
	name, args, _ := strings.Cut(text, " ")
	told := func(out string) {
		s.write("", object{"type": "system", "subtype": "local_command", "level": "info", "content": "<command-name>" + name + "</command-name>\n<command-message>" + name[1:] + "</command-message>\n<command-args>" + args + "</command-args>"})
		if out != "" {
			s.write("", object{"type": "system", "subtype": "local_command", "level": "info", "content": "<local-command-stdout>" + out + "</local-command-stdout>"})
		}
	}
	switch name {
	case "/menu":
		d := &dialog{title: "Menu", options: []string{"Keep everything", "Change everything"}, esc: -1, menu: true, chosen: make(chan int, 1)}
		s.open(d)
		<-d.chosen
		s.shut(d)
	case "/model":
		if args != "" {
			s.takeModel(args, told)
		} else {
			s.chooseModel(told)
		}
	case "/context":
		told("\x1b[1mContext usage\x1b[22m\n\x1b[38;2;8;145;178m⛁ ⛁\x1b[39m 62%")
		s.say("Context usage 62%")
	case "/compact":
		s.hook(context.Background(), "", "PreCompact", object{"trigger": "manual"})
		if args == "blocked" {
			told("Compaction blocked by a hook")
			return
		}
		seconds, _ := strconv.Atoi(args)
		stopped := make(chan struct{})
		s.mu.Lock()
		s.unmade = stopped
		s.mu.Unlock()
		select {
		case <-time.After(time.Duration(float64(max(seconds, 1)) * float64(time.Second) / s.speed)):
		case <-stopped:
			return
		}
		s.mu.Lock()
		s.unmade = nil
		s.mu.Unlock()
		s.write("", object{
			"type": "system", "subtype": "compact_boundary", "content": "Conversation compacted", "level": "info", "parentUuid": nil,
			"compactMetadata": object{"trigger": "manual", "preTokens": 148000, "postTokens": 21000, "durationMs": 8500},
		})
		s.write("", object{"type": "user", "isCompactSummary": true, "isVisibleInTranscriptOnly": true, "message": object{"role": "user", "content": "This session is being continued from a previous conversation."}})
		s.start("compact")
		s.hook(context.Background(), "", "PostCompact", object{"trigger": "manual"})
		s.say("Compacted")
	case "/rewind":
		s.mu.Lock()
		s.parent, s.shown = make(map[string]string), nil
		s.mu.Unlock()
		s.draw()
	case "/clear":
		s.hook(context.Background(), "", "SessionEnd", object{"reason": "clear"})
		s.mu.Lock()
		s.id, s.parent, s.shown = newUUID(), make(map[string]string), nil
		s.mu.Unlock()
		s.start("clear")
		told("")
	default:
		told("Unknown command: " + name)
		s.say("Unknown command: " + name)
	}
}

// next begins a turn with what waits, when none runs.
func (s *standin) next() {
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	if s.cancel != nil || len(s.queue) == 0 {
		s.mu.Unlock()
		cancel()
		return
	}
	s.cancel = cancel // at once, so that nobody else begins one
	text := s.queue[0]
	s.queue = s.queue[1:]
	s.record("", object{"type": "queue-operation", "operation": "dequeue"})
	s.mu.Unlock()
	if strings.HasPrefix(text, "<task-notification>") {
		s.hook(context.Background(), "", "UserPromptSubmit", object{"prompt": text})
	}
	s.play(ctx, cancel, text)
}

// turn does what a prompt says, or has it wait.
func (s *standin) turn(text string) {
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	if s.cancel != nil {
		s.mu.Unlock()
		cancel()
		s.enqueue(text)
		return
	}
	s.cancel = cancel
	s.mu.Unlock()
	s.play(ctx, cancel, text)
}

func (s *standin) play(ctx context.Context, cancel context.CancelFunc, text string) {
	s.mu.Lock()
	s.working, s.turnID = "Working…", newUUID()
	s.record("", object{"type": "permission-mode", "permissionMode": s.mode})
	r := object{"type": "user", "message": object{"role": "user", "content": text}, "promptSource": "typed"}
	if n := strings.Count(text, "[Image #"); n > 0 {
		blocks := []any{object{"type": "text", "text": text}}
		for i := range min(n, len(s.pictures)) {
			blocks = append(blocks, picture(s.pictures[i]))
		}
		r["message"] = object{"role": "user", "content": blocks}
	}
	if strings.HasPrefix(text, "<task-notification>") {
		r["promptSource"], r["origin"] = "system", object{"kind": "task-notification"}
	}
	s.record("", r)
	s.mu.Unlock()
	if !strings.HasPrefix(text, "<") {
		s.say("❯ " + text)
	}
	limited := s.script(ctx, text)
	over := ctx.Err() != nil
	cancel()
	s.mu.Lock()
	s.cancel, s.working = nil, ""
	cutOff := s.cutOff
	s.cutOff = nil
	if over {
		s.record("", object{"type": "user", "message": object{"role": "user", "content": []any{object{"type": "text", "text": "[Request interrupted by user]"}}}})
	}
	tasks := []any{}
	for _, t := range s.tasks {
		kind := "subagent"
		if t.shell {
			kind = "shell"
		}
		tasks = append(tasks, object{"id": t.id, "type": kind, "status": "running", "description": t.what, "command": t.what, "agent_type": t.kind})
	}
	s.mu.Unlock()
	switch {
	case over: // which is the one hook that Claude Code does not wait for
		id := s.turnID
		go func() {
			s.hook(context.Background(), "", "Interrupt", object{"source": "user", "reason": "stop", "prompt_id": id})
			if cutOff != nil { // it comes with the other, and as well after it
				s.hook(context.Background(), "", "MessageDisplay", cutOff)
			}
		}()
	case limited:
		s.hook(context.Background(), "", "StopFailure", object{"error": "rate_limit"})
	default:
		s.hook(context.Background(), "", "Stop", object{"background_tasks": tasks, "session_crons": []any{}})
	}
	if s.trails != nil {
		s.hook(context.Background(), "", "MessageDisplay", s.trails)
		s.trails = nil
	}
	s.write("", object{"type": "system", "subtype": "turn_duration", "durationMs": 1200})
	s.draw()
	s.next()
}

// answer writes the blocks of an answer, each as a record of its own.
func (s *standin) answer(agent string, extra object, blocks ...object) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.n++
	id := "msg_" + randomHex(16)
	for _, b := range blocks {
		r := object{"type": "assistant", "message": object{
			"id": id, "type": "message", "role": "assistant", "model": "claude-opus-5-6", "content": []any{b},
			"usage": object{"input_tokens": 2, "cache_creation_input_tokens": 1200, "cache_read_input_tokens": 60000, "output_tokens": 310},
		}}
		if b["type"] == "thinking" {
			for k, v := range extra {
				r[k] = v
			}
		}
		s.record(agent, r)
	}
}

// speak writes a text line by line, as Claude shows it, and then keeps it.
func (s *standin) speak(ctx context.Context, text string) bool {
	id := newUUID()
	lines := strings.SplitAfter(text, "\n")
	for i, line := range lines {
		if !s.wait(ctx, 120*time.Millisecond) {
			half := line[:len(line)/2]
			s.answer("", nil, object{"type": "text", "text": strings.Join(lines[:i], "") + half})
			s.mu.Lock()
			s.cutOff = object{"turn_id": s.turnID, "prompt_id": s.turnID, "message_id": id, "index": i, "final": true, "delta": half}
			s.mu.Unlock()
			return false
		}
		s.hook(ctx, "", "MessageDisplay", object{"turn_id": s.turnID, "message_id": id, "index": i, "final": i == len(lines)-1, "delta": line})
	}
	s.answer("", nil, object{"type": "text", "text": text})
	s.say("● " + text)
	return true
}

func (s *standin) think(ctx context.Context, d time.Duration, text string) bool {
	if !s.wait(ctx, d) {
		return false
	}
	s.answer("", object{"thinkingDurationMs": d.Milliseconds()}, object{"type": "thinking", "thinking": text, "signature": "x"})
	return true
}

// picture returns a PNG as the conversation has it.
func picture(data []byte) object {
	return object{"type": "image", "source": object{"type": "base64", "media_type": "image/png", "data": base64.StdEncoding.EncodeToString(data)}}
}

// use is a call of a tool.
type use struct {
	agent, name string
	input       object
	asks        bool
	suggest     []any
	mute        bool
	gives       []any         // to the agent, in place of the text
	changed     object        // the input after a hook of the user's
	late        time.Duration // how long that takes
	run         func(ctx context.Context, id string, input object) (text string, result any, err error)
}

var (
	errStopped = errors.New("stopped")
	errRefused = errors.New("refused")
)

func (s *standin) tool(ctx context.Context, u use) (id string, ok bool) {
	id = "toolu_" + randomHex(24)
	call := object{"tool_name": u.name, "tool_input": u.input, "tool_use_id": id}
	s.hook(ctx, u.agent, "PreToolUse", call)
	recorded, first := make(chan struct{}), u.input
	go func() {
		// The conversation has it a moment later.
		time.Sleep(60 * time.Millisecond)
		s.answer(u.agent, nil, object{"type": "tool_use", "id": id, "name": u.name, "input": first})
		close(recorded)
	}()
	time.Sleep(u.late)
	if u.changed != nil {
		u.input = u.changed
	}
	result := func(text string, failed bool, more object) {
		<-recorded
		content := any(text)
		if u.gives != nil && !failed {
			content = u.gives
		}
		r := object{"type": "user", "message": object{"role": "user", "content": []any{
			object{"type": "tool_result", "tool_use_id": id, "content": content, "is_error": failed},
		}}}
		for k, v := range more {
			r[k] = v
		}
		s.write(u.agent, r)
	}
	input := u.input
	if u.asks {
		var err error
		if input, err = s.leave(ctx, u); err != nil {
			more := object{"toolDenialKind": "user-rejected", "toolUseResult": "User rejected tool use"}
			result(err.Error(), true, more)
			return id, errors.Is(err, errRefused) && ctx.Err() == nil
		}
	}
	if ctx.Err() != nil {
		result("The user doesn't want to proceed with this tool use.", true, object{"toolDenialKind": "user-rejected", "toolCallEnded": "stopped_before_run"})
		return id, false
	}
	if u.agent == "" {
		<-recorded
		s.write("", object{"type": "call-started", "toolUseId": id, "name": u.name, "input": input})
	}
	begun := time.Now()
	text, more, err := u.run(ctx, id, input)
	if ctx.Err() != nil {
		result("The user doesn't want to proceed with this tool use.", true, object{"toolDenialKind": "user-rejected", "toolCallEnded": "stopped_during_run"})
		return id, false
	}
	after := object{"tool_name": u.name, "tool_input": input, "tool_use_id": id, "duration_ms": time.Since(begun).Milliseconds()}
	if err != nil {
		after["error"] = err.Error()
		s.hook(ctx, u.agent, "PostToolUseFailure", after)
		result(err.Error(), true, object{"toolUseResult": "Error: " + err.Error()})
	} else {
		after["tool_response"] = more
		s.hook(ctx, u.agent, "PostToolUse", after)
		result(text, false, object{"toolUseResult": more})
	}
	if u.agent == "" {
		s.say("● " + u.name)
		s.absorb()
	}
	return id, true
}

// absorb gives Claude the messages that wait at its next step.
func (s *standin) absorb() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, text := range s.queue {
		s.record("", object{"type": "queue-operation", "operation": "remove", "content": text, "reason": "absorbed_mid_turn"})
		s.record("", object{"type": "attachment", "attachment": object{"type": "queued_command", "prompt": text, "commandMode": "prompt"}})
	}
	s.queue = nil
}

// leave asks for leave: with the hook, and in the terminal at the same time. A
// subagent's terminal waits for the hook.
func (s *standin) leave(ctx context.Context, u use) (object, error) {
	question := u.name == "AskUserQuestion"
	d := &dialog{title: u.name + " wants to go on", options: []string{"Yes", "Yes, and do not ask again", "No"}, esc: 2, chosen: make(chan int, 1)}
	if question {
		d.options = []string{"The first one", "The second one", "Type something else"}
		d.esc = -1
	}
	hooked := make(chan object, 1)
	calling, cancel := context.WithCancel(ctx)
	if u.mute {
		cancel()
	} else {
		go func() {
			hooked <- s.hook(calling, u.agent, "PermissionRequest", object{"tool_name": u.name, "tool_input": u.input, "permission_suggestions": u.suggest})
		}()
	}
	open := false
	show := func() {
		if !open {
			open = true
			s.open(d)
		}
	}
	defer func() {
		if open {
			s.shut(d)
		}
	}()
	if u.agent == "" || u.mute {
		show()
	}
	for {
		select {
		case <-ctx.Done():
			cancel()
			return nil, errStopped
		case answer := <-hooked:
			out, _ := answer["hookSpecificOutput"].(object)
			decision, _ := out["decision"].(object)
			switch decision["behavior"] {
			case "allow":
				cancel()
				updates, _ := decision["updatedPermissions"].([]any)
				for _, up := range updates {
					if m, _ := up.(object); m["type"] == "setMode" {
						s.mu.Lock()
						s.mode, _ = m["mode"].(string)
						s.record("", object{"type": "permission-mode", "permissionMode": s.mode})
						s.mu.Unlock()
					}
				}
				if input, ok := decision["updatedInput"].(object); ok {
					return input, nil
				}
				return u.input, nil
			case "deny":
				cancel()
				message, _ := decision["message"].(string)
				if stop, _ := decision["interrupt"].(bool); stop && u.agent == "" {
					s.mu.Lock()
					end := s.cancel
					s.mu.Unlock()
					end()
					return nil, fmt.Errorf("%s%w", message, errStopped)
				}
				return nil, &refusal{message}
			}
			show() // nobody has decided
			hooked = nil
		case n := <-d.chosen:
			// The call of the hook is left open, as Claude Code does.
			context.AfterFunc(ctx, cancel)
			if n == d.esc {
				cancel()
				if u.agent != "" {
					return nil, &refusal{"Permission for this tool use was denied."} // and it goes on
				}
				s.mu.Lock()
				end := s.cancel
				s.mu.Unlock()
				if end != nil {
					end()
				}
				return nil, errStopped
			}
			if question {
				answers := object{}
				for _, q := range u.input["questions"].([]any) {
					q := q.(object)
					answers[q["question"].(string)] = q["options"].([]any)[min(n, 1)].(object)["label"]
				}
				input := object{"answers": answers}
				for k, v := range u.input {
					input[k] = v
				}
				return input, nil
			}
			return u.input, nil
		}
	}
}

// refusal is a no with a reason, after which Claude goes on.
type refusal struct{ message string }

func (r *refusal) Error() string        { return r.message }
func (r *refusal) Is(target error) bool { return target == errRefused }

// shell runs an invented command, which puts out lines.
func (s *standin) shell_(lines []string, every time.Duration, code int) func(context.Context, string, object) (string, any, error) {
	return func(ctx context.Context, _ string, input object) (string, any, error) {
		s.mu.Lock()
		dir := s.outputs()
		moved := s.nowRead
		s.mu.Unlock()
		id := "b" + randomHex(8)
		path := filepath.Join(dir, id+".output")
		f, err := os.Create(path)
		if err != nil {
			return "", nil, err
		}
		all := ""
		for i, line := range lines {
			if !s.wait(ctx, every) {
				break
			}
			select {
			case <-moved:
				// The user wants to be heard now, so this goes on by itself.
				s.goesOn(id, input["command"].(string), path, f, lines[i:], every)
				return "", object{"stdout": "", "stderr": "", "interrupted": false, "backgroundTaskId": id, "backgroundOutputPath": path, "backgroundedToDeliverMessage": true}, nil
			default:
			}
			all += line + "\n"
			_, _ = f.WriteString(line + "\n")
		}
		f.Close()
		_ = os.Remove(path)
		if code != 0 {
			return "", nil, fmt.Errorf("Exit code %d\n%s", code, all)
		}
		return all, object{"stdout": strings.TrimSuffix(all, "\n"), "stderr": "", "interrupted": false, "isImage": false}, nil
	}
}

// goesOn has a command go on in the background.
func (s *standin) goesOn(id, command, path string, f *os.File, lines []string, every time.Duration) {
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	s.tasks[id] = &running{id: id, what: command, cancel: cancel, shell: true}
	s.mu.Unlock()
	go func() {
		defer cancel()
		defer f.Close()
		for _, line := range lines {
			if !s.wait(ctx, every) {
				s.over(id, "killed", "Background command \""+command+"\" was stopped")
				return
			}
			_, _ = f.WriteString(line + "\n")
		}
		s.over(id, "completed", "Background command \""+command+"\" completed (exit code 0)")
	}()
}

// over tells Claude that a task has ended.
func (s *standin) over(id, status, summary string) {
	s.mu.Lock()
	delete(s.tasks, id)
	s.mu.Unlock()
	s.enqueue("<task-notification>\n<task-id>" + id + "</task-id>\n<status>" + status + "</status>\n<summary>" + summary + "</summary>\n</task-notification>")
}

// agent starts a subagent. steps is what it does.
func (s *standin) agent(ctx context.Context, tool, kind, what, prompt string, steps func(ctx context.Context, id string)) (id string) {
	id = "a" + randomHex(16)
	live, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	s.tasks[id] = &running{id: id, kind: kind, what: what, cancel: cancel}
	path := s.file(id)
	s.mu.Unlock()
	s.hook(ctx, id, "SubagentStart", nil)
	s.write(id, object{"type": "user", "message": object{"role": "user", "content": prompt}})
	about, _ := json.Marshal(object{"agentType": kind, "description": what, "toolUseId": tool, "spawnDepth": 1})
	meta := strings.TrimSuffix(path, ".jsonl") + ".meta.json"
	_ = os.WriteFile(meta, about, 0o600)
	go func() {
		defer cancel()
		steps(live, id)
		if live.Err() != nil {
			about, _ := json.Marshal(object{"agentType": kind, "description": what, "toolUseId": tool, "spawnDepth": 1, "stoppedByUser": true})
			_ = os.WriteFile(meta, about, 0o600)
			s.over(id, "killed", "Agent \""+what+"\" was stopped")
			return
		}
		s.answer(id, nil, object{"type": "text", "text": "Nothing else was found."})
		s.hook(context.Background(), id, "SubagentStop", object{"last_assistant_message": "Nothing else was found."})
		s.over(id, "completed", "Agent \""+what+"\" finished")
	}()
	return id
}

func (s *standin) inBackground(kind, what, prompt string, steps func(context.Context, string)) use {
	return use{name: "Agent", input: object{"subagent_type": kind, "description": what, "prompt": prompt}, run: func(ctx context.Context, tool string, _ object) (string, any, error) {
		id := s.agent(ctx, tool, kind, what, prompt, steps)
		return "Async agent launched successfully. agentId: " + id, object{"isAsync": true, "status": "async_launched", "agentId": id, "description": what, "prompt": prompt}, nil
	}}
}

func numbered(n int, text string) (out []string) {
	for i := range n {
		out = append(out, fmt.Sprintf(text, i+1))
	}
	return out
}

func constant(text string, result any) func(context.Context, string, object) (string, any, error) {
	return func(context.Context, string, object) (string, any, error) { return text, result, nil }
}

func (s *standin) read(ctx context.Context, agent, path string, lines int) bool {
	text := strings.Join(numbered(lines, "%d\tconst value = 1;"), "\n")
	_, ok := s.tool(ctx, use{agent: agent, name: "Read", input: object{"file_path": filepath.Join(s.cwd, path)}, run: constant(text, object{"type": "text", "file": object{"numLines": lines}})})
	return ok
}

// script plays what a prompt is for. It reports whether a limit was reached.
func (s *standin) script(ctx context.Context, text string) (limited bool) {
	word, rest, _ := strings.Cut(strings.TrimSpace(text), " ")
	number, _ := strconv.Atoi(strings.TrimSpace(rest))
	bash := func(command, about string, run func(context.Context, string, object) (string, any, error)) use {
		return use{name: "Bash", input: object{"command": command, "description": about}, run: run}
	}
	switch strings.ToLower(word) {
	case "work":
		todos := func(done int) use {
			var list []any
			for i, t := range []string{"See how refunds work", "Pass amount and reason", "Choose between all and a part", "Add tests"} {
				state := "pending"
				if i < done {
					state = "completed"
				} else if i == done {
					state = "in_progress"
				}
				list = append(list, object{"content": t, "status": state, "activeForm": t})
			}
			return use{name: "TodoWrite", input: object{"todos": list}, run: constant("Todos have been modified successfully", object{"oldTodos": []any{}, "newTodos": list})}
		}
		if !s.speak(ctx, "I will look at how refunds work first.") || !s.think(ctx, 1200*time.Millisecond, "") {
			return
		}
		if !s.read(ctx, "", "src/refunds/RefundForm.tsx", 142) || !s.read(ctx, "", "src/refunds/refund.ts", 40) {
			return
		}
		patch := []any{object{"oldStart": 21, "oldLines": 3, "newStart": 21, "newLines": 5, "lines": []any{
			" export async function refund(order: Order, input: RefundInput) {", "-  await api.refund(order.id);",
			"+  const amount = input.kind === \"full\" ? order.total : input.amount;", "+  if (!input.reason.trim()) throw new ReasonRequired();",
			"+  await api.refund(order.id, { amount, reason: input.reason });", " }",
		}}}
		edit := use{name: "Edit", input: object{"file_path": filepath.Join(s.cwd, "src/refunds/refund.ts"), "old_string": "  await api.refund(order.id);", "new_string": "  const amount = 1;"},
			run: constant("The file has been updated successfully.", object{"filePath": filepath.Join(s.cwd, "src/refunds/refund.ts"), "structuredPatch": patch})}
		if _, ok := s.tool(ctx, edit); !ok {
			return
		}
		if _, ok := s.tool(ctx, todos(2)); !ok {
			return
		}
		if _, ok := s.tool(ctx, bash("pnpm test refunds --reporter=verbose", "Run the tests", s.shell_([]string{
			"\x1b[2mRUN\x1b[22m  v3.2.4", "", " \x1b[32m✓\x1b[39m refund.test.ts (6)", " \x1b[32m✓\x1b[39m reasons.test.ts (3)", " \x1b[33m❯\x1b[39m RefundForm.test.tsx (4)", " Tests  13 passed",
		}, 700*time.Millisecond, 0))); !ok {
			return
		}
		s.speak(ctx, "Refunds take an **amount** and a `reason` now.\n\n- all of it\n- a part of it\n")
	case "ask":
		u := bash("pnpm test auth", "Run the login tests", s.shell_([]string{"ok"}, 50*time.Millisecond, 0))
		u.asks = true
		u.suggest = []any{
			object{"type": "addRules", "rules": []any{object{"toolName": "Bash", "ruleContent": "pnpm test *"}}, "behavior": "allow", "destination": "localSettings"},
			object{"type": "setMode", "mode": "acceptEdits", "destination": "session"},
		}
		if rest == "session" {
			u.suggest = []any{object{"type": "addDirectories", "directories": []any{"/elsewhere"}, "destination": "session"}}
		}
		if _, ok := s.tool(ctx, u); ok {
			s.speak(ctx, "Done.")
		}
	case "rewritten":
		var all sync.WaitGroup
		for i := range 3 {
			u := bash(fmt.Sprintf("git show %d", i+1), "Look at a commit", s.shell_([]string{"ok"}, 50*time.Millisecond, 0))
			u.asks, u.changed = true, object{"command": fmt.Sprintf("brief git show %d", i+1), "description": "Look at a commit"}
			all.Go(func() { s.tool(ctx, u) })
		}
		all.Wait()
		if ctx.Err() == nil {
			s.speak(ctx, "I have seen all of them.")
		}
	case "question", "mute":
		option := func(label, about string) any { return object{"label": label, "description": about} }
		u := use{name: "AskUserQuestion", asks: true, mute: word == "mute", input: object{"questions": []any{
			object{"question": "When should a refund count?", "header": "Refunds", "multiSelect": false, "options": []any{option("On the day of the refund", "Closed months stay as they are."), option("On the day of the order", "Last month changes as well.")}},
			object{"question": "Who gets a mail?", "header": "Mail", "multiSelect": true, "options": []any{option("The buyer", ""), option("The shop", "")}},
		}}, run: func(_ context.Context, _ string, input object) (string, any, error) {
			said, _ := json.Marshal(input["answers"])
			return "Your questions have been answered: " + string(said), input, nil
		}}
		if rest == "late" {
			u.late = 2 * time.Second
		}
		if _, ok := s.tool(ctx, u); ok {
			s.speak(ctx, "Then I will do it that way.")
		}
	case "plan":
		s.mu.Lock()
		s.mode = "plan"
		s.record("", object{"type": "permission-mode", "permissionMode": "plan"})
		s.mu.Unlock()
		u := use{name: "ExitPlanMode", asks: true, input: object{"plan": "# Refunds\n\n1. Take an amount\n2. Ask for a reason\n", "planFilePath": filepath.Join(s.home, "plans", "p.md")}, run: constant("User has approved your plan.", object{"plan": "# Refunds"})}
		if _, ok := s.tool(ctx, u); ok {
			s.speak(ctx, "I will begin.")
		}
	case "agents":
		look := s.shell_([]string{"8e1f0c2 Move the button"}, 50*time.Millisecond, 0)
		if number > 0 {
			look = s.shell_(numbered(number, "commit %d"), 500*time.Millisecond, 0)
		}
		sub := func(ask bool) func(context.Context, string) {
			return func(ctx context.Context, id string) {
				for i := range 200 {
					if !s.read(ctx, id, fmt.Sprintf("src/orders/part%d.ts", i+1), 20+i) || !s.wait(ctx, 1500*time.Millisecond) {
						return
					}
					if ask && i == 0 {
						if _, ok := s.tool(ctx, use{agent: id, name: "Bash", asks: true, input: object{"command": "git log --oneline -3", "description": "See what was done"}, run: look}); !ok {
							return
						}
					}
				}
			}
		}
		if !s.speak(ctx, "I will look at both places at the same time.") {
			return
		}
		if _, ok := s.tool(ctx, s.inBackground("Explore", "Find what calls the refund API", "Find every place that calls refund().", sub(false))); !ok {
			return
		}
		if _, ok := s.tool(ctx, s.inBackground("Explore", "Check the export", "See whether the export has refunds in it.", sub(true))); ok {
			s.speak(ctx, "Both are on their way.")
		}
	case "wait":
		what := "Check the totals"
		_, ok := s.tool(ctx, use{name: "Agent", input: object{"subagent_type": "Explore", "description": what, "prompt": "Check how totals are made."}, run: func(ctx context.Context, tool string, _ object) (string, any, error) {
			done := make(chan struct{})
			s.mu.Lock()
			moved := s.nowRead
			s.mu.Unlock()
			id := s.agent(ctx, tool, "Explore", what, "Check how totals are made.", func(live context.Context, id string) {
				defer close(done)
				for i := range 20 {
					if !s.read(live, id, fmt.Sprintf("src/totals/part%d.ts", i+1), 30) || !s.wait(live, 1500*time.Millisecond) {
						return
					}
				}
			})
			select {
			case <-done:
				return "The totals are right.", object{"status": "completed", "agentId": id, "content": []any{object{"type": "text", "text": "The totals are right."}}, "totalTokens": 12450}, nil
			case <-moved:
				return "Async agent launched successfully. agentId: " + id, object{"isAsync": true, "status": "async_launched", "agentId": id}, nil
			case <-ctx.Done():
				s.mu.Lock()
				if t := s.tasks[id]; t != nil {
					t.cancel()
				}
				s.mu.Unlock()
				return "", nil, ctx.Err()
			}
		}})
		if ok {
			s.speak(ctx, "That is how it is.")
		}
	case "background":
		lines := append([]string{"➜ Local: http://localhost:5173/"}, numbered(600, "15:41:52 [vite] hmr update /src/part%d.ts")...)
		_, ok := s.tool(ctx, use{name: "Bash", input: object{"command": "pnpm dev", "description": "Start the server", "run_in_background": true}, run: func(context.Context, string, object) (string, any, error) {
			id := "b" + randomHex(8)
			s.mu.Lock()
			path := filepath.Join(s.outputs(), id+".output")
			s.mu.Unlock()
			f, err := os.Create(path)
			if err != nil {
				return "", nil, err
			}
			s.goesOn(id, "pnpm dev", path, f, lines, 900*time.Millisecond)
			return "Command running in background with ID: " + id, object{"stdout": "", "stderr": "", "interrupted": false, "backgroundTaskId": id, "backgroundOutputPath": path}, nil
		}})
		if ok {
			s.speak(ctx, "The server runs.")
		}
	case "twins":
		done := make(chan struct{})
		go func() {
			defer close(done)
			s.tool(ctx, bash("pnpm lint", "Lint", s.shell_(numbered(5, "lint %d"), 300*time.Millisecond, 0)))
		}()
		s.tool(ctx, bash("pnpm build", "Build", s.shell_(numbered(5, "build %d"), 300*time.Millisecond, 0)))
		<-done
	case "run":
		if _, ok := s.tool(ctx, bash("make all", "Make it", s.shell_(numbered(max(number, 5), "part %d"), 500*time.Millisecond, 0))); ok {
			s.speak(ctx, "It is made.")
		}
	case "fail":
		if _, ok := s.tool(ctx, bash("pnpm typecheck", "Check the types", s.shell_(append([]string{"\x1b[31msrc/total.ts(18,31): error TS2339:\x1b[39m"}, numbered(38, "  at line %d")...), 10*time.Millisecond, 2))); ok {
			s.speak(ctx, "There is a mistake in the types.")
		}
	case "tools":
		for _, u := range []use{
			{name: "Grep", input: object{"pattern": "refund(", "output_mode": "files_with_matches"}, run: constant("Found 7 files\nsrc/a.ts", object{"mode": "files_with_matches", "numFiles": 7, "filenames": []any{"src/a.ts"}})},
			{name: "WebSearch", input: object{"query": "partial refund API"}, run: constant("Results", object{"query": "partial refund API", "results": []any{object{"content": []any{object{"title": "A", "url": "https://example.com/a"}, object{"title": "B", "url": "https://example.com/b"}}}}})},
			{name: "mcp__sentry__search_issues", input: object{"query": "refund", "limit": 5}, run: constant("No issues", object{"content": "No issues"})},
			{name: "BrandNewTool", input: object{"description": "Do something new", "depth": 3}, run: constant("It is done", object{"new": true})},
		} {
			if _, ok := s.tool(ctx, u); !ok {
				return
			}
		}
		s.speak(ctx, "All of them work.")
	case "show":
		if err := showtest.Files(s.cwd); err != nil {
			s.speak(ctx, err.Error())
			return
		}
		chart := showtest.Picture(640, 360)
		for _, u := range []use{
			{name: "Read", input: object{"file_path": filepath.Join(s.cwd, "out/chart.png")}, gives: []any{picture(chart)},
				run: constant("", object{"type": "image", "file": object{"type": "image/png", "originalSize": len(chart)}})},
			{name: "mcp__browser__screenshot", input: object{"tab": 1}, gives: []any{object{"type": "text", "text": "The page"}, picture(showtest.Picture(300, 500))},
				run: constant("", object{})},
		} {
			if _, ok := s.tool(ctx, u); !ok {
				return
			}
		}
		s.speak(ctx, showtest.Text)
	case "slow":
		s.speak(ctx, strings.Join(numbered(max(number, 40), "This is line %d of something slow."), "\n"))
	case "trail":
		id := newUUID()
		s.hook(ctx, "", "MessageDisplay", object{"turn_id": s.turnID, "message_id": id, "index": 0, "final": false, "delta": "The start\n"})
		s.answer("", nil, object{"type": "text", "text": "The start\nand the end"})
		s.trails = object{"turn_id": s.turnID, "message_id": id, "index": 1, "final": true, "delta": "and the end"}
	case "ponder":
		// Nothing tells of a turn before its first word.
		if s.wait(ctx, time.Duration(max(number, 1))*time.Second) {
			s.speak(ctx, "I have thought about it.")
		}
	case "long":
		s.speak(ctx, strings.Join(numbered(max(number, 3), "Line %d. "+strings.Repeat("All work and no play. ", 400)), "\n"))
	case "history":
		s.history(max(number, 100))
		s.speak(ctx, "That was long ago.")
	case "limit":
		s.answer("", nil, object{"type": "text", "text": "You've hit your limit · resets 3:50am"})
		return true
	case "stop":
		s.mu.Lock()
		found := ""
		for id, t := range s.tasks {
			if name := strings.ToLower(t.kind) + "-" + id[:4]; strings.Contains(rest, name) || strings.Contains(rest, id) || t.shell && strings.Contains(rest, t.what) {
				found = id
			}
		}
		s.mu.Unlock()
		if found == "" {
			s.speak(ctx, "I run nothing by that name.")
			return
		}
		s.tool(ctx, use{name: "TaskStop", input: object{"task_id": found}, run: func(context.Context, string, object) (string, any, error) {
			s.mu.Lock()
			t := s.tasks[found]
			s.mu.Unlock()
			what := ""
			if t != nil {
				t.cancel()
				what = t.what
			}
			return "Successfully stopped task: " + found + " (" + what + ")", object{"task_id": found, "task_type": "local_agent", "command": what}, nil
		}})
		s.speak(ctx, "I have stopped it.")
	default:
		if strings.HasPrefix(text, "<task-notification>") {
			s.speak(ctx, "One of them is done.")
			return
		}
		s.speak(ctx, "You said:\n"+text+"\n")
	}
	return false
}

// history writes a conversation that is over, without telling any hook.
func (s *standin) history(steps int) {
	for i := 0; i < steps; i += 4 {
		s.write("", object{"type": "user", "message": object{"role": "user", "content": fmt.Sprintf("Question %d", i/4+1)}})
		s.answer("", nil, object{"type": "text", "text": fmt.Sprintf("Answer **%d**.", i/4+1)})
		for j := range 2 {
			id := "toolu_" + randomHex(24)
			lines := strings.Join(numbered(10+i%30, "line %d"), "\n")
			s.answer("", nil, object{"type": "tool_use", "id": id, "name": "Bash", "input": object{"command": fmt.Sprintf("make part%d", i+j)}})
			s.write("", object{"type": "user", "message": object{"role": "user", "content": []any{object{"type": "tool_result", "tool_use_id": id, "content": lines, "is_error": false}}}, "toolUseResult": object{"stdout": lines, "stderr": ""}})
		}
	}
}

// Words returns the words of Script in their order.
func Words() []string {
	var out []string
	for word := range Script {
		out = append(out, word)
	}
	slices.Sort(out)
	return out
}
