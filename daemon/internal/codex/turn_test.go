package codex_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

func (c *client) task(ok func(protocol.AgentTask) bool) (protocol.AgentTask, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, t := range c.tasks {
		if ok(t) {
			return t, true
		}
	}
	return protocol.AgentTask{}, false
}

func (c *client) output(id string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.outputs[id], c.ended[id]
}

func (c *client) follow(id string) protocol.AgentOutput {
	c.t.Helper()
	out, started, perr := c.v.Follow(id)
	if perr != nil {
		c.t.Fatalf("follow %s: %v", id, perr)
	}
	started()
	return out
}

func TestAgents(t *testing.T) {
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	c.send("agents", false)
	c.says("Both are on their way.")
	until(t, "the session has two subagents", func() bool { return len(s.Info().Agents) == 2 })
	for _, a := range s.Info().Agents {
		if a.Title != "find calls" && a.Title != "check export" || !strings.HasPrefix(a.Name, strings.ReplaceAll(a.Title, " ", "-")+"-") || len(a.Name) != len(a.Title)+5 {
			t.Errorf("a subagent is %s", show(a))
		}
	}
	// One of them asks. The agent itself can be told something meanwhile.
	ask := c.ask(protocol.AskPermission)
	task, ok := c.task(func(k protocol.AgentTask) bool { return k.ID == ask.TaskID })
	if !ok || task.Title != "check export" || !ask.Here || ask.Choices[len(ask.Choices)-1].Reply {
		t.Fatalf("the ask is %s, of %s", show(ask), show(task))
	}
	until(t, "the task waits", func() bool {
		k, _ := c.task(func(k protocol.AgentTask) bool { return k.ID == ask.TaskID })
		return k.State == protocol.AgentWaiting
	})
	if step, ok := c.find(func(s protocol.AgentStep) bool { return s.Tool != nil && s.Tool.TaskID == ask.TaskID }); !ok || step.Tool.Type != protocol.ToolAgent || step.ID != task.StepID {
		t.Errorf("the step that started it is %s", show(step))
	}
	c.idleTurn()
	c.send("hello", false)
	c.says("You said:\nhello")

	// Its own conversation.
	child := view(t, c.a, ask.TaskID)
	until(t, "its steps are there", func() bool { return len(child.list()) >= 2 })
	if got := child.list(); got[0] != "tool done read Read(src/orders/part1.ts)" || got[1] != "tool waiting command Run(git log --oneline -3)" {
		t.Errorf("its steps are %q", got)
	}
	c.answer(protocol.AgentAnswerParams{AskID: ask.ID, Choice: "allow"})
	until(t, "it goes on", func() bool { return slices.Contains(child.list(), "tool done read Read(src/orders/part2.ts)") })
	until(t, "the task runs and counts", func() bool {
		k, _ := c.task(func(k protocol.AgentTask) bool { return k.ID == ask.TaskID })
		return k.State == protocol.AgentRunning && k.Tools > 2 && k.Tokens > 0
	})

	c.send("stop "+task.Name, false)
	until(t, "one is stopped", func() bool {
		k, _ := c.task(func(k protocol.AgentTask) bool { return k.ID == ask.TaskID })
		return k.State == protocol.AgentStopped
	})
	if n := len(s.Info().Agents); n != 1 {
		t.Errorf("%d subagents run", n)
	}
	if _, _, perr := c.a.Open(context.Background(), 9, "0123456789ab", 0, c.take); perr == nil || perr.Code != protocol.ErrNotFound {
		t.Errorf("a subagent that is not there gives %v", perr)
	}
}

func TestBackground(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil))
	c.send("background", false)
	c.says("The server runs.")
	c.idleTurn()
	runs := func(k protocol.AgentTask) bool { return k.Type == protocol.TaskCommand }
	task, ok := c.task(runs)
	if !ok || task.State != protocol.AgentRunning || task.Title != "pnpm dev" {
		t.Fatalf("the task is %s", show(task))
	}
	step, _ := c.find(func(s protocol.AgentStep) bool { return s.Tool != nil && s.Tool.TaskID == task.ID })
	if step.State != protocol.AgentDone || step.ID != task.StepID {
		t.Errorf("the step is %s", show(step))
	}
	want := []string{"prompt done background", "tool done command Run(pnpm dev)", "text done The server runs."}
	if got := c.list(); !slices.Equal(got, want) {
		t.Errorf("the steps are %q", got)
	}
	first := c.follow(task.ID).Text
	until(t, "there is more of it", func() bool {
		out, _ := c.output(task.ID)
		return strings.HasPrefix(first+out, "➜ Local: http://localhost:5173/") && strings.Contains(out, "part3.ts")
	})
	c.send("stop pnpm dev", false)
	until(t, "it has ended", func() bool { _, ended := c.output(task.ID); return ended })
	until(t, "the task says so", func() bool { k, _ := c.task(runs); return k.State == protocol.AgentStopped })
	c.idle()
	if out := c.follow(task.ID); !strings.Contains(out.Text, "part3.ts") || !out.Ended {
		t.Errorf("the output of what has ended is %s", show(out))
	}
	// It stays in its place, also for a view that is new.
	want = append(want, "prompt done stop pnpm dev", "text done I have stopped it.")
	want[1] = "tool stopped command Run(pnpm dev)"
	if got := c.list(); !slices.Equal(got, want) {
		t.Errorf("the steps are %q", got)
	}
	if got := view(t, c.a, "").list(); !slices.Equal(got, want) {
		t.Errorf("a new view has %q", got)
	}
}

func TestOutput(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil))
	c.send("twins", false)
	running := func(what string) (id string) {
		until(t, what+" runs", func() bool {
			s, ok := c.find(func(s protocol.AgentStep) bool {
				return s.State == protocol.AgentRunning && s.Tool != nil && s.Tool.What == what
			})
			id = s.ID
			return ok
		})
		return id
	}
	lint, build := running("pnpm lint"), running("pnpm build")
	a, b := c.follow(lint).Text, c.follow(build).Text
	until(t, "both have ended", func() bool { _, x := c.output(lint); _, y := c.output(build); return x && y })
	x, _ := c.output(lint)
	y, _ := c.output(build)
	if a+x != "lint 1\nlint 2\nlint 3\nlint 4\nlint 5\n" || b+y != "build 1\nbuild 2\nbuild 3\nbuild 4\nbuild 5\n" {
		t.Errorf("the outputs are %q and %q", a+x, b+y)
	}
	c.idle()

	// A long one is cut, and can be read.
	c.send("fail", false)
	c.says("There is a mistake")
	step, _ := c.find(func(s protocol.AgentStep) bool { return s.Tool != nil && s.Tool.What == "pnpm typecheck" })
	if step.State != protocol.AgentFailed || *step.Tool.ExitCode != 2 || step.Tool.Output.Lines != 401 || step.Tool.Output.More == "" {
		t.Fatalf("the step is %s", show(step))
	}
	all, perr := c.a.Read(context.Background(), step.Tool.Output.More)
	if perr != nil || !strings.HasSuffix(strings.TrimSpace(all.Text), "at line 400") || !strings.HasPrefix(all.Text, "\x1b[31m") {
		t.Errorf("all of it is %d bytes, %v", len(all.Text), perr)
	}
	if _, perr := c.a.Read(context.Background(), "i|somewhere|else|x|o|0"); perr == nil {
		t.Error("something of another conversation can be read")
	}
}

func TestSend(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil))
	c.send("run 20", false)
	until(t, "it runs", func() bool { return slices.Contains(c.list(), "tool running command Run(make all)") })
	// One waits, one is taken back, one is read at once.
	first, second := c.send("first", false), c.send("second", false)
	until(t, "both wait", func() bool { return slices.Equal(c.queue(), []string{first, second}) })
	if out, perr := c.a.TakeBack(second); perr != nil || out.Text != "second" {
		t.Errorf("taken back: %v, %v", out, perr)
	}
	c.send("now this", true)
	c.says("You said:\nnow this")
	c.says("You said:\nfirst")
	c.idle()
	got := c.list()
	at := func(line string) int { return slices.Index(got, line) }
	if at("prompt done now this") < 0 || at("prompt done now this") > at("prompt done first") || at("prompt done second") >= 0 {
		t.Errorf("the steps are\n%s", strings.Join(got, "\n"))
	}
	// The command went on in the background when the message was read.
	if k, ok := c.task(func(k protocol.AgentTask) bool { return k.Title == "make all" }); !ok {
		t.Error("the command is no task")
	} else if k.State != protocol.AgentRunning && k.State != protocol.AgentDone {
		t.Errorf("the command is %s", show(k))
	}

	// Files.
	dir := t.TempDir()
	picture, text := filepath.Join(dir, "a.png"), filepath.Join(dir, "a.txt")
	for _, path := range []string{picture, text} {
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, perr := c.a.Send(context.Background(), protocol.AgentSendParams{ID: agentview.NewID("m_"), Text: "look at these", Files: []string{picture, text}}); perr != nil {
		t.Fatal(perr)
	}
	c.says("You said:\nlook at these")
	if step, _ := c.find(func(s protocol.AgentStep) bool { return s.Kind == protocol.StepPrompt && s.Images == 1 }); step.Text == nil || step.Text.Text != "look at these\n"+text {
		t.Errorf("the prompt is %s", show(step))
	}
	c.idle()

	// What only the terminal can do.
	if _, perr := c.a.Send(context.Background(), protocol.AgentSendParams{ID: agentview.NewID("m_"), Text: "/model"}); perr == nil || !strings.Contains(perr.Message, "terminal") {
		t.Errorf("/model gives %v", perr)
	}
}

func (c *client) queue() (out []string) {
	for _, m := range c.now().Queue {
		out = append(out, m.ID)
	}
	return out
}

// writes waits until a text that is being written has come to some words.
func (c *client) writes(words string) {
	c.t.Helper()
	until(c.t, "it writes "+words, func() bool {
		_, ok := c.find(func(s protocol.AgentStep) bool {
			return s.Kind == protocol.StepText && s.State == protocol.AgentRunning && s.Text != nil && strings.Contains(s.Text.Text, words)
		})
		return ok && c.now().Now != nil && c.now().Now.Doing == protocol.DoingWrite
	})
}

func TestInterrupt(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil))
	c.send("slow", false)
	c.writes("something slow.")
	turn := c.now().Now.Turn
	if perr := c.a.Interrupt(context.Background(), turn); perr != nil {
		t.Fatal(perr)
	}
	c.idle()
	if perr := c.a.Interrupt(context.Background(), turn); perr == nil || perr.Code != protocol.ErrConflict {
		t.Errorf("ending it twice gives %v", perr)
	}
	step, ok := c.find(func(s protocol.AgentStep) bool { return s.Kind == protocol.StepText })
	if !ok || step.State != protocol.AgentStopped || !strings.HasPrefix(step.Text.Text, "This is line 1") {
		t.Errorf("what was written is %s", show(step))
	}
	// So does what is said when a message is read at once, and it stays there.
	c.send("slow 200", false)
	c.writes("something slow.")
	c.send("now this", true)
	c.says("You said:\nnow this")
	c.idle()
	want := []string{"prompt done slow", "text stopped This is line 1 of something slow.", "prompt done slow 200", "text stopped This is line 1 of something slow.", "prompt done now this", "text done You said:"}
	if got := c.list(); !slices.Equal(got, want) {
		t.Errorf("the steps are %q", got)
	}
	if got := view(t, c.a, "").list(); !slices.Equal(got, want) {
		t.Errorf("a new view has %q", got)
	}

	// A command goes on.
	c.send("run 30", false)
	until(t, "it runs", func() bool { return slices.Contains(c.list(), "tool running command Run(make all)") })
	if perr := c.a.Interrupt(context.Background(), c.now().Now.Turn); perr != nil {
		t.Fatal(perr)
	}
	until(t, "the command is a task", func() bool {
		k, ok := c.task(func(k protocol.AgentTask) bool { return k.Title == "make all" })
		return ok && k.State == protocol.AgentRunning
	})
}

func TestConversations(t *testing.T) {
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	c.send("history 300", false)
	c.says("That was long ago.")
	c.idle()

	// In pages, without a gap.
	fresh := view(t, c.a, "")
	steps := len(fresh.list())
	if steps != 60 || fresh.before == "" {
		t.Fatalf("%d steps, and before is %q", steps, fresh.before)
	}
	for before := fresh.before; before != ""; {
		more, perr := fresh.v.More(context.Background(), before, 200)
		if perr != nil {
			t.Fatal(perr)
		}
		fresh.mu.Lock()
		for _, s := range more.Steps {
			if _, twice := fresh.steps[s.ID]; twice {
				t.Fatalf("%s is there twice", s.ID)
			}
			fresh.steps[s.ID] = s
		}
		fresh.mu.Unlock()
		before = more.Before
	}
	got := fresh.list()
	// The stand-in puts the old ones behind the message that made them.
	if len(got) != 302 || got[1] != "prompt done Question 1" || got[300] != "text done Answer **150**." || got[301] != "text done That was long ago." {
		t.Errorf("there are %d steps, from %q to %q", len(got), got[:2], got[len(got)-2:])
	}

	old, place := c.now().Conversation, fresh.before
	c.send("/compact", false)
	until(t, "it is shorter", func() bool {
		s, ok := c.find(func(s protocol.AgentStep) bool {
			return s.Kind == protocol.StepCompaction && s.State == protocol.AgentDone
		})
		return ok && s.TokensBefore > s.TokensAfter && s.TokensAfter > 0
	})
	c.idle()

	// Another one, and back, in the terminal.
	s.Input([]byte("/new\r"))
	until(t, "there is another conversation", func() bool { return c.now().Conversation != old })
	until(t, "it is empty", func() bool { return len(c.list()) == 0 })
	c.send("hello", false)
	c.says("You said:\nhello")
	c.idle()
	// A place in the long one is behind the end of this one.
	if more, perr := fresh.v.More(context.Background(), place, 20); perr == nil || perr.Code != protocol.ErrNotFound {
		t.Errorf("a place that is not there has %d steps, %v", len(more.Steps), perr)
	}
	s.Input([]byte("/resume " + old + "\r"))
	until(t, "the old one is back", func() bool { return c.now().Conversation == old })
	c.says("That was long ago.")
	c.send("here again", false)
	c.says("You said:\nhere again")
}

// A session can be started with a conversation.
func TestResume(t *testing.T) {
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	c.send("hello", false)
	c.says("You said:\nhello")
	c.idle()
	old := c.now().Conversation
	if perr := d.sessions.Close(s.Info().ID); perr != nil {
		t.Fatal(perr)
	}
	c = d.open(d.launch(nil, "resume", old))
	c.says("You said:\nhello")
	c.send("once more", false)
	c.says("You said:\nonce more")
}

func TestLimit(t *testing.T) {
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	c.send("limit", false)
	until(t, "the session says so", func() bool { return s.Info().Limited })
	until(t, "a step says why", func() bool {
		step, ok := c.find(func(s protocol.AgentStep) bool { return s.Kind == protocol.StepError })
		return ok && strings.Contains(step.Text.Text, "usage limit")
	})
	c.idle()
	c.send("hello", false)
	c.says("You said:")
	if s.Info().Limited {
		t.Error("the session is still at its limit")
	}
	// The failure stays where it was, for a new view too.
	want := []string{"prompt done limit", "error failed You’ve hit your usage limit. Try again later.", "prompt done hello", "text done You said:"}
	if got := view(t, c.a, "").list(); !slices.Equal(got, want) {
		t.Errorf("the steps are %q", got)
	}
}

func TestSettings(t *testing.T) {
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	// Before the first message, when Codex does not tell of a change.
	if perr := c.a.SetModel(context.Background(), "gpt-6.3-astra", "high"); perr != nil {
		t.Fatal(perr)
	}
	is := func(model, effort string, mode protocol.AgentMode) func() bool {
		return func() bool {
			st := c.now()
			return st.Model == model && st.Effort == effort && (mode == "" || st.Mode != nil && *st.Mode == mode)
		}
	}
	until(t, "the model is another", is("gpt-6.3-astra", "high", ""))
	c.send("hello", false)
	c.says("You said:")
	for _, mode := range c.now().Modes {
		if perr := c.a.SetMode(context.Background(), mode); perr != nil {
			t.Fatalf("%s: %v", mode, perr)
		}
		until(t, "the mode is "+string(mode), is("gpt-6.3-astra", "high", mode))
	}
	if perr := c.a.SetMode(context.Background(), protocol.ModeSandbox); perr != nil {
		t.Fatal(perr)
	}
	until(t, "the mode is back", is("gpt-6.3-astra", "high", protocol.ModeSandbox))
	if perr := c.a.SetMode(context.Background(), protocol.ModeAll); perr == nil {
		t.Error("everything can be allowed from here")
	}
	for _, wrong := range [][2]string{{"nonsense", ""}, {"gpt-6-luna", "nonsense"}} {
		if perr := c.a.SetModel(context.Background(), wrong[0], wrong[1]); perr == nil {
			t.Errorf("%q is taken", wrong)
		}
	}
	until(t, "the session has the model", func() bool { return s.Info().Model == "gpt-6.3-astra" })

	list, perr := c.a.Commands(context.Background())
	if perr != nil || !slices.ContainsFunc(list, func(o protocol.AgentCommand) bool { return o.Name == "compact" }) || !slices.ContainsFunc(list, func(o protocol.AgentCommand) bool { return o.Name == "tidy" }) {
		t.Errorf("the commands are %s, %v", show(list), perr)
	}
	c.idle()
	c.send("/tidy the drawer", false)
	c.says("You said:\n$tidy the drawer")
	c.idle()
	c.send("/review", false)
	until(t, "it is reviewed", func() bool { return slices.Contains(c.list(), "notice done There is nothing wrong with it.") })
}

func TestTools(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil))
	c.send("tools", false)
	c.says("All of them work.")
	want := []string{
		"prompt done tools", "tool done search Search(refund( in src)", "tool done web Web search(partial refund API)",
		"tool done mcp sentry(search_issues(refund))", "text done All of them work.",
	}
	if got := c.list(); !slices.Equal(got, want) {
		t.Errorf("the steps are\n%s", strings.Join(got, "\n"))
	}
	if step, ok := c.find(func(s protocol.AgentStep) bool { return s.Title == "Brand new thing" }); !ok || !step.Quiet {
		t.Errorf("what nobody knows is %s", show(step))
	}
	c.idle()
	c.send("wait", false)
	until(t, "it waits", func() bool { return len(c.a.Session().Info().Agents) == 1 })
	c.says("That is how it is.")
	c.idle()
	c.send("long 12", false)
	until(t, "the text is cut", func() bool {
		s, ok := c.find(func(s protocol.AgentStep) bool { return s.Text != nil && s.Text.More != "" })
		if !ok {
			return false
		}
		all, perr := c.a.Read(context.Background(), s.Text.More)
		return perr == nil && strings.Contains(all.Text, "Line 12.") && len(all.Text) > agentview.MaxSaid
	})
}
