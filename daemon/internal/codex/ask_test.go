package codex_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/codextest"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/session"
)

func settled(c *client, id string) {
	c.t.Helper()
	until(c.t, "the ask is gone", func() bool {
		return !slices.ContainsFunc(c.now().Asks, func(a protocol.AgentAsk) bool { return a.ID == id })
	})
}

func ids(choices []protocol.AgentChoice) (out []string) {
	for _, c := range choices {
		out = append(out, c.ID)
	}
	return out
}

func TestAsk(t *testing.T) {
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)

	c.send("ask", false)
	ask := c.ask(protocol.AskPermission)
	if !ask.Here || ask.Tool == nil || ask.Tool.What != "pnpm test auth" || ask.Text.Text != "May I run the tests?" || !slices.Equal(ids(ask.Choices), []string{"allow", "rule-1", "deny"}) {
		t.Fatalf("the ask is %s", show(ask))
	}
	if rule := ask.Choices[1]; rule.Rule != "pnpm test" || rule.Scope != protocol.ScopeUser {
		t.Errorf("the rule is %s", show(rule))
	}
	if step, ok := c.find(func(s protocol.AgentStep) bool { return s.ID == ask.StepID }); !ok || step.State != protocol.AgentWaiting {
		t.Errorf("the step that waits is %s", show(step))
	}
	if state := s.Info().State; state == nil || *state != protocol.StateWaiting {
		t.Errorf("the session is %v", state)
	}
	until(t, "the terminal asks as well", func() bool { return strings.Contains(d.screen(s), "Would you like") })
	c.answer(protocol.AgentAnswerParams{AskID: ask.ID, Choice: "rule-1"})
	settled(c, ask.ID)
	c.says("Done.")
	until(t, "the terminal does not ask any more", func() bool { return !strings.Contains(d.screen(s), "Would you like") })
	if perr := c.a.Answer(context.Background(), protocol.AgentAnswerParams{AskID: ask.ID, Choice: "deny"}); perr == nil || perr.Code != protocol.ErrConflict {
		t.Errorf("a second answer gives %v", perr)
	}
	c.idle()

	// The terminal answers.
	c.send("ask", false)
	ask = c.ask(protocol.AskPermission)
	until(t, "the terminal asks", func() bool { return strings.Contains(d.screen(s), "Would you like") })
	s.Input([]byte("y"))
	settled(c, ask.ID)
	c.idle()

	// No, with a word: the turn goes on.
	c.send("ask", false)
	ask = c.ask(protocol.AskPermission)
	c.answer(protocol.AgentAnswerParams{AskID: ask.ID, Choice: "deny", Text: "look first"})
	c.says("You said:\nlook first")
	if step, _ := c.find(func(s protocol.AgentStep) bool { return s.ID == ask.StepID }); step.State != protocol.AgentRefused {
		t.Errorf("the step is %s", show(step))
	}
	c.idle()

	// No, without one: the turn ends, as in the terminal.
	c.send("ask", false)
	ask = c.ask(protocol.AskPermission)
	c.answer(protocol.AgentAnswerParams{AskID: ask.ID, Choice: "deny"})
	c.idle()
}

func TestEdit(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil))
	c.send("edit", false)
	ask := c.ask(protocol.AskPermission)
	want := "--- a/src/refunds/refund.ts\n+++ b/src/refunds/refund.ts\n@@ -21,3"
	if tool := ask.Tool; tool == nil || tool.What != "src/refunds/refund.ts, src/refunds/reasons.ts" || tool.Path != "" || tool.Added != 4 || !strings.HasPrefix(tool.Patch.Text, want) ||
		!strings.HasSuffix(tool.Patch.Text, "--- /dev/null\n+++ b/src/refunds/reasons.ts\n@@ -0,0 +1,1 @@\n+export const reasons = [];") {
		t.Fatalf("the ask is %s", show(ask))
	}
	c.answer(protocol.AgentAnswerParams{AskID: ask.ID, Choice: "session"})
	c.says("Done.")
}

func TestQuestions(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil))
	c.send("question", false)
	ask := c.ask(protocol.AskQuestion)
	if len(ask.Questions) != 2 || !ask.Questions[0].Other || len(ask.Questions[0].Options) != 2 || !ask.Questions[1].Other || ask.Optional {
		t.Fatalf("the ask is %s", show(ask))
	}
	c.answer(protocol.AgentAnswerParams{AskID: ask.ID, Answers: []protocol.AgentAnswer{{QuestionID: "count", Options: []string{"2"}}, {QuestionID: "name", Text: "Refund"}}})
	c.says(`You chose {"answers":{"count":{"answers":["On the day of the order"]},"name":{"answers":["Refund"]}}}`)
	c.idle()

	// Something that only the terminal can show.
	c.send("mute", false)
	if ask = c.ask(protocol.AskOther); ask.Here || ask.Text.Text != "Which project?" {
		t.Errorf("the ask is %s", show(ask))
	}
	c.a.Session().Input([]byte("y"))
	settled(c, ask.ID)
	c.idle()
}

// Codex does not wait for the answer to some questions.
func TestAsync(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil))
	c.send("async", false)
	c.says("I asked and go on.")
	until(t, "the turn is over", func() bool { return c.now().Now == nil })
	ask := c.ask(protocol.AskQuestion)
	if !ask.Optional || !ask.Here || len(ask.Questions) != 2 || ask.Questions[0].Options[1].Label != "Blue" {
		t.Fatalf("the ask is %s", show(ask))
	}
	c.answer(protocol.AgentAnswerParams{AskID: ask.ID, Answers: []protocol.AgentAnswer{{QuestionID: "1", Options: []string{"2"}}, {QuestionID: "2", Text: "none"}}})
	c.says("You said:\nWhich color?\nBlue\n\nAny other wish?\nnone")
	settled(c, ask.ID)
	c.idle()

	// Anything else that is said is an answer too.
	c.send("async", false)
	ask = c.ask(protocol.AskQuestion)
	c.idleTurn()
	c.send("never mind", false)
	settled(c, ask.ID)
}

// The question is there as well when it was asked before the daemon could hear
// of it, until something was said after it.
func TestAsyncBefore(t *testing.T) {
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	c.send("async", false)
	c.ask(protocol.AskQuestion)
	c.idleTurn()
	again := func() {
		old := c.now().Conversation
		if perr := d.sessions.Close(s.Info().ID); perr != nil {
			t.Fatal(perr)
		}
		s = d.launch(nil, "resume", old)
		c = d.open(s)
	}
	again()
	ask := c.ask(protocol.AskQuestion)
	c.answer(protocol.AgentAnswerParams{AskID: ask.ID, Answers: []protocol.AgentAnswer{{QuestionID: "1", Options: []string{"1"}}, {QuestionID: "2", Text: "none"}}})
	c.says("Red")
	settled(c, ask.ID)
	c.idle()
	again()
	c.says("Red")
	c.send("hello", false)
	c.says("You said:\nhello")
	if asks := c.now().Asks; len(asks) != 0 {
		t.Errorf("there still is %s", show(asks))
	}
}

func TestPlan(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil))
	c.send("plan", false)
	ask := c.ask(protocol.AskPlan)
	if !ask.Optional || !strings.HasPrefix(ask.Text.Text, "# Refunds") || ask.Choices[0].Mode != protocol.ModeSandbox || !ask.Choices[1].Reply {
		t.Fatalf("the ask is %s", show(ask))
	}
	if mode := c.now().Mode; mode == nil || *mode != protocol.ModePlan {
		t.Errorf("the mode is %v", mode)
	}
	c.answer(protocol.AgentAnswerParams{AskID: ask.ID, Choice: "deny", Text: "with a test"})
	c.says("You said:\nwith a test")
	c.idle()
	c.send("plan", false)
	ask = c.ask(protocol.AskPlan)
	c.answer(protocol.AgentAnswerParams{AskID: ask.ID, Choice: "allow"})
	c.says("I will begin.")
	c.idle()
	if mode := c.now().Mode; mode == nil || *mode != protocol.ModeSandbox {
		t.Errorf("the mode is %v", mode)
	}
}

// To agree to a plan is not to change what Codex may do.
func TestPlanKeepsPermissions(t *testing.T) {
	d := start(t)
	for permissions, want := range map[string]*protocol.AgentMode{"free": new(protocol.ModeAll), "own": nil} {
		c := d.open(d.launch(nil))
		c.send("plan "+permissions, false)
		ask := c.ask(protocol.AskPlan)
		if want != nil && ask.Choices[0].Mode != *want || want == nil && ask.Choices[0].Mode != "" {
			t.Errorf("with %s permissions the ask is %s", permissions, show(ask))
		}
		c.answer(protocol.AgentAnswerParams{AskID: ask.ID, Choice: "allow"})
		c.says("I will begin.")
		c.idle()
		if mode := c.now().Mode; (mode == nil) != (want == nil) || mode != nil && *mode != *want {
			t.Errorf("%s permissions have become %v", permissions, show(c.now()))
		}
	}
}

// Asks stay when no client is there, since the terminal has them as well.
func TestNobodyThere(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil))
	c.send("ask", false)
	ask := c.ask(protocol.AskPermission)
	d.client()
	time.Sleep(100 * time.Millisecond)
	if perr := c.a.HandBack(""); perr != nil {
		t.Error(perr)
	}
	if ask = c.ask(protocol.AskPermission); !ask.Here {
		t.Error("the ask cannot be answered any more")
	}
	c.answer(protocol.AgentAnswerParams{AskID: ask.ID, Choice: "allow"})
	c.says("Done.")
}

// Before Codex starts in a folder that its user has not decided about, the
// session asks.
func TestTrust(t *testing.T) {
	setup := func(t *testing.T) (*daemon, *session.Session, *client, protocol.AgentAsk) {
		d := start(t)
		d.work = filepath.Join(d.work, "new")
		if err := os.Mkdir(d.work, 0o700); err != nil {
			t.Fatal(err)
		}
		s := d.launch(nil)
		until(t, "the terminal asks", func() bool { return strings.Contains(d.screen(s), "Do you trust it?") })
		until(t, "the session can be read", func() bool { return s.Info().Readable })
		a, perr := d.hub.Agent(s.Info().ID)
		if perr != nil {
			t.Fatal(perr)
		}
		c := view(t, a, "")
		ask := c.ask(protocol.AskTrust)
		if ask.Text.Text != d.work || !ask.Here || !slices.Equal(ids(ask.Choices), []string{"trust", "start", "leave"}) || ask.Choices[0].Rule != d.work {
			t.Fatalf("the ask is %s", show(ask))
		}
		if state := s.Info().State; state == nil || *state != protocol.StateWaiting || len(c.now().Can) != 0 {
			t.Errorf("the session is %s", show(s.Info()))
		}
		if n := len(standins(t)); n != 1 {
			t.Errorf("%d programs run, and only the server should", n)
		}
		return d, s, c, ask
	}
	works := func(c *client) {
		c.t.Helper()
		until(c.t, "messages can be sent", func() bool { return slices.Contains(c.now().Can, protocol.CanSend) })
		c.send("hello", false)
		c.says("You said:")
	}

	t.Run("yes", func(t *testing.T) {
		d, s, c, ask := setup(t)
		c.answer(protocol.AgentAnswerParams{AskID: ask.ID, Choice: "trust"})
		works(c)
		if !codextest.Trusted(d.home, d.work) {
			t.Error("Codex has not kept that")
		}
		if text := d.screen(s); strings.Contains(text, "Do you trust") {
			t.Errorf("the terminal still shows\n%s", text)
		}
		// The next one is not asked about.
		c = d.open(d.launch(nil))
		c.send("hello", false)
		c.says("You said:")
	})
	t.Run("start only", func(t *testing.T) {
		d, _, c, ask := setup(t)
		c.answer(protocol.AgentAnswerParams{AskID: ask.ID, Choice: "start"})
		works(c)
		if codextest.Trusted(d.home, d.work) {
			t.Error("Codex takes the folder for trusted")
		}
	})
	t.Run("no", func(t *testing.T) {
		d, s, c, ask := setup(t)
		c.answer(protocol.AgentAnswerParams{AskID: ask.ID, Choice: "leave"})
		until(t, "the session has ended", func() bool { return s.Info().Status == protocol.StatusExited })
		gone(t)
		if codextest.Trusted(d.home, d.work) {
			t.Error("Codex takes the folder for trusted")
		}
		// It can be started again, and asks again.
		if _, perr := d.sessions.Restart(protocol.SessionRestartParams{SessionID: s.Info().ID}); perr != nil {
			t.Fatal(perr)
		}
		until(t, "it asks again", func() bool { return strings.Contains(d.screen(s), "Do you trust it?") })
	})
	t.Run("in the terminal", func(t *testing.T) {
		d, s, c, ask := setup(t)
		// What is typed ahead is no answer.
		for _, keys := range []string{"y", "es, do it", "\r", "\x1b[A", "\x1b[?1;2c", "7\r"} {
			s.Input([]byte(keys))
		}
		time.Sleep(200 * time.Millisecond)
		if len(standins(t)) != 1 {
			t.Fatal("something else than an answer has started Codex")
		}
		s.Input([]byte("2x\x7f\r"))
		settled(c, ask.ID)
		works(c)
		if codextest.Trusted(d.home, d.work) {
			t.Error("Codex takes the folder for trusted")
		}
		if perr := c.a.Answer(context.Background(), protocol.AgentAnswerParams{AskID: ask.ID, Choice: "trust"}); perr == nil {
			t.Error("an answer that comes later is taken")
		}
	})
	t.Run("closed while it waits", func(t *testing.T) {
		d, s, _, _ := setup(t)
		began := time.Now()
		if perr := d.sessions.Close(s.Info().ID); perr != nil {
			t.Fatal(perr)
		}
		if took := time.Since(began); took > 4*time.Second {
			t.Errorf("closing took %v", took)
		}
		gone(t)
	})
}

// When Codex has more to ask than this, it asks for all of it by itself.
func TestTrustAndSandbox(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Codex on Windows sets its sandbox up")
	}
	d := start(t)
	t.Setenv(codextest.EnvLike, codextest.Bare)
	c := d.open(d.launch(nil)) // nothing is to be asked here
	c.send("hello", false)
	c.says("You said:")
	d.work = filepath.Join(d.work, "new")
	if err := os.Mkdir(d.work, 0o700); err != nil {
		t.Fatal(err)
	}
	s := d.launch(nil)
	until(t, "Codex asks", func() bool { return strings.Contains(d.screen(s), "1. Trust and continue") })
}

// An account has a directory of its own, and the server and the terminal both
// get it.
func TestAccount(t *testing.T) {
	d := start(t)
	other := t.TempDir()
	if err := codextest.Trust(other, d.work); err != nil {
		t.Fatal(err)
	}
	over := make(chan struct{})
	d.sessions.SetAccounts(accounts{session.Login{
		Account: "work", Env: map[string]string{"CODEX_HOME": other}, Drop: func(name string) bool { return name == "CODEX_HOME" || name == "CODEX_API_KEY" }, Done: func() { close(over) },
	}})
	s := d.launch(map[string]string{"CODEX_HOME": d.home, "CODEX_API_KEY": "none"})
	c := d.open(s)
	c.send("hello", false)
	c.says("You said:")
	id := c.now().Conversation
	if _, err := os.Stat(filepath.Join(other, "threads", id+".json")); err != nil {
		t.Errorf("the conversation is not with the account: %v", err)
	}
	if _, err := os.Stat(filepath.Join(d.home, "threads")); err == nil {
		t.Error("something is with the user's own Codex")
	}
	if s.Info().Account != "work" {
		t.Errorf("the session has the account %q", s.Info().Account)
	}
	// The account is in use until the server has ended as well.
	if perr := d.sessions.Close(s.Info().ID); perr != nil {
		t.Fatal(perr)
	}
	select {
	case <-over:
	case <-time.After(waitLimit):
		t.Error("the account is still in use")
	}
}

type accounts struct{ login session.Login }

func (a accounts) Login([]string, string, string) (session.Login, *protocol.Error) {
	return a.login, nil
}

// A decision about a repository is one about its worktrees and the folders in
// them.
func TestTrustedRepository(t *testing.T) {
	d := start(t)
	tree := filepath.Join(t.TempDir(), "tree")
	if real, err := filepath.EvalSymlinks(filepath.Dir(tree)); err == nil {
		tree = filepath.Join(real, "tree")
	}
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"}, {"-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "start"},
		{"worktree", "add", "-q", tree},
	} {
		if out, err := exec.Command("git", append([]string{"-C", d.work}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	d.work = filepath.Join(tree, "src")
	if err := os.Mkdir(d.work, 0o700); err != nil {
		t.Fatal(err)
	}
	c := d.open(d.launch(nil))
	c.send("hello", false)
	c.says("You said:")
}
