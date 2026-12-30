package claude

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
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

func play(t *testing.T, story string) {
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

func line_(text []byte) line { return line{r: newRecord(text)} }
