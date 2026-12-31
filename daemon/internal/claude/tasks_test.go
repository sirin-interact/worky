package claude_test

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

func TestAgents(t *testing.T) {
	d := start(t)
	defer d.hub.Subscribe()()
	s := d.launch(nil)
	c := d.open(s)
	c.send("agents")
	ask := c.asked(1)[0]
	c.idle()
	st, steps, tasks := c.now()
	if len(tasks) != 2 || tasks[0].Title != "Find what calls the refund API" || tasks[1].State != protocol.AgentWaiting || tasks[1].ID != ask.TaskID || ask.StepID == "" {
		t.Fatalf("the tasks are %+v, and it asks %+v", tasks, ask)
	}
	if !regexp.MustCompile(`^explore-a[0-9a-f]{3}$`).MatchString(tasks[0].Name) || tasks[0].Input == nil || tasks[0].Input.Text != "Find every place that calls refund()." {
		t.Errorf("the first is %+v", tasks[0])
	}
	if st.Now == nil || st.Now.Doing != protocol.DoingAgents || st.Now.Turn != "" {
		t.Errorf("now is %+v", st.Now)
	}
	i := slices.IndexFunc(steps, func(s protocol.AgentStep) bool { return s.ID == tasks[0].StepID })
	if i < 0 || steps[i].Tool.TaskID != tasks[0].ID || steps[i].State != protocol.AgentDone || steps[i].Tool.Name != "Explore" {
		t.Errorf("the step of the first is %d in %q", i, brief(steps))
	}
	agents := s.Info().Agents
	if len(agents) != 2 || agents[0].Name != tasks[0].Name || agents[0].Waiting || !agents[1].Waiting {
		t.Errorf("the session has %+v", agents)
	}
	if got := s.Info().State; got == nil || *got != protocol.StateWaiting {
		t.Errorf("the session is %v", got)
	}

	// While it waits the terminal is free, and a message gets through.
	c.send("hello")
	c.says("text done You said:|hello")
	c.idle()

	// Its own conversation.
	sub := view(t, c.a, tasks[1].ID)
	sub.says("prompt done See whether the export has refunds in it.")
	sub.says("tool waiting Bash git log --oneline -3")
	c.answer(protocol.AgentAnswerParams{AskID: ask.ID, Choice: "allow"})
	sub.says("tool done Bash git log --oneline -3 =0")
	sub.says("tool done Read src/orders/part4.ts")
	if sub.status != nil {
		t.Error("a subagent has a status")
	}

	// The turn is over and they run, so a message gets through, and the name is
	// enough to say which one.
	c.wait("both run", func(_ *protocol.AgentStatus, _ []protocol.AgentStep, tasks []protocol.AgentTask) bool {
		return tasks[0].State == protocol.AgentRunning && tasks[1].State == protocol.AgentRunning && tasks[1].Tokens > 0
	})
	c.send("stop " + tasks[0].Name)
	c.wait("one has stopped", func(_ *protocol.AgentStatus, _ []protocol.AgentStep, now []protocol.AgentTask) bool {
		return now[0].State == protocol.AgentStopped && now[0].EndedAt != "" && now[1].State == protocol.AgentRunning
	})
	c.says("tool done Stop Task Find what calls the refund API")
	c.idle()
	until(t, "the session has one left", func() bool { return len(s.Info().Agents) == 1 })
	if _, _, perr := c.a.Open(context.Background(), 9, "nothing", 0, c.take); perr == nil || perr.Code != protocol.ErrNotFound {
		t.Errorf("a subagent that there is not: %v", perr)
	}
	if _, _, perr := c.a.Open(context.Background(), 9, "../../x", 0, c.take); perr == nil || perr.Code != protocol.ErrNotFound {
		t.Errorf("a path for a subagent: %v", perr)
	}
}

func TestBackground(t *testing.T) {
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	c.send("background")
	c.idle()
	_, _, tasks := c.now()
	if len(tasks) != 1 || tasks[0].Type != protocol.TaskCommand || tasks[0].Title != "pnpm dev" || tasks[0].State != protocol.AgentRunning || tasks[0].Name != "" {
		t.Fatalf("the tasks are %+v", tasks)
	}
	if got := s.Info(); len(got.Agents) != 0 || got.State == nil || *got.State != protocol.StateDone {
		t.Errorf("the session is %v with %+v", got.State, got.Agents)
	}
	id := tasks[0].ID
	out, started, perr := c.v.Follow(id)
	if perr != nil {
		t.Fatal(perr)
	}
	c.mu.Lock()
	c.outputs[id] = out.Text
	c.mu.Unlock()
	started()
	text := func() string {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.outputs[id]
	}
	until(t, "there is more", func() bool { return strings.Contains(text(), "part8.ts\n") })
	var want strings.Builder
	want.WriteString("➜ Local: http://localhost:5173/\n")
	for i := range strings.Count(text(), "\n") - 1 {
		fmt.Fprintf(&want, "15:41:52 [vite] hmr update /src/part%d.ts\n", i+1)
	}
	if got := text(); !strings.HasPrefix(want.String()+"15:41:52 [vite]", got) && got != want.String() {
		t.Errorf("the output is %q", got)
	}
	if out.More == "" {
		t.Fatal("the whole output cannot be read")
	}
	if part, perr := c.a.Read(context.Background(), out.More); perr != nil || !strings.HasPrefix(part.Text, "➜ Local") {
		t.Errorf("reading it: %q, %v", part.Text, perr)
	}
	c.v.Unfollow(id)
	c.send("stop pnpm dev")
	c.wait("it has stopped", func(_ *protocol.AgentStatus, _ []protocol.AgentStep, tasks []protocol.AgentTask) bool {
		return tasks[0].State == protocol.AgentStopped
	})
	if out, _, perr := c.v.Follow(id); perr != nil || !out.Ended || !strings.Contains(out.Text, "part8.ts") {
		t.Errorf("after the end: %+v, %v", out, perr)
	}
}

func TestTools(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil))
	c.send("tools")
	c.says("text done All of them work.")
	c.idle()
	c.send("fail")
	c.says("text done There is a mistake")
	c.idle()
	c.send("twins")
	c.says("tool running Bash pnpm build")
	_, steps, _ := c.now()
	for _, s := range steps[len(steps)-2:] {
		// Which file is whose cannot be told, so nothing is said.
		if out, _, perr := c.v.Follow(s.ID); perr != nil || out.Text != "" || out.More != "" {
			t.Errorf("the output of one of two: %+v, %v", out, perr)
		}
	}
	c.idle()
	want := []string{
		"prompt done tools",
		"tool done Grep refund( #7",
		"tool done WebSearch partial refund API #2",
		"tool done sentry search_issues(5, refund)",
		"tool done BrandNewTool Do something new",
		"text done All of them work.",
		"prompt done fail",
		"tool failed Bash pnpm typecheck =2",
		"text done There is a mistake in the types.",
	}
	_, steps, _ = c.now()
	if got := brief(steps); len(got) < 9 || !slices.Equal(got[:9], want) {
		t.Errorf("the steps are\n%s", strings.Join(got, "\n"))
	}
	out := steps[7].Tool.Output
	if out == nil || !strings.HasPrefix(out.Text, "\x1b[31msrc/total.ts") || out.Lines != 39 {
		t.Errorf("the output is %+v", out)
	}
	c.again()
}

func TestLimit(t *testing.T) {
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	c.send("limit")
	c.idle()
	until(t, "the session is limited", func() bool { return s.Info().Limited })
	// To make the conversation shorter does not lift that.
	c.send("/compact blocked")
	c.says("command done /compact blocked")
	c.idle()
	until(t, "the session is limited still", func() bool { return s.Info().Limited })
	c.send("hello")
	c.idle()
	if s.Info().Limited {
		t.Error("it is still limited")
	}
}

// A long answer is there as it is written. What was sent of it is not sent again.
func TestLong(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil))
	whole := ""
	for i := range 60 {
		whole += fmt.Sprintf("Line %d. %s\n", i+1, strings.Repeat("All work and no play. ", 400))
	}
	c.mu.Lock()
	c.bytes = 0
	most := 0
	c.each = func(_ *protocol.AgentStatus, steps []protocol.AgentStep) {
		if len(steps) == 0 || steps[len(steps)-1].Kind != protocol.StepText {
			return
		}
		last := steps[len(steps)-1]
		if !strings.HasPrefix(whole, last.Text.Text) {
			c.wrong = append(c.wrong, fmt.Sprintf("there is a hole in %d bytes", len(last.Text.Text)))
		}
		if last.State == protocol.AgentRunning {
			most = max(most, len(last.Text.Text))
		}
	}
	c.mu.Unlock()
	c.send("long 60")
	c.says("text done Line 1.")
	c.idle()
	c.wait("all of it can be read", func(_ *protocol.AgentStatus, steps []protocol.AgentStep, _ []protocol.AgentTask) bool {
		last := steps[len(steps)-1]
		if last.Text == nil || last.Text.More == "" {
			return false
		}
		all, perr := c.a.Read(context.Background(), last.Text.More)
		return perr == nil && strings.HasPrefix(all.Text, last.Text.Text)
	})
	c.mu.Lock()
	defer c.mu.Unlock()
	if most < 50<<10 {
		t.Errorf("only %d bytes were there while it was written", most)
	}
	if c.bytes > 400<<10 {
		t.Errorf("%d bytes were sent", c.bytes)
	}
	t.Logf("%d bytes shown while it was written, %d sent", most, c.bytes)
}

func TestConversations(t *testing.T) {
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	c.send("hello")
	c.idle()
	c.send("/context")
	c.says("command done /context")
	c.wait("the command has its output", func(_ *protocol.AgentStatus, steps []protocol.AgentStep, _ []protocol.AgentTask) bool {
		last := steps[len(steps)-1]
		return last.Text != nil && strings.Contains(last.Text.Text, "62%")
	})
	c.send("/compact")
	c.says("compaction done")
	_, steps, _ := c.now()
	if last := steps[len(steps)-1]; last.TokensBefore != 148000 || last.TokensAfter != 21000 {
		t.Errorf("the last step is %+v", last)
	}
	before := s.Info().Conversation
	c.send("history 300")
	c.says("text done That was long ago.")
	c.idle()
	// That text was heard. The conversation is read a moment later.
	c.says("prompt done Question 75")
	c.again()

	// The older ones come page by page, each once and in their order.
	other := view(t, c.a, "")
	pages := 0
	for before := other.before; before != ""; pages++ {
		out, perr := other.v.More(context.Background(), before, 50)
		if perr != nil {
			t.Fatal(perr)
		}
		if len(out.Steps) == 0 || pages > 20 {
			t.Fatalf("page %d has %d steps", pages, len(out.Steps))
		}
		for _, s := range out.Steps {
			if _, ok := other.steps[s.ID]; ok {
				t.Fatalf("%s came twice", s.ID)
			}
			other.steps[s.ID] = s
		}
		before = out.Before
	}
	_, all, _ := other.now()
	lines := brief(all)
	n := 0
	for _, line := range lines {
		if strings.HasPrefix(line, "prompt done Question ") {
			if n++; line != fmt.Sprintf("prompt done Question %d", n) {
				t.Fatalf("%q is number %d", line, n)
			}
		}
	}
	if n != 75 || lines[0] != "prompt done hello" || pages < 4 {
		t.Errorf("%d questions in %d pages after %q", n, pages, lines[0])
	}

	c.send("/clear")
	c.wait("it is another conversation", func(st *protocol.AgentStatus, steps []protocol.AgentStep, _ []protocol.AgentTask) bool {
		return st.Conversation != before && len(steps) <= 1
	})
	c.send("hello again")
	c.says("text done You said:|hello again")
	c.idle()
	id := s.Info().Conversation

	// After its end it can still be read, and nothing be done.
	s.Input([]byte("\x03"))
	until(t, "it has ended", func() bool { return s.Info().Status == protocol.StatusExited })
	c.wait("nothing can be done", func(st *protocol.AgentStatus, _ []protocol.AgentStep, _ []protocol.AgentTask) bool {
		return len(st.Can) == 0
	})
	if _, perr := c.trySend(protocol.AgentSendParams{Text: "x"}); perr == nil || perr.Code != protocol.ErrInvalidRequest {
		t.Errorf("a message to one that has ended: %v", perr)
	}
	c.again()

	if _, perr := d.sessions.Restart(protocol.SessionRestartParams{SessionID: s.Info().ID, Resume: true}); perr != nil {
		t.Fatal(perr)
	}
	c.wait("it goes on", func(st *protocol.AgentStatus, steps []protocol.AgentStep, _ []protocol.AgentTask) bool {
		return st.Conversation == id && len(st.Can) > 0 && len(steps) > 0
	})
	c.send("third")
	c.says("text done You said:|third")
	c.idle()
	c.again()
	if _, steps, _ := c.now(); !slices.Contains(brief(steps), "prompt done hello again") {
		t.Errorf("after it was resumed there is %q", brief(steps))
	}
}

// Whatever a conversation has in it, the view shows the rest.
func TestBrokenConversation(t *testing.T) {
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	c.send("hello")
	c.idle()
	files, err := os.ReadDir(d.home + "/projects")
	if err != nil {
		t.Fatal(err)
	}
	path := d.home + "/projects/" + files[0].Name() + "/" + s.Info().Conversation + ".jsonl"
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		`{"type":"user"`, `not json "type":"user"`, `{"type":"user","message":7}`, `{"type":"assistant","message":{"content":{"a":1}}}`,
		`{"type":"assistant","uuid":"u1","message":{"id":"x","content":[{"type":"hologram","text":"?"},{"type":"tool_use","id":"t1","name":"Bash","input":"not an object"}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"hologram"}]}]},"toolUseResult":[1,2]}`,
		`{"type":"system","subtype":"something_new","content":"News","uuid":"u2"}`, `{"type":"brand-new","content":"type\":\"user\""}`,
	} {
		_, _ = f.WriteString(line + "\n")
	}
	f.Close()
	c.says("notice done News")
	c.says("tool done Bash")
	c.send("and on")
	c.says("text done You said:|and on")
	c.idle()
	c.again()
}

// To make a conversation shorter takes long, and is to be seen meanwhile. It can
// end in ways that no hook tells of.
func TestCompact(t *testing.T) {
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	c.send("hello")
	c.says("text done You said:|hello")
	c.idle()
	compacts := func(command string) (turn string) {
		c.send(command)
		c.wait("it makes the conversation shorter", func(st *protocol.AgentStatus, _ []protocol.AgentStep, _ []protocol.AgentTask) bool {
			if st.Now == nil || st.Now.Doing != protocol.DoingCompact {
				return false
			}
			turn = st.Now.Turn
			return true
		})
		return turn
	}
	compacts("/compact 9")
	if queued, perr := c.trySend(protocol.AgentSendParams{Text: "and then"}); perr != nil || !queued {
		t.Fatalf("a message meanwhile: queued %v, %v", queued, perr)
	}
	c.says("compaction done")
	c.says("text done You said:|and then")
	c.idle()
	if perr := c.a.Interrupt(context.Background(), compacts("/compact 60")); perr != nil {
		t.Errorf("stopping it: %v", perr)
	}
	c.idle()
	c.send("/compact blocked")
	c.says("command done /compact blocked")
	c.idle()

	// It leaves nothing behind that would keep Claude awake.
	c.send("hello")
	c.idle()
	compacts("/compact 3")
	c.idle()
	c.v.Close()
	until(t, "it sleeps", func() bool {
		d.sessions.DozeOff(time.Nanosecond)
		return s.Info().Asleep
	})
}

// Back at the first message, nothing of what was said is part of the
// conversation.
func TestRewoundToTheStart(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil))
	for _, text := range []string{"one", "two"} {
		c.send(text)
		c.says("text done You said:|" + text)
		c.idle()
	}
	// The next is the first that is read, as after opening the view.
	c.v.Close()
	c = view(t, c.a, "")
	c.send("/rewind")
	c.send("three")
	c.wait("only that is left", func(_ *protocol.AgentStatus, steps []protocol.AgentStep, _ []protocol.AgentTask) bool {
		return slices.Equal(brief(steps), []string{"prompt done three", "text done You said:|three"})
	})
	c.idle()
	c.again()
	if c.before != "" {
		t.Errorf("there is more at %q", c.before)
	}
}
