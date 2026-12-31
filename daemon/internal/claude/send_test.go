package claude_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/claudetest"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

func queueOf(st *protocol.AgentStatus) (out []string) {
	for _, m := range st.Queue {
		line := m.Text
		if m.Fixed {
			line += " (fixed)"
		}
		out = append(out, line)
	}
	return out
}

func (c *client) queued(want ...string) {
	c.t.Helper()
	c.wait("the queue is "+strings.Join(want, ", "), func(st *protocol.AgentStatus, _ []protocol.AgentStep, _ []protocol.AgentTask) bool {
		return slices.Equal(queueOf(st), want)
	})
}

func TestQueue(t *testing.T) {
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	c.send("slow 60")
	turn := c.working()
	c.says("text running This is line 1 of")
	first := protocol.AgentSendParams{ID: "first-message", Text: "one"}
	for range 2 { // the second time because the answer was lost
		if queued, perr := c.trySend(first); perr != nil || !queued {
			t.Fatalf("queued %v, %v", queued, perr)
		}
	}
	if _, perr := c.trySend(protocol.AgentSendParams{ID: "first-message", Text: "another"}); perr == nil || perr.Code != protocol.ErrConflict {
		t.Errorf("the same id for another message: %v", perr)
	}
	for _, text := range []string{"two", "three"} {
		if queued, perr := c.trySend(protocol.AgentSendParams{ID: "message-" + text, Text: text}); perr != nil || !queued {
			t.Fatalf("queued %v, %v", queued, perr)
		}
	}
	c.queued("one", "two", "three")
	if out, perr := c.a.TakeBack("message-two"); perr != nil || out.Text != "two" || out.Files == nil {
		t.Errorf("taking back: %+v, %v", out, perr)
	}
	c.queued("one", "three")
	if _, perr := c.a.TakeBack("message-two"); perr == nil || perr.Code != protocol.ErrNotFound {
		t.Errorf("taking back again: %v", perr)
	}
	if perr := c.a.Interrupt(context.Background(), "t_other"); perr == nil || perr.Code != protocol.ErrConflict {
		t.Errorf("ending another turn: %v", perr)
	}
	if perr := c.a.Interrupt(context.Background(), turn); perr != nil {
		t.Fatalf("ending the turn: %v", perr)
	}
	c.says("text done You said:|one")
	c.says("text done You said:|three")
	c.queued()
	c.idle()
	if _, perr := c.a.TakeBack("first-message"); perr == nil || perr.Code != protocol.ErrConflict {
		t.Errorf("taking back what was sent: %v", perr)
	}
	_, steps, _ := c.now()
	var said []string
	for _, line := range brief(steps) {
		if strings.HasPrefix(line, "prompt") {
			said = append(said, line)
		}
	}
	if want := []string{"prompt done slow 60", "prompt done one", "prompt done three"}; !slices.Equal(said, want) {
		t.Errorf("Claude was told %q", said)
	}
	c.again()
}

// The guide that Worky puts in front of a request is for Claude alone, whether
// the request begins a turn or waits for one.
func TestGuide(t *testing.T) {
	const guide = "요청 범위만 직접 처리하세요. 짧게 하세요.\n\n요청\n"
	d := start(t)
	c := d.open(d.launch(nil))
	c.send(guide + "slow 40")
	c.working()
	if _, perr := c.trySend(protocol.AgentSendParams{Text: guide + "둘째", Now: true}); perr != nil {
		t.Fatal(perr)
	}
	c.wait("both are there", func(_ *protocol.AgentStatus, steps []protocol.AgentStep, _ []protocol.AgentTask) bool {
		lines := brief(steps)
		return slices.Contains(lines, "prompt done slow 40") && slices.Contains(lines, "prompt done 둘째")
	})
	c.idle()
	c.queued()
	c.again()
}

// Claude Code tells of the text that it was writing after it has told that it was
// stopped, which is no new turn.
func TestStopWriting(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil))
	for i := range 3 {
		c.send("slow 60")
		turn := c.working()
		c.wait("it writes", func(_ *protocol.AgentStatus, steps []protocol.AgentStep, _ []protocol.AgentTask) bool {
			return slices.ContainsFunc(steps, func(s protocol.AgentStep) bool {
				return s.State == protocol.AgentRunning && s.Text != nil && strings.Contains(s.Text.Text, "line 3 ")
			})
		})
		if perr := c.a.Interrupt(context.Background(), turn); perr != nil {
			t.Fatal(perr)
		}
		c.idle()
		for range 40 {
			time.Sleep(20 * time.Millisecond)
			if _, works := c.a.Working(); works {
				t.Fatal("it works again")
			}
		}
		_, steps, _ := c.now()
		if got := brief(steps); len(got) != 3*(i+1) || !strings.HasPrefix(got[len(got)-1], "notice stopped") {
			t.Fatalf("the view has %q", got)
		}
	}
	c.send("hello")
	c.says("text done You said:|hello")
	c.idle()
	c.again()
}

func TestSendNow(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil))
	c.send("run 25")
	c.says("tool running Bash make all")
	if queued, perr := c.trySend(protocol.AgentSendParams{ID: "for-now-1", Text: "hurry up", Now: true}); perr != nil || queued {
		t.Fatalf("queued %v, %v", queued, perr)
	}
	c.queued("hurry up (fixed)")
	if st, _, _ := c.now(); st.Queue[0].ID != "for-now-1" {
		t.Errorf("it waits as %+v", st.Queue)
	}
	if _, perr := c.a.TakeBack("for-now-1"); perr == nil || perr.Code != protocol.ErrConflict {
		t.Errorf("taking back what Claude has: %v", perr)
	}
	c.says("prompt done hurry up")
	c.queued()
	c.idle()

	// While Claude waits for a subagent, that goes on in the background.
	c.send("wait")
	c.wait("the subagent runs", func(_ *protocol.AgentStatus, _ []protocol.AgentStep, tasks []protocol.AgentTask) bool {
		return len(tasks) == 1 && tasks[0].State == protocol.AgentRunning && tasks[0].Tools > 0
	})
	if _, perr := c.trySend(protocol.AgentSendParams{ID: "for-now-2", Text: "listen", Now: true}); perr != nil {
		t.Fatal(perr)
	}
	c.says("prompt done listen")
	c.wait("the turn is over and the subagent runs", func(st *protocol.AgentStatus, _ []protocol.AgentStep, tasks []protocol.AgentTask) bool {
		return st.Now != nil && st.Now.Doing == protocol.DoingAgents && tasks[0].State == protocol.AgentRunning
	})
	// And ending the turn works as well.
	c.send("wait")
	turn := c.working()
	c.wait("the subagent runs", func(_ *protocol.AgentStatus, _ []protocol.AgentStep, tasks []protocol.AgentTask) bool {
		return len(tasks) == 2 && tasks[1].Tools > 0
	})
	if perr := c.a.Interrupt(context.Background(), turn); perr != nil {
		t.Fatal(perr)
	}
	c.says("tool stopped Explore Check the totals")
	c.wait("the second subagent has stopped", func(_ *protocol.AgentStatus, _ []protocol.AgentStep, tasks []protocol.AgentTask) bool {
		return tasks[1].State == protocol.AgentStopped
	})
}

func TestTexts(t *testing.T) {
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	long := strings.TrimSpace(strings.Repeat("아주 긴 줄입니다. ", 120))
	// More lines than the terminal has.
	var tall strings.Builder
	for i := range 150 {
		fmt.Fprintf(&tall, "line %d of a tall message\n", i)
	}
	for _, text := range []string{
		"다음 줄은 모두 시험입니다.\n둘째 줄\n\n넷째 줄: \"네\"라고만 답하세요. 🙂",
		"one\r\ntwo\ttabbed \x1b[31mnot red\x1b[201~\r1",
		long,
		strings.TrimSpace(strings.Repeat("line of a long message\n", 60)),
		strings.TrimSpace(tall.String()),
		"👩‍💻 ✅ ok",
		// A name as a Mac has it, longer than a line.
		"봐 줘: @/tmp/" + strings.Repeat("\u1112\u1161\u11ab\u1100\u1173\u11af", 40) + ".pdf",
		"-1",
		"1",
	} {
		c.send(text)
		c.idle()
		var got string
		want := strings.NewReplacer("\r\n", "\n", "\r", "\n", "\t", "    ", "\x1b", "").Replace(text)
		c.wait("the prompt is there", func(_ *protocol.AgentStatus, steps []protocol.AgentStep, _ []protocol.AgentTask) bool {
			for _, s := range steps {
				if s.Kind == protocol.StepPrompt {
					got = s.Text.Text
				}
			}
			return got == want
		})
	}
	// A very long one goes as a paste, and says so to Claude, not to the user.
	huge := strings.TrimSpace(strings.Repeat("0123456789 0123456789\n", 2000))
	c.send(huge)
	c.wait("the prompt is there", func(_ *protocol.AgentStatus, steps []protocol.AgentStep, _ []protocol.AgentTask) bool {
		last := protocol.AgentStep{}
		for _, s := range steps {
			if s.Kind == protocol.StepPrompt {
				last = s
			}
		}
		return last.Text != nil && last.Text.Lines == 2000 && last.Text.More != "" && !strings.Contains(last.Text.Text, "pasted_content")
	})
	if perr := c.a.Interrupt(context.Background(), c.working()); perr != nil {
		t.Fatal(perr)
	}
	c.idle()
	for what, p := range map[string]protocol.AgentSendParams{
		"nothing": {Text: " \n"}, "a short id": {ID: "x", Text: "x"}, "too much": {Text: strings.Repeat("x", protocol.MaxAgentMessage+1)},
	} {
		if _, perr := c.trySend(p); perr == nil || perr.Code != protocol.ErrInvalidRequest {
			t.Errorf("sending %s: %v", what, perr)
		}
	}
}

func TestFiles(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil))
	dir := c.a.Files()
	picture, text := filepath.Join(dir, "a.png"), filepath.Join(dir, "my notes.txt")
	for _, path := range []string{picture, text} {
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, perr := c.trySend(protocol.AgentSendParams{Text: "see", Files: []string{picture, text}}); perr != nil {
		t.Fatal(perr)
	}
	c.wait("the prompt is there", func(_ *protocol.AgentStatus, steps []protocol.AgentStep, _ []protocol.AgentTask) bool {
		return len(steps) > 0 && steps[0].Images == 1 && strings.Contains(steps[0].Text.Text, `see @"`+text+`"`)
	})
	if _, perr := c.trySend(protocol.AgentSendParams{Text: "see", Files: []string{filepath.Join(dir, "gone.png")}}); perr == nil || perr.Code != protocol.ErrNotFound {
		t.Errorf("a file that is not there: %v", perr)
	}
}

// What the user has typed in the terminal must not become part of a message.
func TestDraft(t *testing.T) {
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	typed := func(keys string) {
		s.Typed([]byte(keys))
		s.Input([]byte(keys))
	}
	typed("half a sentence")
	screen(t, s, "half a sentence")
	c.wait("there is a draft", func(st *protocol.AgentStatus, _ []protocol.AgentStep, _ []protocol.AgentTask) bool { return st.Draft })
	if _, perr := c.trySend(protocol.AgentSendParams{Text: "hello"}); perr == nil || perr.Code != protocol.ErrConflict {
		t.Errorf("beside a draft: %v", perr)
	}
	if _, perr := c.trySend(protocol.AgentSendParams{Text: "hello", Clear: true}); perr != nil {
		t.Fatal(perr)
	}
	c.says("text done You said:|hello")
	c.idle()
	if st, steps, _ := c.now(); st.Draft || brief(steps)[0] != "prompt done hello" {
		t.Errorf("draft %v, and %q", st.Draft, brief(steps))
	}

	// The keys say that there is one, and the screen that there is not.
	s.Typed([]byte("x"))
	c.wait("there seems to be a draft", func(st *protocol.AgentStatus, _ []protocol.AgentStep, _ []protocol.AgentTask) bool { return st.Draft })
	c.send("again")
	c.says("text done You said:|again")
	c.idle()

	// And the keys do not know of one that is there.
	s.Input([]byte("unseen"))
	screen(t, s, "unseen")
	if _, perr := c.trySend(protocol.AgentSendParams{Text: "third"}); perr == nil || perr.Code != protocol.ErrConflict {
		t.Errorf("beside a draft that nobody knew of: %v", perr)
	}

	// One that is typed at the moment of the message is not to be seen yet.
	typed("\x15")
	screen(t, s, "Try \"fix the tests\"")
	typed("typed just now")
	if _, perr := c.trySend(protocol.AgentSendParams{Text: "third"}); perr == nil || perr.Code != protocol.ErrConflict {
		t.Errorf("beside a draft that is just being typed: %v", perr)
	}

	// One that is taller than the terminal is a draft like any other.
	typed("\x15" + strings.Repeat("\x1b[200~a long draft\n\x1b[201~", 60) + "its end")
	screen(t, s, "its end")
	if _, perr := c.trySend(protocol.AgentSendParams{Text: "fourth"}); perr == nil || perr.Code != protocol.ErrConflict {
		t.Errorf("beside a tall draft: %v", perr)
	}
	if _, perr := c.trySend(protocol.AgentSendParams{Text: "fourth", Clear: true}); perr != nil {
		t.Fatal(perr)
	}
	c.says("text done You said:|fourth")
	c.idle()

	// A message that waits goes when the draft is gone.
	screen(t, s, "Try \"fix the tests\"")
	c.send("slow 40")
	c.working()
	if queued, perr := c.trySend(protocol.AgentSendParams{Text: "waits"}); perr != nil || !queued {
		t.Fatal(queued, perr)
	}
	typed("draft")
	c.idle()
	c.queued("waits")
	time.Sleep(200 * time.Millisecond)
	typed("\x15")
	c.says("text done You said:|waits")
}

// A tool that begins while keys go to the terminal waits for them, so that no
// dialog opens under them.
func TestToolsWaitForKeys(t *testing.T) {
	d := start(t)
	defer d.hub.Subscribe()()
	s := d.launch(nil)
	c := d.open(s)
	for range 12 {
		c.send("ask")
		// It asks some moments later, and this is on its way meanwhile.
		_, perr := c.trySend(protocol.AgentSendParams{Text: "1", Now: true})
		if perr != nil && perr.Code != protocol.ErrBusy {
			t.Fatal(perr)
		}
		ask := c.asked(1)[0]
		if !ask.Here {
			t.Fatalf("it asks %+v", ask)
		}
		c.answer(protocol.AgentAnswerParams{AskID: ask.ID, Choice: "deny", Text: "No."})
		c.idle()
		c.queued()
	}
	_, steps, _ := c.now()
	for _, line := range brief(steps) {
		if strings.HasPrefix(line, "tool done") {
			t.Errorf("a key has allowed it: %s", line)
		}
	}
}

// A daemon that is slow holds Claude up no longer than its hooks may take, and
// one that is gone not at all.
func TestSlowDaemon(t *testing.T) {
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	d.mu.Lock()
	d.slow = 150 * time.Millisecond
	d.mu.Unlock()
	c.send("work")
	c.says("text done Refunds take")
	d.mu.Lock()
	d.slow = 0
	d.mu.Unlock()
	c.idle()
	c.again()
}

// Whoever sent a message and got no answer sends it again under its id.
func TestSentOnce(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil))
	prompts := func(text string) (n int) {
		_, steps, _ := c.now()
		for _, line := range brief(steps) {
			if line == "prompt done "+text {
				n++
			}
		}
		return n
	}
	// They are gone at any moment on the way.
	for i, after := range []time.Duration{0, 20, 50, 100, 200, 400} {
		p := protocol.AgentSendParams{ID: fmt.Sprintf("sent-once-%d", i), Text: fmt.Sprintf("message %d", i)}
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(after*time.Millisecond, cancel)
		_, _ = c.a.Send(ctx, p)
		cancel()
		if queued, perr := c.trySend(p); perr != nil || queued {
			t.Fatalf("again after %d ms: queued %v, %v", after, queued, perr)
		}
		c.says("text done You said:|" + p.Text)
		c.idle()
		if n := prompts(p.Text); n != 1 {
			t.Errorf("after %d ms Claude was told %d times", after, n)
		}
	}
	// One that Claude takes after a long while was taken all the same.
	c.send("stall and go on")
	c.says("text done You said:|stall and go on")
	c.idle()
	if st, _, _ := c.now(); st.Draft {
		t.Error("there is a draft")
	}
}

// With the keys of vim the first Escape only leaves the mode for writing.
func TestStopWithVim(t *testing.T) {
	d := start(t)
	if err := os.WriteFile(filepath.Join(d.home, "settings.json"), []byte(`{"editorMode":"vim"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := d.launch(nil)
	c := d.open(s)
	screen(t, s, "-- INSERT --")
	for range 2 { // the second time it is in the other mode already
		c.send("slow 60")
		if perr := c.a.Interrupt(context.Background(), c.working()); perr != nil {
			t.Fatal(perr)
		}
		c.idle()
		c.says("notice stopped Request interrupted by user")
	}
}

// The second Escape is for a turn, and not for what has opened since the first.
func TestStopWithVimAtMenu(t *testing.T) {
	d := start(t)
	if err := os.WriteFile(filepath.Join(d.home, "settings.json"), []byte(`{"editorMode":"vim"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := d.launch(nil)
	c := d.open(s)
	screen(t, s, "-- INSERT --")
	c.send("slow 200")
	turn := c.working()
	over := make(chan *protocol.Error, 1)
	go func() { over <- c.a.Interrupt(context.Background(), turn) }()
	look := s.Look()
	until(t, "the first has changed the mode", func() bool {
		now := look.Screen()
		for y := range now.Rows {
			if strings.Contains(now.Text(y), "-- INSERT --") {
				return false
			}
		}
		return true
	})
	s.Input([]byte("\x1b[200~/menu\x1b[201~\x18\r"))
	screen(t, s, "1. Keep everything")
	if perr := <-over; perr == nil {
		t.Error("the turn is said to be over")
	}
	if _, err := os.Stat(filepath.Join(d.home, claudetest.ChosenFile)); err == nil {
		t.Error("an Escape went to the menu")
	}
}
