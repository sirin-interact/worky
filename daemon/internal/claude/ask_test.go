package claude_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/claudetest"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/session"
)

// asked waits for a number of asks.
func (c *client) asked(n int) (asks []protocol.AgentAsk) {
	c.t.Helper()
	c.wait("it asks", func(st *protocol.AgentStatus, _ []protocol.AgentStep, _ []protocol.AgentTask) bool {
		asks = st.Asks
		return len(asks) == n
	})
	return asks
}

func (c *client) answer(p protocol.AgentAnswerParams) {
	c.t.Helper()
	if perr := c.a.Answer(context.Background(), p); perr != nil {
		c.t.Fatalf("answer: %v", perr)
	}
}

func (c *client) refused(p protocol.AgentAnswerParams, code protocol.ErrorCode) {
	c.t.Helper()
	if perr := c.a.Answer(context.Background(), p); perr == nil || perr.Code != code {
		c.t.Errorf("answer %+v: %v, want %s", p, perr, code)
	}
}

// screen waits until the terminal shows a text.
func screen(t *testing.T, s *session.Session, text string) {
	t.Helper()
	look := s.Look()
	until(t, "the terminal shows "+text, func() bool {
		now := look.Screen()
		for y := range now.Rows {
			if strings.Contains(now.Text(y), text) {
				return true
			}
		}
		return false
	})
}

func TestPermission(t *testing.T) {
	d := start(t)
	leave := d.hub.Subscribe()
	defer leave()
	s := d.launch(nil)
	c := d.open(s)

	c.send("ask")
	ask := c.asked(1)[0]
	if ask.Kind != protocol.AskPermission || !ask.Here || ask.Tool == nil || ask.Tool.What != "pnpm test auth" || ask.Text.Text != "Run the login tests" {
		t.Fatalf("it asks %+v", ask)
	}
	want := []protocol.AgentChoice{
		{ID: "allow", Decision: protocol.Allow},
		{ID: "allow-1", Decision: protocol.Allow, Rule: "pnpm test *", Scope: protocol.ScopeProject},
		{ID: "allow-2", Decision: protocol.Allow, Mode: protocol.ModeEdits},
		{ID: "deny", Decision: protocol.Deny, Reply: true},
	}
	if !slices.Equal(ask.Choices, want) {
		t.Errorf("the choices are %+v", ask.Choices)
	}
	c.says("tool waiting Bash pnpm test auth")
	if st, steps, _ := c.now(); st.Now == nil || st.Now.Doing != protocol.DoingAsk || steps[len(steps)-1].ID != ask.StepID {
		t.Errorf("now is %+v", st.Now)
	}
	if got := s.Info().State; got == nil || *got != protocol.StateWaiting {
		t.Errorf("the session is %v", got)
	}
	// Nothing goes to the terminal while it asks there as well.
	screen(t, s, "1. Yes")
	if _, perr := c.trySend(protocol.AgentSendParams{Text: "1"}); perr == nil || perr.Code != protocol.ErrBusy {
		t.Errorf("a message at a dialog: %v", perr)
	}
	if perr := c.a.Interrupt(context.Background(), c.status.Now.Turn); perr == nil || perr.Code != protocol.ErrBusy {
		t.Errorf("Escape at a dialog: %v", perr)
	}
	c.refused(protocol.AgentAnswerParams{AskID: ask.ID, Choice: "allow-9"}, protocol.ErrInvalidRequest)
	c.refused(protocol.AgentAnswerParams{AskID: ask.ID, Choice: "allow", Text: "but"}, protocol.ErrInvalidRequest)
	c.refused(protocol.AgentAnswerParams{AskID: "q_other", Choice: "allow"}, protocol.ErrConflict)
	yes := protocol.AgentAnswerParams{AskID: ask.ID, Choice: "allow-2"}
	c.answer(yes)
	c.answer(yes) // the answer to the first was lost
	c.refused(protocol.AgentAnswerParams{AskID: ask.ID, Choice: "deny"}, protocol.ErrConflict)
	c.says("tool done Bash pnpm test auth =0")
	c.says("text done Done.")
	c.idle()
	c.wait("the mode has changed", func(st *protocol.AgentStatus, _ []protocol.AgentStep, _ []protocol.AgentTask) bool {
		return st.Mode != nil && *st.Mode == protocol.ModeEdits
	})

	// No, with a word: the agent goes on. And without: it stops.
	c.send("ask")
	c.answer(protocol.AgentAnswerParams{AskID: c.asked(1)[0].ID, Choice: "deny", Text: "Use the other one."})
	c.says("tool refused Bash pnpm test auth")
	c.idle()
	// Claude is told who says that, and the user sees only what they said.
	if raw := d.record(s); !strings.Contains(raw, `"The user doesn't want to proceed with this tool use.`) || !strings.Contains(raw, `the user said:\nUse the other one."`) {
		t.Error("Claude does not know that the user refused")
	}
	c.wait("the refusal has their words", func(_ *protocol.AgentStatus, steps []protocol.AgentStep, _ []protocol.AgentTask) bool {
		return slices.ContainsFunc(steps, func(s protocol.AgentStep) bool {
			return s.State == protocol.AgentRefused && s.Tool.Output != nil && s.Tool.Output.Text == "Use the other one."
		})
	})
	c.send("ask")
	c.answer(protocol.AgentAnswerParams{AskID: c.asked(1)[0].ID, Choice: "deny"})
	c.idle()
	c.says("notice stopped Request interrupted by user")

	// In the terminal, first with a yes and then with Escape. The call of the
	// hook stays open after a yes.
	for _, key := range []string{"1", "\x1b"} {
		c.send("ask")
		ask := c.asked(1)[0]
		screen(t, s, "1. Yes")
		s.Typed([]byte(key))
		s.Input([]byte(key))
		c.asked(0)
		c.refused(protocol.AgentAnswerParams{AskID: ask.ID, Choice: "allow"}, protocol.ErrConflict)
		c.idle()
	}
	c.again()
}

func TestQuestion(t *testing.T) {
	d := start(t)
	defer d.hub.Subscribe()()
	s := d.launch(nil)
	c := d.open(s)
	c.send("question")
	ask := c.asked(1)[0]
	if ask.Kind != protocol.AskQuestion || !ask.Here || len(ask.Questions) != 2 || !ask.Questions[1].Many || ask.Questions[0].Options[1].Label != "On the day of the order" {
		t.Fatalf("it asks %+v", ask)
	}
	for _, wrong := range [][]protocol.AgentAnswer{
		nil, {{QuestionID: "1", Options: []string{"1"}}}, {{QuestionID: "1", Options: []string{"1", "2"}}, {QuestionID: "2", Options: []string{"1"}}},
		{{QuestionID: "1", Options: []string{"3"}}, {QuestionID: "2", Options: []string{"1"}}}, {{QuestionID: "1"}, {QuestionID: "2", Options: []string{"1"}}},
	} {
		c.refused(protocol.AgentAnswerParams{AskID: ask.ID, Answers: wrong}, protocol.ErrInvalidRequest)
	}
	c.answer(protocol.AgentAnswerParams{AskID: ask.ID, Answers: []protocol.AgentAnswer{
		{QuestionID: "1", Text: "정산 뒤에"}, {QuestionID: "2", Options: []string{"1", "2"}},
	}})
	c.says("text done Then I will do it that way.")
	c.idle()
	_, steps, _ := c.now()
	i := slices.IndexFunc(steps, func(s protocol.AgentStep) bool { return s.Tool != nil })
	if out := steps[i].Tool.Output; out == nil || !strings.Contains(out.Text, "→ 정산 뒤에") || !strings.Contains(out.Text, "→ The buyer, The shop") {
		t.Errorf("the answer is %+v", out)
	}

	// One that is told by no hook is shown, and only the terminal answers it.
	c.send("mute")
	ask = c.asked(1)[0]
	if ask.Kind != protocol.AskQuestion || ask.Here || len(ask.Questions) != 2 {
		t.Errorf("it asks %+v", ask)
	}
	c.refused(protocol.AgentAnswerParams{AskID: ask.ID, Answers: []protocol.AgentAnswer{{QuestionID: "1", Options: []string{"1"}}, {QuestionID: "2", Options: []string{"1"}}}}, protocol.ErrConflict)
	s.Typed([]byte("1"))
	s.Input([]byte("1"))
	c.asked(0)
	c.idle()
}

func TestPlan(t *testing.T) {
	d := start(t)
	defer d.hub.Subscribe()()
	c := d.open(d.launch(nil))
	c.send("plan")
	ask := c.asked(1)[0]
	var got []protocol.AgentMode
	for _, choice := range ask.Choices {
		got = append(got, choice.Mode)
	}
	if ask.Kind != protocol.AskPlan || !strings.HasPrefix(ask.Text.Text, "# Refunds\n") || !slices.Equal(got, []protocol.AgentMode{protocol.ModeAsk, protocol.ModeEdits, ""}) {
		t.Fatalf("it asks %+v", ask)
	}
	c.answer(protocol.AgentAnswerParams{AskID: ask.ID, Choice: ask.Choices[1].ID})
	c.says("text done I will begin.")
	c.wait("the mode has changed", func(st *protocol.AgentStatus, _ []protocol.AgentStep, _ []protocol.AgentTask) bool {
		return *st.Mode == protocol.ModeEdits
	})
}

// Without a client that can answer, the terminal has to ask, also about what a
// subagent wants.
func TestHandBack(t *testing.T) {
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	c.send("ask")
	if ask := c.asked(1)[0]; ask.Here {
		t.Errorf("nobody can answer, and it says %+v", ask)
	}
	screen(t, s, "1. Yes")
	s.Input([]byte("1"))
	c.asked(0)
	c.idle()

	leave, other := d.hub.Subscribe(), d.hub.Subscribe()
	c.send("agents")
	ask := c.asked(1)[0]
	if !ask.Here || ask.TaskID == "" {
		t.Fatalf("it asks %+v", ask)
	}
	c.idle()
	leave()
	time.Sleep(50 * time.Millisecond)
	if now := c.asked(1)[0]; !now.Here {
		t.Error("handed back although a client is left")
	}
	other()
	c.wait("the ask is handed back", func(st *protocol.AgentStatus, _ []protocol.AgentStep, _ []protocol.AgentTask) bool {
		return len(st.Asks) == 1 && !st.Asks[0].Here
	})
	screen(t, s, "1. Yes")
	c.refused(protocol.AgentAnswerParams{AskID: ask.ID, Choice: "allow"}, protocol.ErrConflict)
	s.Input([]byte("1"))
	c.asked(0)

	// By name, and for all.
	defer d.hub.Subscribe()()
	c.idle()
	c.send("ask")
	ask = c.asked(1)[0]
	if perr := c.a.HandBack(ask.ID); perr != nil {
		t.Fatal(perr)
	}
	c.wait("the ask is handed back", func(st *protocol.AgentStatus, _ []protocol.AgentStep, _ []protocol.AgentTask) bool {
		return len(st.Asks) == 1 && !st.Asks[0].Here
	})
	if perr := c.a.HandBack("q_gone"); perr == nil || perr.Code != protocol.ErrNotFound {
		t.Errorf("handing back nothing: %v", perr)
	}
}

// A menu that the user has opened takes keys for choices. None may come from
// here.
func TestMenu(t *testing.T) {
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	c.send("/menu")
	screen(t, s, "1. Keep everything")
	if _, perr := c.trySend(protocol.AgentSendParams{Text: "1"}); perr == nil || perr.Code != protocol.ErrBusy {
		t.Errorf("a message at a menu: %v", perr)
	}
	if _, perr := c.trySend(protocol.AgentSendParams{Text: "2", Clear: true}); perr == nil || perr.Code != protocol.ErrBusy {
		t.Errorf("a message at a menu, with clear: %v", perr)
	}
	s.Typed([]byte("x")) // so that there seems to be a draft
	if _, perr := c.trySend(protocol.AgentSendParams{Text: "2", Clear: true}); perr == nil || perr.Code != protocol.ErrBusy {
		t.Errorf("clearing at a menu: %v", perr)
	}
	if _, err := os.Stat(filepath.Join(d.home, claudetest.ChosenFile)); err == nil {
		t.Fatal("a key has chosen something")
	}
	s.Input([]byte("\x1b"))
	until(t, "the message goes through", func() bool {
		_, perr := c.trySend(protocol.AgentSendParams{Text: "hello there"})
		return perr == nil
	})
	c.says("text done You said:|hello there")
	if _, err := os.Stat(filepath.Join(d.home, claudetest.ChosenFile)); err != nil {
		t.Log("the menu was closed with Escape")
	}
}

// Before the user trusts the directory there is only that question. It is passed
// on, no key goes to it but for an answer, and it is over wherever that is given.
func TestTrust(t *testing.T) {
	d := start(t)
	// The folder can have another name for Claude, as behind a link.
	isWork := func(path string) bool {
		is, err := os.Stat(path)
		work, werr := os.Stat(d.work)
		return err == nil && werr == nil && os.SameFile(is, work)
	}
	begin := func() (*session.Session, *client, protocol.AgentAsk) {
		s := d.launch(map[string]string{claudetest.EnvTrust: "1"})
		c := d.open(s)
		ask := c.asked(1)[0]
		if ask.Kind != protocol.AskTrust || !ask.Here || ask.Text == nil || !isWork(ask.Text.Text) || len(ask.Choices) != 2 || ask.Choices[0].Rule != ask.Text.Text {
			t.Fatalf("it asks %+v", ask)
		}
		return s, c, ask
	}
	s, c, ask := begin()
	if _, perr := c.a.Send(context.Background(), protocol.AgentSendParams{ID: "message-x", Text: "2"}); perr == nil || perr.Code != protocol.ErrInvalidRequest {
		t.Errorf("a message before that: %v", perr)
	}
	if perr := c.a.Answer(context.Background(), protocol.AgentAnswerParams{AskID: ask.ID, Choice: "nonsense"}); perr == nil {
		t.Error("an answer that is none is taken")
	}
	until(t, "the session waits", func() bool { state := s.Info().State; return state != nil && *state == protocol.StateWaiting })
	time.Sleep(300 * time.Millisecond)
	screen(t, s, "❯ No, exit") // nobody has answered by itself
	c.answer(protocol.AgentAnswerParams{AskID: ask.ID, Choice: "trust"})
	c.asked(0)
	until(t, "Claude is there", s.Heard)
	c.send("hello")
	c.says("text done You said:|hello")

	// In the terminal.
	s, c, _ = begin()
	s.Input([]byte("\x1b[B\r"))
	c.asked(0)
	c.send("hello")
	c.says("text done You said:|hello")

	// With a no Claude ends.
	s, c, ask = begin()
	c.answer(protocol.AgentAnswerParams{AskID: ask.ID, Choice: "leave"})
	until(t, "the session has ended", func() bool { return s.Info().Status == protocol.StatusExited })
	c.asked(0)
	if perr := c.a.Answer(context.Background(), protocol.AgentAnswerParams{AskID: ask.ID, Choice: "trust"}); perr == nil {
		t.Error("it is answered twice")
	}
}

// Something else that Claude asks first is for the terminal alone.
func TestAsksSomethingElseFirst(t *testing.T) {
	d := start(t)
	s := d.launch(map[string]string{claudetest.EnvTrust: "Use this server?"})
	screen(t, s, "Use this server?")
	time.Sleep(500 * time.Millisecond)
	if info := s.Info(); info.Readable || !info.Opening {
		t.Fatalf("readable %v, opening %v", info.Readable, info.Opening)
	}
	s.Input([]byte("\x1b[B\r"))
	c := d.open(s)
	c.send("hello")
	c.says("text done You said:|hello")
}

// In the terminal a no to a subagent ends only that one call, and nothing but the
// subagent's own conversation tells of it. A yes is told when the tool is through.
// Neither may keep the user from the rest meanwhile.
func TestAnsweredForSubagent(t *testing.T) {
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	leave := d.hub.Subscribe()
	c.send("agents")
	c.asked(1)
	c.idle()
	leave()
	screen(t, s, "1. Yes")
	if _, perr := c.trySend(protocol.AgentSendParams{Text: "hello"}); perr == nil || perr.Code != protocol.ErrBusy {
		t.Errorf("a message at the question of a subagent: %v", perr)
	}
	s.Input([]byte("\x1b"))
	c.asked(0)
	c.wait("both go on", func(_ *protocol.AgentStatus, _ []protocol.AgentStep, tasks []protocol.AgentTask) bool {
		return len(tasks) == 2 && tasks[0].State == protocol.AgentRunning && tasks[1].State == protocol.AgentRunning
	})
	c.send("hello")
	c.says("text done You said:|hello")
	c.idle()

	c = d.open(d.launch(nil))
	leave = d.hub.Subscribe()
	c.send("agents 150")
	c.asked(1)
	c.idle()
	leave()
	s = c.a.Session()
	screen(t, s, "1. Yes")
	s.Input([]byte("1"))
	until(t, "a message goes through", func() bool {
		_, perr := c.trySend(protocol.AgentSendParams{Text: "hello"})
		return perr == nil
	})
	c.says("text done You said:|hello")
	c.asked(1) // which nothing has told about yet
}

// A hook of the user's can change the input of a call before Claude asks about
// it. Then nothing says which call that is.
func TestRewritten(t *testing.T) {
	d := start(t)
	defer d.hub.Subscribe()()
	s := d.launch(nil)
	c := d.open(s)
	c.send("rewritten")
	for n := 3; n > 0; n-- {
		asks := c.asked(n)
		if !asks[0].Here || !strings.HasPrefix(asks[0].Tool.What, "brief git show ") {
			t.Fatalf("it asks %+v", asks[0])
		}
		// The last one first, so that they are not in the order of the calls.
		c.answer(protocol.AgentAnswerParams{AskID: asks[n-1].ID, Choice: "allow"})
		c.wait("the command is through", func(_ *protocol.AgentStatus, steps []protocol.AgentStep, _ []protocol.AgentTask) bool {
			done := 0
			for _, line := range brief(steps) {
				if strings.HasPrefix(line, "tool done Bash git show ") {
					done++
				}
			}
			return done == 4-n
		})
		if left := c.a.Asks(); len(left) != n-1 {
			t.Fatalf("%d are asked after one of %d was answered", len(left), n)
		}
	}
	c.says("text done I have seen all of them.")
	c.idle()

	// And in the terminal, one after the other.
	c.send("rewritten")
	c.asked(3)
	if perr := c.a.HandBack(""); perr != nil {
		t.Fatal(perr)
	}
	for n := 3; n > 0; n-- {
		c.asked(n)
		screen(t, s, "1. Yes")
		s.Input([]byte("1"))
	}
	c.asked(0)
	c.idle()
}

// A question that comes later than expected is not asked twice.
func TestQuestionAfterSlowHook(t *testing.T) {
	d := start(t)
	defer d.hub.Subscribe()()
	c := d.open(d.launch(nil))
	c.send("question late")
	c.wait("it can be answered", func(st *protocol.AgentStatus, _ []protocol.AgentStep, _ []protocol.AgentTask) bool {
		return slices.ContainsFunc(st.Asks, func(ask protocol.AgentAsk) bool { return ask.Here })
	})
	ask := c.asked(1)[0]
	c.answer(protocol.AgentAnswerParams{AskID: ask.ID, Answers: []protocol.AgentAnswer{
		{QuestionID: "1", Options: []string{"1"}}, {QuestionID: "2", Options: []string{"1"}},
	}})
	c.asked(0)
	c.says("text done Then I will do it that way.")
	c.idle()
}
