package codextest

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/showtest"
)

// Script says what the stand-in does when a message begins with a word. The
// words are those of the stand-in for Claude Code where the same comes of them.
var Script = map[string]string{
	"work":       "think, read, edit, keep a list, run a command for a while, and tell of it",
	"ask":        "ask for leave to run a command, with rules to choose from",
	"edit":       "ask for leave to change two files",
	"question":   "ask two questions",
	"async":      "ask two questions and go on without an answer",
	"mute":       "ask something that only the terminal shows",
	"plan":       "make a plan and ask whether to carry it out, with \"free\" or \"own\" permissions",
	"agents":     "start two subagents, one of which asks for leave",
	"wait":       "wait for a subagent",
	"errand":     "start a subagent and do not wait for it, which is done after the turn",
	"background": "run a command in the background",
	"twins":      "run two commands at the same moment",
	"fail":       "run a command that fails",
	"run":        "run a command that puts out so many lines, as in run 30",
	"tools":      "use a search, the web, an MCP server and something nobody knows",
	"show":       "look at two pictures, make files and tell of them with formulas and code",
	"slow":       "write for a while",
	"ponder":     "think for so many seconds before the first word, as in ponder 20",
	"lost":       "forget the message, if it is sent while Codex works",
	"long":       "say something long",
	"history":    "make a conversation with that many steps, as in history 500",
	"limit":      "end the turn because of a limit",
	"flaky":      "lose the model for a moment, and go on",
	"warn":       "warn so many times, as in warn 300",
	"stop":       "stop a subagent or a command by its name, as in stop orders-a426",
	"crash":      "end the server, as a mistake in it would, and have so many starts fail after that, as in crash 1",
	"/compact":   "make the conversation shorter",
	"/new":       "begin another conversation, in the terminal",
	"/resume":    "go back to a conversation by its ID, in the terminal",
	"/side":      "begin a chat beside the conversation, in the terminal",
	"/back":      "go back from that, in the terminal",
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

func numbered(n int, text string) (out []string) {
	for i := range n {
		out = append(out, fmt.Sprintf(text, i+1))
	}
	return out
}

// player plays one turn.
type player struct {
	s    *server
	t    *thread
	turn *turn
}

func (s *server) play(t *thread, now *turn, text string) {
	if now == nil {
		if t.turn != nil { // the caller holds s.mu
			return
		}
		s.begin(t)
		t.turn.kind = "Compact" // the only one that begins like this
		s.begun(t)
		now = t.turn
		go s.play(t, now, text)
		return
	}
	p := &player{s, t, now}
	var failure object
	for {
		if failure = p.script(text); failure != nil {
			break
		}
		// What was sent meanwhile goes on with the turn.
		s.mu.Lock()
		p.spend()
		if now.ctx.Err() != nil {
			break // and what was sent is forgotten
		}
		steer := p.steered()
		if steer == "" {
			break
		}
		s.mu.Unlock()
		text = steer
	}
	if failure != nil {
		s.mu.Lock()
	}
	defer s.mu.Unlock()
	status := "completed"
	if now.ctx.Err() != nil {
		status, failure = "interrupted", nil
	}
	if failure != nil {
		status = "failed"
		s.tell(t.ID, "error", object{"threadId": t.ID, "turnId": now.id, "willRetry": false, "error": failure})
	}
	for id, a := range s.asks {
		if a.thread == t.ID {
			delete(s.asks, id)
			s.tell(t.ID, "serverRequest/resolved", object{"threadId": t.ID, "requestId": id})
		}
	}
	// A message that was being written is no more.
	t.running = slices.DeleteFunc(t.running, func(it object) bool { return it["type"] != "commandExecution" })
	now.cancel()
	if parent := s.threads[t.Parent]; parent != nil && status == "completed" {
		// It is told in the turn that started the subagent, also when that is over.
		s.finish(parent, s.start(parent, object{"type": "subAgentActivity", "id": "subagent-completed-" + now.id, "kind": "completed", "agentThreadId": t.ID, "agentPath": t.Path, "turnId": t.Spawned}))
	}
	t.turn, t.ended = nil, object{"id": now.id, "status": status, "error": failure, "items": []any{}}
	s.status(t)
	s.tell(t.ID, "turn/completed", object{"threadId": t.ID, "turn": t.ended})
}

// steered puts the messages that were sent into the conversation, and returns
// what the last one says. The caller holds the mutex.
func (p *player) steered() (text string) {
	for _, m := range p.turn.steer {
		p.s.user(p.t, m["clientId"].(string), m["input"].([]object))
		text = words(m["input"].([]object))
	}
	p.turn.steer, p.turn.moved = nil, make(chan struct{})
	return text
}

// spend tells a count of tokens, which comes when the model has answered. The
// caller holds the mutex.
func (p *player) spend() {
	t := p.t
	if t.Size == 0 {
		t.Size = 12000
	}
	t.Size, t.Total = t.Size+500, t.Total+t.Size+620
	usage := func(n int64) object { return object{"totalTokens": n, "inputTokens": n - 120, "outputTokens": 120} }
	p.s.tell(t.ID, "thread/tokenUsage/updated", object{"threadId": t.ID, "turnId": p.turn.id, "tokenUsage": object{
		"total": usage(t.Total), "last": usage(t.Size), "modelContextWindow": 258400,
	}})
}

func (p *player) wait(d time.Duration) bool {
	select {
	case <-after(d):
		return p.turn.ctx.Err() == nil
	case <-p.turn.ctx.Done():
		return false
	}
}

// write tells an item of a text in pieces.
func (p *player) write(it object, field, method, text string) bool {
	p.s.mu.Lock()
	it = p.s.start(p.t, it)
	p.s.mu.Unlock()
	words := strings.SplitAfter(text, " ")
	for i := 0; i < len(words); i += 3 {
		if !p.wait(30 * time.Millisecond) {
			return false
		}
		p.s.mu.Lock()
		if len(p.turn.steer) > 0 {
			// It does not go on with this, nor is it kept.
			p.t.running = slices.DeleteFunc(p.t.running, func(o object) bool { return o["id"] == it["id"] })
			p.s.mu.Unlock()
			return false
		}
		piece := strings.Join(words[i:min(i+3, len(words))], "")
		if field == "text" {
			it[field] = it[field].(string) + piece
		} else {
			it[field] = []string{it[field].([]string)[0] + piece}
		}
		p.s.tell(p.t.ID, method, object{"threadId": p.t.ID, "turnId": p.turn.id, "itemId": it["id"], "delta": piece})
		p.s.mu.Unlock()
	}
	p.s.mu.Lock()
	p.s.finish(p.t, it)
	p.s.mu.Unlock()
	return true
}

func (p *player) say(text string) bool {
	return p.write(object{"type": "agentMessage", "text": ""}, "text", "item/agentMessage/delta", text)
}

func (p *player) think(text string) bool {
	return p.write(object{"type": "reasoning", "summary": []string{""}, "content": []string{}}, "summary", "item/reasoning/summaryTextDelta", text)
}

// done tells an item that is over at once.
func (p *player) done(it object) bool {
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	if p.turn.ctx.Err() != nil {
		return false
	}
	p.s.finish(p.t, p.s.start(p.t, it))
	return true
}

// ask waits for the answer to a request. The first client has it.
func (p *player) ask(method string, params object) (json.RawMessage, bool) {
	p.s.mu.Lock()
	params["threadId"], params["turnId"], params["startedAtMs"] = p.t.ID, p.turn.id, time.Now().UnixMilli()
	a := &ask{id: p.s.last, thread: p.t.ID, method: method, params: params, answer: make(chan json.RawMessage, 1)}
	p.s.last++
	p.s.asks[a.id] = a
	p.s.status(p.t)
	for _, c := range p.s.clients {
		if c.follows[p.t.ID] {
			c.send(object{"id": a.id, "method": method, "params": params})
		}
	}
	p.s.mu.Unlock()
	select {
	case answer := <-a.answer:
		return answer, true
	case <-p.turn.ctx.Done():
		return nil, false
	}
}

func decision(answer json.RawMessage) string {
	var is struct{ Decision any }
	_ = json.Unmarshal(answer, &is)
	if word, ok := is.Decision.(string); ok {
		return word
	}
	if is.Decision != nil {
		return "rule"
	}
	return ""
}

// run is a command that the stand-in pretends to run.
type run struct {
	command string
	actions []any
	lines   []string
	every   time.Duration
	code    int
	asks    bool
	leave   bool // go on without waiting for it
}

// run returns once the command has ended, or goes on in the background.
func (p *player) run(r run) bool {
	if r.actions == nil {
		r.actions = []any{object{"type": "unknown", "command": r.command}}
	}
	shell := newID()[24:]
	it := object{
		"type": "commandExecution", "id": "exec-" + newID(), "command": "/bin/zsh -lc '" + r.command + "'", "cwd": p.t.Cwd, "commandActions": r.actions,
		"status": "inProgress", "aggregatedOutput": nil, "exitCode": nil, "durationMs": nil, "processId": shell, "source": "unifiedExecStartup",
	}
	p.s.mu.Lock()
	p.s.start(p.t, it)
	p.s.mu.Unlock()
	end := func(status string, code any, out string, began time.Time) {
		p.s.mu.Lock()
		defer p.s.mu.Unlock()
		it["status"], it["exitCode"], it["aggregatedOutput"], it["durationMs"] = status, code, out, time.Since(began).Milliseconds()
		delete(p.t.shells, shell)
		p.s.finish(p.t, it)
	}
	if r.asks {
		answer, ok := p.ask("item/commandExecution/requestApproval", object{
			"itemId": it["id"], "command": it["command"], "cwd": p.t.Cwd, "commandActions": r.actions, "reason": "May I run the tests?",
			"availableDecisions": []any{"accept", object{"acceptWithExecpolicyAmendment": object{"execpolicy_amendment": []string{"pnpm", "test"}}}, "cancel"},
		})
		if !ok {
			return false
		}
		switch decision(answer) {
		case "accept", "acceptForSession", "rule":
		case "decline":
			end("declined", nil, "", time.Now())
			return true
		default:
			end("declined", nil, "", time.Now())
			p.turn.cancel()
			return false
		}
	}
	ctx, cancel := context.WithCancel(context.Background()) // it outlives the turn
	p.s.mu.Lock()
	p.t.shells[shell] = cancel
	moved := p.turn.moved
	p.s.mu.Unlock()
	over := make(chan struct{})
	go func() {
		defer close(over)
		defer cancel()
		began, out := time.Now(), ""
		for _, line := range r.lines {
			select {
			case <-after(r.every):
			case <-ctx.Done():
				end("failed", -1, out, began)
				return
			}
			out += line + "\r\n"
			p.s.mu.Lock()
			p.s.tell(p.t.ID, "item/commandExecution/outputDelta", object{"threadId": p.t.ID, "turnId": it["turnId"], "itemId": it["id"], "delta": line + "\r\n"})
			p.s.mu.Unlock()
		}
		status := "completed"
		if r.code != 0 {
			status = "failed"
		}
		end(status, r.code, out, began)
	}()
	if r.leave {
		return p.wait(200 * time.Millisecond)
	}
	select {
	case <-over:
		return true
	case <-moved:
		return true
	case <-p.turn.ctx.Done():
		return false
	}
}

// next is where the model is asked again.
func (p *player) next() bool {
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	p.spend()
	return p.turn.ctx.Err() == nil
}

func (p *player) read(path string) bool {
	path = filepath.Join(p.t.Cwd, path)
	return p.run(run{command: "sed -n 1,200p " + filepath.Base(path), lines: numbered(20, "%d\tconst value = 1;"), actions: []any{
		object{"type": "read", "command": "sed -n 1,200p " + filepath.Base(path), "name": filepath.Base(path), "path": path},
	}})
}

const patch = "@@ -21,3 +21,5 @@\n export async function refund(order: Order, input: RefundInput) {\n-  await api.refund(order.id);\n" +
	"+  const amount = input.kind === \"full\" ? order.total : input.amount;\n+  if (!input.reason.trim()) throw new ReasonRequired();\n" +
	"+  await api.refund(order.id, { amount, reason: input.reason });\n }\n"

func (p *player) change(path, kind, diff string) object {
	return object{"path": filepath.Join(p.t.Cwd, path), "kind": object{"type": kind, "move_path": nil}, "diff": diff}
}

func (p *player) agent(name string, ask bool, parts int) string {
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	child := p.s.newThread(p.t.Cwd, p.t.Settings["model"].(string))
	child.Parent, child.Path, child.Spawned = p.t.ID, "/root/"+name, p.turn.id
	it := p.s.start(p.t, object{"type": "subAgentActivity", "kind": "started", "agentThreadId": child.ID, "agentPath": child.Path})
	p.s.finish(p.t, it)
	// Whoever follows the conversation follows those of its subagents.
	for _, c := range p.s.clients {
		if c.follows[p.t.ID] {
			c.follows[child.ID] = true
		}
	}
	p.s.begin(child)
	p.s.begun(child)
	word := "(look)"
	if ask {
		word = "(look-ask)"
	}
	p.s.go_(child, word+" "+strconv.Itoa(parts))
	return child.ID
}

// script plays what a message is for. It returns why the turn failed.
func (p *player) script(text string) (failure object) {
	word, rest, _ := strings.Cut(strings.TrimSpace(text), " ")
	number, _ := strconv.Atoi(strings.TrimSpace(rest))
	id := func() string { return "call_" + randomHex(20) }
	switch strings.ToLower(word) {
	case "work":
		_ = p.think("**Looking at refunds** They are in one file, as it seems.") && p.say("I will look at how refunds work first.") &&
			p.read("src/refunds/RefundForm.tsx") && p.read("src/refunds/refund.ts") && p.next() &&
			p.done(object{"type": "fileChange", "status": "completed", "changes": []any{p.change("src/refunds/refund.ts", "update", patch)}}) && func() bool {
			p.s.mu.Lock()
			p.s.tell(p.t.ID, "turn/plan/updated", object{"threadId": p.t.ID, "turnId": p.turn.id, "plan": []any{
				object{"step": "See how refunds work", "status": "completed"}, object{"step": "Pass amount and reason", "status": "completed"},
				object{"step": "Choose between all and a part", "status": "inProgress"}, object{"step": "Add tests", "status": "pending"},
			}})
			p.s.mu.Unlock()
			return p.next()
		}() && p.run(run{command: "pnpm test refunds --reporter=verbose", every: 700 * time.Millisecond, lines: []string{
			"\x1b[2mRUN\x1b[22m  v3.2.4", "", " \x1b[32m✓\x1b[39m refund.test.ts (6)", " \x1b[32m✓\x1b[39m reasons.test.ts (3)", " \x1b[33m❯\x1b[39m RefundForm.test.tsx (4)", " Tests  13 passed",
		}}) && p.next() && p.say("Refunds take an **amount** and a `reason` now.\n\n- all of it\n- a part of it\n")
	case "ask":
		_ = p.run(run{command: "pnpm test auth", lines: []string{"ok"}, every: 50 * time.Millisecond, asks: true}) && p.next() && p.steers() && p.say("Done.")
	case "edit":
		it := object{"type": "fileChange", "status": "inProgress", "changes": []any{p.change("src/refunds/refund.ts", "update", patch), p.change("src/refunds/reasons.ts", "add", "export const reasons = [];\n")}}
		p.s.mu.Lock()
		p.s.start(p.t, it)
		p.s.mu.Unlock()
		answer, ok := p.ask("item/fileChange/requestApproval", object{"itemId": it["id"], "reason": nil, "grantRoot": nil})
		if !ok {
			return nil
		}
		p.s.mu.Lock()
		yes := strings.HasPrefix(decision(answer), "accept")
		if it["status"] = "completed"; !yes {
			it["status"] = "declined"
		}
		p.s.finish(p.t, it)
		p.s.mu.Unlock()
		if decision(answer) == "cancel" {
			p.turn.cancel()
			return nil
		}
		_ = p.next() && p.steers() && p.say("Done.")
	case "question":
		answer, ok := p.ask("item/tool/requestUserInput", object{"itemId": id(), "isBlocking": true, "autoResolutionMs": nil, "questions": []any{
			object{"id": "count", "header": "Refunds", "question": "When should a refund count?", "isOther": true, "isSecret": false, "options": []any{
				object{"label": "On the day of the refund", "description": "Closed months stay as they are."}, object{"label": "On the day of the order", "description": "Last month changes as well."},
			}},
			object{"id": "name", "header": "Name", "question": "What is it called?", "isOther": false, "isSecret": false, "options": nil},
		}})
		_ = ok && p.next() && p.say("You chose "+string(answer))
	case "async":
		_ = p.done(object{"type": "agentMessage", "id": id(), "delivery": "async", "text": "Which color?\n- Red\n- Blue\n\nAny other wish?", "questions": []any{
			object{"title": "Which color?", "options": []string{"Red", "Blue"}}, object{"title": "Any other wish?", "options": nil},
		}}) && p.next() && p.say("I asked and go on.") && p.wait(time.Duration(number)*time.Second)
	case "mute":
		_, ok := p.ask("mcpServer/elicitation/request", object{"serverName": "sentry", "mode": "form", "message": "Which project?", "requestedSchema": object{"type": "object", "properties": object{}}})
		_ = ok && p.say("Then I will do it that way.")
	case "plan":
		p.s.mu.Lock()
		p.t.Settings["collaborationMode"] = object{"mode": "plan"}
		switch rest {
		case "free": // of a user who lets Codex do anything
			p.t.Settings["approvalPolicy"], p.t.Settings["sandboxPolicy"] = "never", object{"type": "dangerFullAccess"}
		case "own": // of one who has set it in detail
			p.t.Settings["approvalPolicy"] = object{"granular": object{"rules": true, "sandbox_approval": false}}
		}
		p.s.tell(p.t.ID, "thread/settings/updated", object{"threadId": p.t.ID, "threadSettings": p.t.Settings})
		p.s.mu.Unlock()
		p.write(object{"type": "plan", "text": ""}, "text", "item/plan/delta", "# Refunds\n\n1. Take an amount\n2. Ask for a reason\n")
	case "implement":
		p.say("I will begin.")
	case "agents":
		if p.say("I will look at both places at the same time.") {
			p.agent("find_calls", false, 200)
			p.agent("check_export", true, 200)
			_ = p.next() && p.say("Both are on their way.")
		}
	case "errand":
		p.agent("fetch_rates", false, 2)
		_ = p.next() && p.say("It is on its way.")
	case "wait":
		child := p.agent("check_totals", false, 5)
		p.s.mu.Lock()
		it := p.s.start(p.t, object{"type": "collabAgentToolCall", "tool": "wait", "status": "inProgress", "senderThreadId": p.t.ID, "receiverThreadIds": []string{}, "prompt": nil})
		moved := p.turn.moved
		p.s.mu.Unlock()
		for running := true; running; {
			select {
			case <-moved:
				running = false
			case <-p.turn.ctx.Done():
				return nil
			case <-time.After(20 * time.Millisecond):
				p.s.mu.Lock()
				running = p.s.threads[child].turn != nil
				p.s.mu.Unlock()
			}
		}
		p.s.mu.Lock()
		it["status"] = "completed"
		p.s.finish(p.t, it)
		p.s.mu.Unlock()
		_ = p.next() && p.say("That is how it is.")
	case "(look)", "(look-ask)": // what a subagent does
		for i := range number {
			if !p.read(fmt.Sprintf("src/orders/part%d.ts", i+1)) || !p.next() || !p.wait(1500*time.Millisecond) {
				return nil
			}
			if word == "(look-ask)" && i == 0 && !p.run(run{command: "git log --oneline -3", lines: []string{"8e1f0c2 Move the button"}, asks: true}) {
				return nil
			}
		}
		p.say("There are 14 places.")
	case "background":
		lines := append([]string{"➜ Local: http://localhost:5173/"}, numbered(600, "15:41:52 [vite] hmr update /src/part%d.ts")...)
		_ = p.run(run{command: "pnpm dev", lines: lines, every: 900 * time.Millisecond, leave: true}) && p.next() && p.say("The server runs.")
	case "twins":
		done := make(chan struct{})
		go func() {
			defer close(done)
			p.run(run{command: "pnpm lint", lines: numbered(5, "lint %d"), every: 300 * time.Millisecond})
		}()
		p.run(run{command: "pnpm build", lines: numbered(5, "build %d"), every: 300 * time.Millisecond})
		<-done
	case "run":
		_ = p.run(run{command: "make all", lines: numbered(max(number, 5), "part %d"), every: 500 * time.Millisecond}) && p.next() && p.steers() && p.say("It is made.")
	case "fail":
		_ = p.run(run{command: "pnpm typecheck", lines: append([]string{"\x1b[31msrc/total.ts(18,31): error TS2339:\x1b[39m"}, numbered(400, "  at line %d")...), code: 2}) && p.next() &&
			p.say("There is a mistake in the types.")
	case "tools":
		_ = p.run(run{command: "rg 'refund(' src", lines: []string{"src/a.ts"}, actions: []any{object{"type": "search", "command": "rg 'refund(' src", "query": "refund(", "path": "src"}}}) &&
			p.done(object{"type": "webSearch", "query": "partial refund API", "action": object{"type": "search", "query": "partial refund API"}}) &&
			p.done(object{"type": "mcpToolCall", "server": "sentry", "tool": "search_issues", "status": "completed", "durationMs": 40, "arguments": object{"query": "refund"}, "error": nil,
				"result": object{"content": []any{object{"type": "text", "text": "No issues"}}}}) &&
			p.done(object{"type": "brandNewThing", "depth": 3}) && p.next() && p.say("All of them work.")
	case "show":
		if err := showtest.Files(p.t.Cwd); err != nil {
			p.say(err.Error())
			break
		}
		chart := filepath.Join(p.t.Cwd, "out", "chart.png")
		encoded := base64.StdEncoding.EncodeToString(showtest.Picture(300, 500))
		_ = p.done(object{"type": "imageView", "path": chart}) &&
			p.done(object{"type": "mcpToolCall", "server": "browser", "tool": "screenshot", "status": "completed", "durationMs": 40, "arguments": object{"tab": 1}, "error": nil,
				"result": object{"content": []any{object{"type": "text", "text": "The page"}, object{"type": "image", "data": encoded, "mimeType": "image/png"}}}}) &&
			p.done(object{"type": "imageGeneration", "status": "completed", "revisedPrompt": "A chart", "result": encoded}) &&
			p.next() && p.say(showtest.Text)
	case "slow":
		p.say(strings.Join(numbered(max(number, 40), "This is line %d of something slow."), "\n"))
	case "ponder":
		if p.wait(time.Duration(max(number, 1)) * time.Second) {
			p.say("I have thought about it.")
		}
	case "long":
		p.done(object{"type": "agentMessage", "text": strings.Join(numbered(max(number, 3), "Line %d. "+strings.Repeat("All work and no play. ", 400)), "\n")})
	case "history":
		p.s.mu.Lock()
		for i := range max(number, 100) / 2 {
			for _, it := range []object{
				{"type": "userMessage", "content": []object{{"type": "text", "text": fmt.Sprintf("Question %d", i+1)}}}, {"type": "agentMessage", "text": fmt.Sprintf("Answer **%d**.", i+1)},
			} {
				it["id"], it["turnId"], it["startedAtMs"], it["completedAtMs"] = "old_"+randomHex(12), "old-"+strconv.Itoa(i), time.Now().UnixMilli(), time.Now().UnixMilli()
				p.t.Items = append(p.t.Items, it)
			}
		}
		p.s.mu.Unlock()
		p.say("That was long ago.")
	case "limit":
		return object{"message": "You’ve hit your usage limit. Try again later.", "codexErrorInfo": "usageLimitExceeded", "additionalDetails": nil}
	case "flaky":
		p.s.mu.Lock()
		p.s.tell(p.t.ID, "error", object{"threadId": p.t.ID, "turnId": p.turn.id, "willRetry": true, "error": object{"message": "Reconnecting... 1/5"}})
		p.s.mu.Unlock()
		_ = p.wait(2*time.Second) && p.run(run{command: "make all", lines: numbered(10, "part %d"), every: 500 * time.Millisecond}) && p.next() && p.say("I am back.")
	case "warn":
		p.s.mu.Lock()
		for i := range max(number, 1) {
			p.s.tell(p.t.ID, "warning", object{"threadId": p.t.ID, "message": fmt.Sprintf("Warning %d", i+1)})
		}
		p.s.mu.Unlock()
		p.say("You were warned.")
	case "stop":
		p.s.mu.Lock()
		found := false
		for _, t := range p.s.threads {
			if t.Parent == p.t.ID && strings.Contains(strings.ReplaceAll(rest, "-", "_"), strings.TrimPrefix(t.Path, "/root/")) {
				p.s.finish(p.t, p.s.start(p.t, object{"type": "subAgentActivity", "kind": "interrupted", "agentThreadId": t.ID, "agentPath": t.Path}))
				if found = true; t.turn != nil {
					t.turn.cancel()
				}
			}
		}
		if !found && len(p.t.shells) > 0 {
			for _, end := range p.t.shells {
				end()
			}
			found = true
		}
		p.s.mu.Unlock()
		if !found {
			p.say("I run nothing by that name.")
			return nil
		}
		p.say("I have stopped it.")
	case "review":
		_ = p.done(object{"type": "enteredReviewMode", "review": "current changes"}) && p.wait(300*time.Millisecond) && p.done(object{"type": "exitedReviewMode", "review": "There is nothing wrong with it."})
	case "crash":
		p.wait(200 * time.Millisecond) // the answer to the message gets out first
		conf := readConfig()
		conf.Fails = number
		_ = conf.write()
		exit()
	case "/compact":
		p.s.mu.Lock()
		it := p.s.start(p.t, object{"type": "contextCompaction"})
		p.s.mu.Unlock()
		ok := p.wait(time.Second)
		p.s.mu.Lock()
		if p.t.Size = 3000; ok {
			p.spend()
			p.s.finish(p.t, it)
		}
		p.s.mu.Unlock()
	default:
		p.say("You said:\n" + text + "\n")
	}
	return nil
}

// steers reads the messages that were sent while something ran. It reports
// whether the script goes on, and it does not when there were any.
func (p *player) steers() bool {
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	return len(p.turn.steer) == 0
}
