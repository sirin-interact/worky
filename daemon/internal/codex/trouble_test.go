package codex_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/codex"
	"github.com/sirin-interact/worky/daemon/internal/codextest"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/session"
)

// What goes wrong beside a conversation, or goes on beside it, must neither
// stop the view nor leave it with something that is not so.

// said has a conversation with one message in it, whose session has ended.
func (d *daemon) said() string {
	d.t.Helper()
	s := d.launch(nil)
	c := d.open(s)
	c.send("hello", false)
	c.says("You said:\nhello")
	c.idle()
	id := c.now().Conversation
	if perr := d.sessions.Close(s.Info().ID); perr != nil {
		d.t.Fatal(perr)
	}
	return id
}

// early opens a session before anything can be sent.
func (d *daemon) early(s *session.Session) *client {
	d.t.Helper()
	until(d.t, "the session can be read", func() bool { return s.Info().Readable })
	a, perr := d.hub.Agent(s.Info().ID)
	if perr != nil {
		d.t.Fatal(perr)
	}
	return view(d.t, a, "")
}

func (c *client) can() bool { return slices.Contains(c.now().Can, protocol.CanSend) }

// The question about the folder comes before the conversation that the terminal
// is to go on with.
func TestTrustBeforeResume(t *testing.T) {
	for choice, starts := range map[string]bool{"start": true, "leave": false} {
		t.Run(choice, func(t *testing.T) {
			d := start(t)
			old := d.said()
			d.work = filepath.Join(d.work, "new")
			if err := os.Mkdir(d.work, 0o700); err != nil {
				t.Fatal(err)
			}
			s := d.launch(nil, "resume", old)
			c := d.early(s)
			ask := c.ask(protocol.AskTrust)
			time.Sleep(300 * time.Millisecond)
			if st := c.now(); len(st.Asks) != 1 || len(st.Can) != 0 || st.Conversation == old {
				t.Fatalf("before the answer there is %s", show(st))
			}
			c.answer(protocol.AgentAnswerParams{AskID: ask.ID, Choice: choice})
			if !starts {
				until(t, "the session has ended", func() bool { return s.Info().Status == protocol.StatusExited })
				return
			}
			until(t, "the conversation goes on", func() bool { return c.now().Conversation == old && c.can() })
			c.says("You said:\nhello")
			c.send("once more", false)
			c.says("You said:\nonce more")
		})
	}
}

// What the user has set for the terminal holds, however long that takes to open
// the conversation.
func TestResumeOptions(t *testing.T) {
	d := start(t)
	old := d.said()
	if err := codextest.AskAboutHooks(d.home); err != nil {
		t.Fatal(err)
	}
	s := d.launch(nil, "resume", old, "-m", "gpt-6.3-astra")
	c := d.early(s)
	until(t, "the terminal asks something of its own", func() bool { return strings.Contains(d.screen(s), "Hooks need review") })
	time.Sleep(500 * time.Millisecond)
	if c.can() {
		t.Error("the conversation was opened before the terminal has")
	}
	s.Input([]byte("3"))
	until(t, "messages can be sent", c.can)
	if model := c.now().Model; model != "gpt-6.3-astra" {
		t.Errorf("the model is %s", model)
	}
	c.says("You said:\nhello")

	// There are some that the terminal does not take for a conversation of a
	// server. Then it has none.
	s = d.launch(nil, "resume", old, "-s", "read-only")
	until(t, "Codex runs by itself", func() bool { return strings.Contains(d.screen(s), "without a server") })
}

// Codex tells when it puts a conversation away that everybody has left.
func TestPutAway(t *testing.T) {
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	c.send("hello", false)
	c.says("You said:\nhello")
	c.idle()
	old := c.now().Conversation
	s.Input([]byte("/new\r"))
	until(t, "there is another conversation", func() bool { return c.now().Conversation != old && c.can() })
	c.send("in the new one", false)
	c.says("in the new one")
	now := c.now().Conversation
	for end := time.Now().Add(1500 * time.Millisecond); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if id := c.now().Conversation; id != now {
			t.Fatalf("the view went to %s, the old one is %s", id, old)
		}
	}
}

// A chat on the side leaves the view and what waits for the conversation alone.
func TestSide(t *testing.T) {
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	c.send("hello", false)
	c.says("You said:\nhello")
	c.idle()
	main := c.now().Conversation
	c.send("ponder 20", false)
	c.send("for the main one", false)
	s.Input([]byte("/side\r"))
	time.Sleep(200 * time.Millisecond)
	s.Input([]byte("on the side\r"))
	until(t, "the side chat has an answer", func() bool { return strings.Contains(d.screen(s), "You said:\non the side") })
	if st := c.now(); st.Conversation != main || st.Now == nil || len(st.Queue) != 1 {
		t.Fatalf("the view has %s", show(st))
	}
	s.Input([]byte("/back\r"))
	c.says("You said:\nfor the main one")
	if got := c.list(); slices.Contains(got, "prompt done on the side") || c.now().Conversation != main {
		t.Errorf("the steps are %q", got)
	}
}

// What only the terminal can do is refused while Codex works as well, and what
// comes later goes on.
func TestQueueGoesOn(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil))
	c.send("ponder 6", false)
	if _, perr := c.a.Send(context.Background(), protocol.AgentSendParams{ID: agentview.NewID("m_"), Text: "/model"}); perr == nil || !strings.Contains(perr.Message, "terminal") {
		t.Errorf("/model gives %v", perr)
	}
	// Right behind this one Codex takes nothing for a while.
	c.send("/compact", false)
	c.send("and after that", false)
	c.says("You said:\nand after that")
	c.idle()
	if got := c.list(); !slices.Contains(got, "compaction done") {
		t.Errorf("the steps are %q", got)
	}
}

// The end of the server is told where the turn was, which did not come to its
// end. A start that fails is tried again.
func TestServerFails(t *testing.T) {
	codex.SetStartPause(t, 50*time.Millisecond)
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	c.send("hello", false)
	c.says("You said:\nhello")
	c.idle()
	c.send("crash 2", false)
	ended := func(s protocol.AgentStep) bool {
		return s.Kind == protocol.StepError && strings.Contains(s.Text.Text, "server has ended")
	}
	until(t, "the view says what happened", func() bool { _, ok := c.find(ended); return ok })
	until(t, "the server is back", c.can)
	c.send("again", false)
	c.says("You said:\nagain")
	c.idle()
	if got := view(t, c.a, "").list(); len(got) != 6 || !strings.HasPrefix(got[3], "error failed Codex's server has ended") {
		t.Errorf("a new view has %q", got)
	}
}

// Without a server only the terminal is left.
func TestServerGone(t *testing.T) {
	codex.SetStartPause(t, 50*time.Millisecond)
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	c.send("crash 9", false)
	until(t, "the session has only its terminal", func() bool { return !s.Info().Readable })
	if info := s.Info(); info.Status != protocol.StatusRunning || info.State == nil || *info.State == protocol.StateWorking {
		t.Errorf("the session is %s", show(info))
	}
	if _, perr := c.a.Send(context.Background(), protocol.AgentSendParams{ID: agentview.NewID("m_"), Text: "hello"}); perr == nil {
		t.Error("a message is taken")
	}
}

// However much was told beside the conversation, the last of it is there.
func TestManyExtras(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil))
	c.send("hello", false) // before this Codex tells nothing of the conversation
	c.says("You said:\nhello")
	c.idle()
	c.send("warn 400", false)
	c.says("You were warned.")
	c.idle()
	c.send("background", false)
	c.says("The server runs.")
	c.idleTurn()
	c.send("limit", false)
	c.idleTurn()
	fresh := view(t, c.a, "")
	for name, one := range map[string]*client{"the view": c, "a new one": fresh} {
		until(t, name+" says why the turn failed", func() bool {
			step, ok := one.find(func(s protocol.AgentStep) bool { return s.Kind == protocol.StepError })
			return ok && strings.Contains(step.Text.Text, "usage limit")
		})
		got := one.list()
		tail := got[len(got)-5:]
		want := []string{"prompt done background", "tool done command Run(pnpm dev)", "text done The server runs.", "prompt done limit"}
		if !slices.Equal(tail[:4], want) || !strings.HasPrefix(tail[4], "error failed") {
			t.Errorf("%s ends with %q", name, tail)
		}
	}
}

// A message that was to be read at once is, when the turn is ended before.
func TestInterruptUnread(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil))
	c.send("ponder 60", false)
	until(t, "it works", func() bool { return c.now().Now != nil && c.now().Now.Turn != "" })
	id := c.send("now this", true)
	until(t, "Codex has it", func() bool { return slices.Contains(c.queue(), id) })
	c.send("later", false)
	if perr := c.a.Interrupt(context.Background(), c.now().Now.Turn); perr != nil {
		t.Fatal(perr)
	}
	c.says("You said:\nlater")
	c.idle()
	want := []string{"prompt done ponder 60", "prompt done now this", "text done You said:", "prompt done later", "text done You said:"}
	if got := c.list(); !slices.Equal(got, want) {
		t.Errorf("the steps are %q", got)
	}
}

// A subagent that is done after the turn is no sign that this goes on.
func TestErrand(t *testing.T) {
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	c.send("hello", false) // before this Codex tells nothing of the conversation
	c.says("You said:\nhello")
	c.idle()
	c.send("errand", false)
	c.says("It is on its way.")
	until(t, "the subagent is known", func() bool { return len(s.Info().Agents) == 1 })
	until(t, "it is done", func() bool { return len(s.Info().Agents) == 0 })
	time.Sleep(200 * time.Millisecond)
	if turn, working := c.a.Working(); working {
		t.Fatalf("the turn %s goes on", turn)
	}
	old := c.now().Conversation

	// Nor is it one that runs when it is stopped again, by who did not see it
	// begin.
	s.Input([]byte("/new\r"))
	until(t, "there is another conversation", func() bool { return c.now().Conversation != old })
	s.Input([]byte("/resume " + old + "\r"))
	until(t, "the old one is back", func() bool { return c.now().Conversation == old && c.can() })
	c.send("stop fetch-rates", false)
	c.says("I have stopped it.")
	c.idle()
	if agents := s.Info().Agents; len(agents) != 0 {
		t.Errorf("there still are %s", show(agents))
	}
}

// Nor is a command that still runs from a turn that is over.
func TestReplays(t *testing.T) {
	d := start(t)
	t.Setenv(codextest.EnvLike, codextest.Replays)
	s := d.launch(nil)
	c := d.open(s)
	c.send("background", false)
	c.says("The server runs.")
	c.idleTurn()
	c.send("hello", false)
	c.says("You said:\nhello")
	c.idleTurn()
	old := c.now().Conversation
	s.Input([]byte("/new\r"))
	until(t, "there is another conversation", func() bool { return c.now().Conversation != old })
	s.Input([]byte("/resume " + old + "\r"))
	until(t, "the old one is back", func() bool { return c.now().Conversation == old && c.can() })
	until(t, "the command is a task again", func() bool {
		k, ok := c.task(func(k protocol.AgentTask) bool {
			return k.Type == protocol.TaskCommand && k.State == protocol.AgentRunning
		})
		return ok && k.Title == "pnpm dev"
	})
	c.send("once more", false)
	c.says("You said:\nonce more")
	c.idleTurn()
}

// That the model could not be reached is over once it answers.
func TestFlaky(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil))
	c.send("hello", false) // before this Codex tells nothing of the conversation
	c.says("You said:\nhello")
	c.idle()
	c.send("flaky", false)
	const lost = "Reconnecting... 1/5"
	until(t, "it says that it tries again", func() bool { now := c.now().Now; return now != nil && now.Text == lost })
	until(t, "it runs a command", func() bool { return slices.Contains(c.list(), "tool running command Run(make all)") })
	until(t, "it says something else", func() bool {
		now := c.now().Now
		return now != nil && now.Text != lost && now.Doing == protocol.DoingTool
	})
	c.says("I am back.")
}

// A path on a share that is away keeps nobody waiting.
func TestAmong(t *testing.T) {
	away := make(chan struct{})
	t.Cleanup(func() { close(away) })
	dir := t.TempDir()
	work, link, share := filepath.Join(dir, "work"), filepath.Join(dir, "link"), filepath.Join(dir, "share")
	codex.SetResolve(t, func(path string) (string, error) {
		switch path {
		case link:
			return work, nil
		case share:
			<-away
		}
		return path, nil
	}, 300*time.Millisecond)
	other := filepath.Join(dir, "other")
	for _, test := range []struct {
		known []string
		want  bool
		slow  bool
	}{
		{known: []string{share, work}, want: true},
		{known: []string{share, link}, want: true},
		{known: []string{other}, want: false},
		{known: []string{share, other}, want: false, slow: true},
		{known: nil, want: false},
	} {
		began := time.Now()
		if got := codex.Among(test.known, work, "", ""); got != test.want {
			t.Errorf("%q gives %v", test.known, got)
		}
		if took := time.Since(began); took > time.Second || !test.slow && took > 200*time.Millisecond {
			t.Errorf("%q took %v", test.known, took)
		}
	}
	if runtime.GOOS == "windows" && !codex.Among([]string{`\\?\` + strings.ToUpper(work)}, work) {
		t.Error("the same path in capitals is another one")
	}
}
