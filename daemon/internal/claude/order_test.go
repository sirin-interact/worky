package claude

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/session"
	"github.com/sirin-interact/worky/daemon/internal/termlog"
)

// The hooks come when they happen, and the conversation is read some time
// later. Whatever comes first, Claude works while it has something to read, and
// is idle when it has not.
func TestOrderOfTurns(t *testing.T) {
	SetLimits(t, 300*time.Millisecond, time.Hour)
	for name, story := range map[string]string{
		"a turn":                             "hook hello; works; prompt hello; stop; idle",
		"one that is read after the turn":    "hook a; prompt a; hook b; waits b; enqueue b; stop; works; waits b; dequeue; works; waits b; prompt b; works; waits; stop; idle",
		"one that is read in the turn":       "hook a; hook b; enqueue b; absorb b; waits b; attached b; waits; works; stop; idle",
		"read in the turn, and told late":    "hook a; hook b; mark; stop; works; enqueue b; back; absorb b; idle; attached b; idle; waits",
		"a short turn that is read late":     "hook a; hook b; enqueue b; stop; mark; stop; works; back; dequeue; prompt b; idle; waits",
		"two of them, read late":             "hook a; hook b; hook c; enqueue b; enqueue c; stop; mark; stop; works; back; dequeue; prompt b; works; now; dequeue; prompt c; works; stop; idle",
		"the hook comes after the turn":      "hook a; prompt a; stop; idle; hook b; works; hook c; waits c; enqueue b; dequeue; prompt b; waits c; enqueue c; waits c; stop; works; dequeue; prompt c; works; waits; stop; idle",
		"the same twice":                     "hook a; hook b; enqueue b; stop; dequeue; hook b; prompt b; works; waits b; enqueue b; stop; works; dequeue; prompt b; waits; stop; idle",
		"two become one":                     "hook a; hook b; hook c; enqueue b; enqueue c; stop; dequeue; dequeue; prompt b c; works; stop; idle; waits",
		"written in another way":             "hook a; prompt a; hook [Image #1] b; enqueue b; stop; dequeue; prompt something else; waits; works; stop; idle",
		"a command":                          "hook a; enqueue /context; waits /context; stop; idle; dequeue; idle; waits",
		"a command before a message":         "hook a; enqueue /context; hook b; enqueue b; stop; works; dequeue; works; dequeue; prompt b; works; stop; idle; waits",
		"back to the input":                  "hook a; hook b; hook c; enqueue b; enqueue c; popall b; popall c; waits; works; stop; idle",
		"back to the input after the turn":   "hook a; hook b; enqueue b; stop; works; popall b; idle",
		"lost":                               "hook a; hook b; stop; works; waits b; limit; idle; waits b; hook c; works; waits; stop; idle",
		"later than the limit":               "hook a; hook b; enqueue b; stop; limit; idle; dequeue; works; prompt b; waits; stop; idle",
		"an interrupt":                       "hook a; prompt a; hook b; enqueue b; interrupt; works; dequeue; prompt b; works; stop; idle",
		"an interrupt that is told late":     "hook a; prompt a; hook b; enqueue b; wait; dequeue; interrupt; works; prompt b; works; tool; limit; works; stop; idle",
		"an interrupt of the second turn":    "hook a; hook b; enqueue b; stop; dequeue; prompt b; tool; wait; interrupt; idle",
		"a tool before the conversation":     "hook a; hook b; enqueue b; stop; tool; works; mark; limit; works; dequeue; prompt b; works; stop; idle",
		"the end of the program":             "hook a; hook b; enqueue b; end; idle; waits",
		"what a task told, before a message": "hook a; enqueue <task-notification>x</task-notification>; hook b; enqueue b; stop; works; dequeue; hook <task-notification>x</task-notification>; works; stop; works; dequeue; prompt b; stop; idle; waits",
	} {
		t.Run(name, func(t *testing.T) { play(t, story) })
	}
}

// unheard returns the source of a session with a view open, whose program does
// not run. So nothing comes from it but what a test tells.
func unheard(t *testing.T) (*Source, *agentview.Agent) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", home)
	file := filepath.Join(home, "sessions.json")
	data, _ := json.Marshal(map[string]any{"sessions": []any{map[string]any{
		"id": "s_1", "name": "c", "cwd": home, "command": []string{"claude"}, "cols": 100, "rows": 30, "conversation": "00000000-0000-4000-8000-000000000001",
	}}})
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "projects", "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "projects", "x", "00000000-0000-4000-8000-000000000001.jsonl"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := session.Open(file, termlog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Shutdown)
	var c *Source
	hub := agentview.New(m, "", func(s *session.Session, a *agentview.Agent) agentview.Source {
		c = New(s, a).(*Source)
		return c
	})
	t.Cleanup(hub.Close)
	a, perr := hub.Agent("s_1")
	if perr != nil {
		t.Fatal(perr)
	}
	v, _, perr := a.Open(context.Background(), 1, "", 0, func(string, any) int { return 0 })
	if perr != nil {
		t.Fatal(perr)
	}
	t.Cleanup(v.Close)
	return c, a
}

// What Claude had scheduled itself is told of before its first thought, which can
// take longer than a turn that never began.
func TestScheduled(t *testing.T) {
	c, a := unheard(t)
	for _, source := range []string{"system", ""} {
		c.mu.Lock()
		c.hear(event{at: time.Now(), Event: "UserPromptSubmit", Prompt: "look again"})
		line, _ := json.Marshal(map[string]any{
			"type": "user", "isMeta": true, "promptSource": source, "timestamp": time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
			"message": map[string]any{"role": "user", "content": "look again"},
		})
		c.takeRecord(c.tails[""], nil, line_(line))
		c.notBegun()
		c.mu.Unlock()
		if _, works := a.Working(); works != (source != "") {
			t.Errorf("from %q it goes on: %v", source, works)
		}
		c.mu.Lock()
		c.end(false)
		c.mu.Unlock()
	}
}

// Claude gets a shorter conversation ready while it works. When it waits for that,
// it does nothing else.
func TestCompactsByItself(t *testing.T) {
	c, a := unheard(t)
	views := uint32(1)
	after := func(events ...event) protocol.AgentDoing {
		c.mu.Lock()
		for _, e := range events {
			e.at = time.Now()
			c.hear(e)
		}
		c.mu.Unlock()
		views++
		v, is, perr := a.Open(context.Background(), views, "", 0, func(string, any) int { return 0 })
		if perr != nil {
			t.Fatal(perr)
		}
		defer v.Close()
		if is.Status.Now == nil {
			t.Fatal("there is no turn")
		}
		return is.Status.Now.Doing
	}
	input := json.RawMessage(`{"command":"pnpm test"}`)
	if now := after(event{Event: "UserPromptSubmit", Prompt: "go on"}, event{Event: "PreToolUse", Tool: "Bash", ToolUse: "t_1", Input: input},
		event{Event: "PreCompact", Trigger: "auto"}); now != protocol.DoingTool {
		t.Errorf("it is %q while a command runs", now)
	}
	if now := after(event{Event: "PostToolUse", Tool: "Bash", ToolUse: "t_1", Input: input}, event{Event: "PreCompact", Trigger: "auto"}); now != protocol.DoingCompact {
		t.Errorf("it is %q while it compacts", now)
	}
}

func play(t *testing.T, story string) {
	c, a := unheard(t)
	// The time goes on a little with every step. What the conversation says has
	// the time of when it happened: "mark" is the moment before what follows,
	// and "back" has the records that come then be from there.
	var mark time.Time
	back := false
	stamp := func() string {
		at := time.Now()
		if back {
			at = mark
			mark = mark.Add(time.Millisecond)
		}
		return at.UTC().Format("2006-01-02T15:04:05.000Z")
	}
	record := func(r map[string]any) {
		r["timestamp"] = stamp()
		line, _ := json.Marshal(r)
		c.takeRecord(c.tails[""], nil, line_(line))
	}
	waits := func() string {
		var out []string
		for _, m := range c.queue {
			if !m.note && !m.begun {
				out = append(out, m.text)
			}
		}
		return strings.Join(out, ", ")
	}
	n := 0
	for i, step := range strings.Split(story, "; ") {
		what, text, _ := strings.Cut(step, " ")
		time.Sleep(3 * time.Millisecond)
		n++
		c.mu.Lock()
		switch what {
		case "hook":
			c.hear(event{at: time.Now(), Event: "UserPromptSubmit", Prompt: text})
		case "stop":
			c.hear(event{at: time.Now(), Event: "Stop"})
		case "interrupt":
			c.hear(event{at: time.Now(), Event: "Interrupt"})
		case "end":
			c.hear(event{at: time.Now(), Event: "SessionEnd"})
		case "tool":
			c.hear(event{at: time.Now(), Event: "PreToolUse", Tool: "Bash", ToolUse: fmt.Sprint("t", n), Input: json.RawMessage("{}")})
		case "enqueue":
			record(map[string]any{"type": "queue-operation", "operation": "enqueue", "content": text})
		case "dequeue":
			record(map[string]any{"type": "queue-operation", "operation": "dequeue"})
		case "absorb":
			record(map[string]any{"type": "queue-operation", "operation": "remove", "content": text, "reason": "absorbed_mid_turn"})
		case "popall":
			record(map[string]any{"type": "queue-operation", "operation": "popAll", "content": text})
		case "attached":
			record(map[string]any{"type": "attachment", "uuid": fmt.Sprint("u", n), "attachment": map[string]any{"type": "queued_command", "prompt": text}})
		case "prompt":
			record(map[string]any{"type": "user", "uuid": fmt.Sprint("u", n), "message": map[string]any{"role": "user", "content": text}})
		case "mark":
			mark = time.Now()
			time.Sleep(20 * time.Millisecond)
		case "back":
			back = true
		case "now":
			back = false
		case "limit", "wait":
			c.mu.Unlock()
			time.Sleep(map[string]time.Duration{"limit": nextLimit + 150*time.Millisecond, "wait": 20 * time.Millisecond}[what])
			c.mu.Lock()
		case "works", "idle":
			if _, works := a.Working(); works != (what == "works") {
				t.Errorf("step %d of %q: works is %v", i+1, story, works)
			}
		case "waits":
			if got := waits(); got != text {
				t.Errorf("step %d of %q: %q waits", i+1, story, got)
			}
		default:
			t.Fatalf("what is %q", what)
		}
		c.mu.Unlock()
	}
}

// What was called before the mode was changed, and waited for the keys of that,
// does not change it back.
func TestHeldCall(t *testing.T) {
	c, a := unheard(t)
	mode := func() string {
		var is string
		a.Set(func(s *agentview.State) {
			if s.Mode != nil {
				is = string(*s.Mode) + " " + s.Model + " " + s.Effort
			}
		})
		return is
	}
	call := func(id string) {
		body := `{"hook_event_name":"PreToolUse","permission_mode":"default","model":"old","effort":{"level":"low"},"tool_name":"Bash","tool_use_id":"` + id + `","tool_input":{}}`
		r := httptest.NewRequest("POST", "/", nil)
		c.Hook(httptest.NewRecorder(), r, strings.NewReader(body))
	}
	call("one")
	if got := mode(); got != "ask old low" {
		t.Fatalf("it is in %q", got)
	}
	typing, held := make(chan struct{}), make(chan struct{})
	c.mu.Lock()
	c.typing = typing
	c.mu.Unlock()
	go func() {
		defer close(held)
		call("two")
	}()
	time.Sleep(50 * time.Millisecond)
	c.inMode("plan")
	c.mu.Lock()
	c.changes("new")
	c.a.Set(func(s *agentview.State) { s.Effort = "high" })
	c.typing = nil
	c.mu.Unlock()
	close(typing)
	<-held
	if got := mode(); got != "plan new high" || c.calls["two"] == nil {
		t.Errorf("after a call that was held it is in %q", got)
	}
}

// An ask that is not known to belong to a call ends with one that it can be
// about: the one with its input, or else the first that was asked.
func TestStrays(t *testing.T) {
	c, _ := unheard(t)
	c.mu.Lock()
	defer c.mu.Unlock()
	input := func(n int) json.RawMessage { return json.RawMessage(fmt.Sprintf(`{"command":"%d"}`, n)) }
	for n := range 4 {
		c.called(event{Tool: "Bash", ToolUse: fmt.Sprint("t", n), Input: input(n)})
	}
	for n := 10; n < 13; n++ {
		a := &asked{tool: "Bash", print: printOf("Bash", "", input(n)), out: make(chan []byte, 1)}
		if now := c.callOf("Bash", "", a.print); now != nil {
			t.Fatalf("%d is said to be about %s", n, now.id)
		}
		c.open_(fmt.Sprint("q", n), a, nil)
		a.at = a.at.Add(time.Duration(n) * time.Millisecond)
	}
	has := func(when, want string) {
		t.Helper()
		if got := strings.Join(slices.Sorted(maps.Keys(c.asks)), " "); got != want {
			t.Errorf("%s: asked are %q, want %q", when, got, want)
		}
	}
	c.hear(event{Event: "PostToolUse", Tool: "Bash", ToolUse: "t0", Input: input(0)})
	has("after one that needed no leave", "q10 q11 q12")
	c.hear(event{Event: "PostToolUse", Tool: "Bash", ToolUse: "t2", Input: input(11)})
	has("after the second", "q10 q12")
	c.ended("t1") // refused, which has no input
	has("after a no", "q12")
	c.hear(event{Event: "PreToolUse", Tool: "Read", ToolUse: "r", Input: input(1)})
	has("beside another tool", "q12")
	c.hear(event{Event: "Stop"})
	has("after the turn", "")

	// With one call there is no doubt.
	c.called(event{Tool: "WebFetch", ToolUse: "t9", Input: input(9)})
	if now := c.callOf("WebFetch", "", "another"); now == nil || now.id != "t9" {
		t.Errorf("it is about %+v", now)
	}
}

// A prompt can be a picture alone.
func TestPromptWithoutText(t *testing.T) {
	c, _ := unheard(t)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hear(event{Event: "UserPromptSubmit", Prompt: "[Image #1]"})
	c.read(&record{Type: "user", Time: time.Now().UTC().Format(time.RFC3339Nano)}, &protocol.AgentStep{Kind: protocol.StepPrompt, Images: 1})
	if len(c.queue) != 0 || !c.proved {
		t.Errorf("%d wait, and the turn has begun: %t", len(c.queue), c.proved)
	}
}

func line_(text []byte) line { return line{r: newRecord(text)} }
