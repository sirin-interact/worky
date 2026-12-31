package agentview

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/ptytest"
	"github.com/sirin-interact/worky/daemon/internal/session"
	"github.com/sirin-interact/worky/daemon/internal/termlog"
)

func TestMain(m *testing.M) {
	ptytest.RunHelper()
	os.Exit(m.Run())
}

// remote is a source as one for an agent with an interface of its own would be:
// it types nothing, hears of every step by a number, and of answers that were
// given elsewhere.
type remote struct {
	a *Agent

	mu       sync.Mutex
	steps    []protocol.AgentStep
	watched  int
	sent     []string
	answered []protocol.AgentAnswerParams
	back     []string
	fail     error
	closed   bool
}

func (r *remote) add(id, text string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := protocol.AgentStep{ID: id, Pos: float64(len(r.steps) + 1), Kind: protocol.StepText, State: protocol.AgentDone, Text: Cut(text, MaxText, "")}
	r.steps = append(r.steps, s)
	r.a.Settle("", strconv.Itoa(len(r.steps)), s)
}

func (r *remote) History(_ context.Context, agent, before string, limit int) (p Page, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if agent != "" {
		return p, ErrNotFound
	}
	end := len(r.steps)
	if before != "" {
		if end, err = strconv.Atoi(before); err != nil || end > len(r.steps) {
			return p, ErrNotFound
		}
	}
	from := max(0, end-limit)
	if p.Steps = slices.Clone(r.steps[from:end]); from > 0 {
		p.Before = strconv.Itoa(from)
	}
	return p, nil
}

func (r *remote) Watch(agent string) (string, func(), error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if agent != "" {
		return "", nil, ErrNotFound
	}
	r.watched++
	return strconv.Itoa(len(r.steps)), func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.watched--
	}, nil
}

func (r *remote) Read(context.Context, string) (string, string, error) { return "", "", ErrNotFound }

func (r *remote) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
}

func (r *remote) Send(_ context.Context, m Message) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fail != nil {
		return r.fail
	}
	r.sent = append(r.sent, m.Text)
	return nil
}

func (r *remote) Answer(_ context.Context, _ protocol.AgentAsk, p protocol.AgentAnswerParams) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fail != nil {
		return r.fail
	}
	r.answered = append(r.answered, p)
	return nil
}

func (r *remote) HandBack(ask string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.back = append(r.back, ask)
}

func (r *remote) get(fn func(r *remote) bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return fn(r)
}

func start(t *testing.T) (*Hub, *Agent, *remote, *session.Session) {
	t.Helper()
	dir := t.TempDir()
	m := session.NewManager(termlog.Options{})
	t.Cleanup(m.Shutdown)
	r := &remote{}
	h := New(m, "", func(*session.Session, *Agent) Source { return nil }, func(_ *session.Session, a *Agent) Source {
		r.a = a
		a.Set(func(s *State) { s.Can = []protocol.AgentAbility{protocol.CanSend, protocol.CanSendNow} })
		return r
	})
	t.Cleanup(h.Close)
	argv, env := ptytest.Command(ptytest.Echo)
	s, perr := m.Create(protocol.SessionCreateParams{Cwd: dir, Cols: 80, Rows: 24, Command: argv, Env: env})
	if perr != nil {
		t.Fatal(perr)
	}
	a, perr := h.Agent(s.Info().ID)
	if perr != nil {
		t.Fatal(perr)
	}
	return h, a, r, s
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("waited in vain until %s", what)
		}
	}
}

func wantCode(t *testing.T, what string, perr *protocol.Error, code protocol.ErrorCode) {
	t.Helper()
	if perr == nil && code != "" || perr != nil && perr.Code != code {
		t.Errorf("%s: %v, want %q", what, perr, code)
	}
}

// screen is what a client has of a view.
type screen struct {
	mu    sync.Mutex
	steps map[string]protocol.AgentStep
	last  protocol.AgentChanged
}

func (s *screen) send(_ string, data any) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := data.(protocol.AgentChanged)
	if e.Reset {
		clear(s.steps)
	}
	for _, step := range e.Steps {
		s.steps[step.ID] = step
	}
	for _, more := range e.Append {
		step := s.steps[more.ID]
		text := *step.Text
		text.Text += more.Text
		step.Text = &text
		s.steps[more.ID] = step
	}
	for _, id := range e.Gone {
		delete(s.steps, id)
	}
	s.last = e
	return 0
}

func (s *screen) shows(ids ...string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	var steps []protocol.AgentStep
	for _, step := range s.steps {
		steps = append(steps, step)
	}
	sortSteps(steps)
	return slices.EqualFunc(steps, ids, func(step protocol.AgentStep, id string) bool { return step.ID == id })
}

func open(t *testing.T, a *Agent) (*View, *screen, *protocol.AgentOpenResult) {
	t.Helper()
	s := &screen{steps: make(map[string]protocol.AgentStep)}
	v, out, perr := a.Open(context.Background(), 1, "", 0, s.send)
	if perr != nil {
		t.Fatal(perr)
	}
	for _, step := range out.Steps {
		s.steps[step.ID] = step
	}
	v.Start()
	return v, s, out
}

func TestSteps(t *testing.T) {
	_, a, r, sess := start(t)
	if _, _, perr := a.Open(context.Background(), 1, "", 0, nil); perr == nil || perr.Code != protocol.ErrNotFound || sess.Info().Readable {
		t.Fatalf("without a conversation: %v", perr)
	}
	a.Converse("one")
	if !sess.Info().Readable {
		t.Error("the session cannot be read")
	}
	r.add("a", "first")
	v, s, _ := open(t, a)

	text := func(id, text string) protocol.AgentStep {
		return protocol.AgentStep{ID: id, Kind: protocol.StepText, State: protocol.AgentRunning, Text: Cut(text, MaxText, "")}
	}
	// Two at the same time, of which the second one is settled first, and
	// something that nobody heard of in between.
	a.Live("", text("b", "be"))
	a.Live("", text("c", "see"))
	a.Append("", "b", " or not")
	r.add("x", "in between")
	r.add("c", "see it")
	r.add("b", "be or not to be")
	a.Live("", text("b", "old news"))
	a.Live("", text("d", "never"))
	until(t, "it is all there", func() bool { return s.shows("a", "x", "b", "c", "d") })
	a.Gone("", "d")
	until(t, "one is gone", func() bool { return s.shows("a", "x", "b", "c") })
	if got := s.steps["b"].Text.Text; got != "be or not to be" {
		t.Errorf("b says %q", got)
	}
	// Another view has the same order.
	v2, s2, _ := open(t, a)
	if !s2.shows("a", "x", "b", "c") {
		t.Errorf("a second view has %+v", s2.steps)
	}
	v2.Close()
	if !r.get(func(r *remote) bool { return r.watched == 1 }) {
		t.Error("the first view is not followed any more")
	}

	// What had no room leaves no hole behind.
	a.Live("", text("long", "it begins"))
	for range 20 {
		a.Append("", "long", strings.Repeat("\nand goes on", 400))
		a.Append("", "long", "!")
	}
	a.Live("", text("next", "then"))
	until(t, "it is there", func() bool { return s.shows("a", "x", "b", "c", "long", "next") })
	v3, s3, _ := open(t, a)
	whole := "it begins" + strings.Repeat(strings.Repeat("\nand goes on", 400)+"!", 20)
	for _, one := range []*screen{s, s3} {
		one.mu.Lock()
		if got := one.steps["long"].Text.Text; !strings.HasPrefix(whole, got) || len(got) < 40<<10 {
			t.Errorf("there is a hole in %d bytes, or too little", len(got))
		}
		one.mu.Unlock()
	}
	v3.Close()
	a.Gone("", "long", "next")
	until(t, "they are gone", func() bool { return s.shows("a", "x", "b", "c") })

	// Hundreds at once, while something is still being written.
	a.Live("", text("live", "and"))
	for i := range 700 {
		r.add(fmt.Sprintf("n%d", i), "x")
	}
	until(t, "all of them are there", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.steps) == 705
	})
	last := 0.0
	for i := range 700 {
		if pos := s.steps[fmt.Sprintf("n%d", i)].Pos; pos <= last {
			t.Fatalf("step %d is at %v after %v", i, pos, last)
		} else {
			last = pos
		}
	}
	if s.steps["live"].Pos <= last {
		t.Error("the live one is not the last")
	}

	a.Converse("two")
	r.mu.Lock()
	r.steps = nil
	r.mu.Unlock()
	a.StartOver("")
	until(t, "it starts over", func() bool { return s.shows() })
	r.add("z", "new")
	until(t, "it goes on", func() bool { return s.shows("z") })
	v.Close()
	if !r.get(func(r *remote) bool { return r.watched == 0 }) {
		t.Error("nobody looks, and it is followed")
	}
}

func TestAsks(t *testing.T) {
	h, a, r, sess := start(t)
	a.Converse("one")
	choices := []protocol.AgentChoice{{ID: "yes", Decision: protocol.Allow}, {ID: "no", Decision: protocol.Deny, Reply: true}}
	ask := func(id string) protocol.AgentAsk {
		return protocol.AgentAsk{ID: id, Kind: protocol.AskPermission, Here: true, Choices: choices}
	}
	yes := func(id string) *protocol.Error {
		return a.Answer(context.Background(), protocol.AgentAnswerParams{AskID: id, Choice: "yes"})
	}
	a.Begin("t1")
	if a.Ask(ask("early")) {
		t.Error("held without a client")
	}
	wantCode(t, "answering what is not here", yes("early"), protocol.ErrConflict)
	a.Settled("early")

	leave := h.Subscribe()
	if !a.Ask(ask("first")) || !a.Ask(ask("second")) {
		t.Error("not held with a client")
	}
	if a.Ask(ask("second")) {
		t.Error("the same again")
	}
	if got := sess.Info().State; got == nil || *got != protocol.StateWaiting {
		t.Errorf("the session is %v", got)
	}
	wantCode(t, "the second first", yes("second"), "")
	wantCode(t, "and again", yes("second"), "")
	wantCode(t, "with another choice", a.Answer(context.Background(), protocol.AgentAnswerParams{AskID: "second", Choice: "no"}), protocol.ErrConflict)
	a.Settled("first") // elsewhere
	a.Settled("first")
	wantCode(t, "too late", yes("first"), protocol.ErrConflict)

	r.mu.Lock()
	r.fail = ErrOver
	r.mu.Unlock()
	a.Ask(ask("gone"))
	wantCode(t, "over at the source", yes("gone"), protocol.ErrConflict)
	if len(a.Asks()) != 0 {
		t.Errorf("there still is %+v", a.Asks())
	}
	r.mu.Lock()
	r.fail = errors.New("no connection")
	r.mu.Unlock()
	a.Ask(ask("again"))
	wantCode(t, "a source that fails", yes("again"), protocol.ErrUnavailable)
	r.mu.Lock()
	r.fail = nil
	r.mu.Unlock()
	wantCode(t, "and works again", yes("again"), "")

	a.Ask(ask("last"))
	leave()
	leave()
	if !r.get(func(r *remote) bool { return slices.Equal(r.back, []string{"last"}) }) || a.Asks()[0].Here {
		t.Errorf("handed back %v, and there is %+v", r.back, a.Asks())
	}
	if n := len(r.answered); n != 2 {
		t.Errorf("the source had %d answers", n)
	}
}

// One that the agent goes on without holds up nothing.
func TestOptionalAsk(t *testing.T) {
	h, a, r, sess := start(t)
	defer h.Subscribe()()
	a.Converse("one")
	a.Begin("t1")
	a.Ask(protocol.AgentAsk{ID: "o", Kind: protocol.AskPermission, Here: true, Optional: true, Choices: []protocol.AgentChoice{{ID: "yes"}}})
	if got := sess.Info().State; got == nil || *got != protocol.StateWorking {
		t.Errorf("the session is %v", got)
	}
	queued, perr := a.Send(context.Background(), protocol.AgentSendParams{ID: "message-1", Text: "hello"})
	if perr != nil || !queued {
		t.Fatalf("queued %v, %v", queued, perr)
	}
	a.End(false)
	until(t, "the message is sent", func() bool { return r.get(func(r *remote) bool { return len(r.sent) == 1 }) })
}

// What the agent asked without waiting for it can be answered after the turn.
func TestOptionalAskStays(t *testing.T) {
	h, a, r, _ := start(t)
	defer h.Subscribe()()
	a.Converse("one")
	a.Begin("t1")
	for _, optional := range []bool{false, true} {
		id := fmt.Sprintf("optional-%t", optional)
		a.Ask(protocol.AgentAsk{ID: id, Kind: protocol.AskPermission, Here: true, Optional: optional, Choices: []protocol.AgentChoice{{ID: "yes"}}})
	}
	a.End(false)
	if asks := a.Asks(); len(asks) != 1 || asks[0].ID != "optional-true" {
		t.Fatalf("after the turn there is %+v", asks)
	}
	wantCode(t, "answering it", a.Answer(context.Background(), protocol.AgentAnswerParams{AskID: "optional-true", Choice: "yes"}), "")
	if !r.get(func(r *remote) bool { return len(r.answered) == 1 }) {
		t.Error("the source has no answer")
	}
}

// A terminal that shows every ask itself is handed none.
func TestShownAsks(t *testing.T) {
	h, a, r, _ := start(t)
	a.Converse("one")
	a.Set(func(s *State) { s.Shown = true })
	a.Begin("t1")
	a.Ask(protocol.AgentAsk{ID: "q", Kind: protocol.AskPermission, Here: true, Choices: []protocol.AgentChoice{{ID: "yes"}}})
	if !a.Asks()[0].Here {
		t.Error("it cannot be answered here, as no client was there when it came")
	}
	h.Subscribe()()
	wantCode(t, "handing it back", a.HandBack("q"), "")
	if !a.Asks()[0].Here || !r.get(func(r *remote) bool { return len(r.back) == 0 }) {
		t.Errorf("handed back %v, and there is %+v", r.back, a.Asks())
	}
	wantCode(t, "answering it", a.Answer(context.Background(), protocol.AgentAnswerParams{AskID: "q", Choice: "yes"}), "")
}

// Messages wait while the source cannot send, and go on by themselves.
func TestQueueWaitsForSource(t *testing.T) {
	_, a, r, _ := start(t)
	a.Converse("one")
	a.Begin("t1")
	if queued, perr := a.Send(context.Background(), protocol.AgentSendParams{ID: "message-1", Text: "hello"}); perr != nil || !queued {
		t.Fatal(queued, perr)
	}
	a.Set(func(s *State) { s.Can = nil })
	a.End(false)
	time.Sleep(50 * time.Millisecond)
	if !r.get(func(r *remote) bool { return len(r.sent) == 0 }) {
		t.Error("it was sent while the source cannot")
	}
	a.Set(func(s *State) { s.Can = []protocol.AgentAbility{protocol.CanSend} })
	until(t, "it is sent", func() bool { return r.get(func(r *remote) bool { return len(r.sent) == 1 }) })
}

// A source can tell its conversation before it is one, with a view open. There
// may have been one between that had none to tell.
func TestSourceTellsAtOnce(t *testing.T) {
	for _, silent := range []bool{false, true} {
		t.Run(fmt.Sprintf("silent before %t", silent), func(t *testing.T) {
			_, a, r, _ := start(t)
			a.Converse("one")
			r.add("a", "first")
			v, s, _ := open(t, a)
			if silent {
				a.begin(a.key, true, func(*session.Session, *Agent) Source { return &remote{a: a} })
				until(t, "the view is empty", func() bool { return s.shows() })
			}
			// It goes on with an earlier one, so nothing tells of what it has.
			next := &remote{a: a, steps: []protocol.AgentStep{{ID: "b", Pos: 1, Kind: protocol.StepText, State: protocol.AgentDone}}}
			a.begin(a.key, true, func(*session.Session, *Agent) Source {
				a.Converse("two")
				_, perr := v.More(context.Background(), "1", 0)
				wantCode(t, "steps while there is no source", perr, protocol.ErrNotFound)
				time.Sleep(50 * time.Millisecond) // for the view to begin anew too early
				return next
			})
			until(t, "the view has the new one", func() bool { return s.shows("b") })
			next.add("c", "third")
			until(t, "it goes on", func() bool { return s.shows("b", "c") })
			if !r.get(func(r *remote) bool { return r.closed && r.watched == 0 }) {
				t.Errorf("the old source is closed: %t, and watched by %d", r.closed, r.watched)
			}
		})
	}
}

func TestQueueRetries(t *testing.T) {
	first := retryFirst
	retryFirst = 20 * time.Millisecond
	t.Cleanup(func() { retryFirst = first })
	_, a, r, _ := start(t)
	a.Converse("one")
	a.Begin("t1")
	r.mu.Lock()
	r.fail = ErrDialog
	r.mu.Unlock()
	for _, text := range []string{"one", "two"} {
		if queued, perr := a.Send(context.Background(), protocol.AgentSendParams{ID: "message-" + text, Text: text}); perr != nil || !queued {
			t.Fatal(queued, perr)
		}
	}
	a.End(false)
	time.Sleep(60 * time.Millisecond)
	if out, perr := a.TakeBack("message-one"); perr != nil || out.Text != "one" {
		t.Errorf("taking back what could not be sent: %+v, %v", out, perr)
	}
	r.mu.Lock()
	r.fail = nil
	r.mu.Unlock()
	until(t, "the other is sent", func() bool {
		return r.get(func(r *remote) bool { return slices.Equal(r.sent, []string{"two"}) })
	})
	wantCode(t, "what the source cannot do", a.Interrupt(context.Background(), "t1"), protocol.ErrInvalidRequest)
	wantCode(t, "a mode", a.SetMode(context.Background(), protocol.ModePlan), protocol.ErrInvalidRequest)
	wantCode(t, "a model", a.SetModel(context.Background(), "x", ""), protocol.ErrInvalidRequest)
	if _, perr := a.Commands(context.Background()); perr == nil || perr.Code != protocol.ErrInvalidRequest {
		t.Errorf("commands: %v", perr)
	}
}

func TestTasks(t *testing.T) {
	_, a, _, sess := start(t)
	a.Converse("one")
	for _, id := range []string{"a426ca98", "a426ff00", "7f0c", "a4"} {
		a.Task("Explore", protocol.AgentTask{ID: id, Type: protocol.TaskAgent, State: protocol.AgentRunning})
	}
	a.Task("my-plugin:Reviewer", protocol.AgentTask{ID: "19de77", Type: protocol.TaskAgent, State: protocol.AgentRunning})
	var names []string
	for _, agent := range sess.Info().Agents {
		names = append(names, agent.Name)
	}
	if want := []string{"explore-a426", "explore-a426f", "explore-7f0c", "explore-a4", "my-plugin-reviewer-19de"}; !slices.Equal(names, want) {
		t.Errorf("they are called %q", names)
	}
	for i := range 50 {
		id := fmt.Sprintf("b%d", i)
		a.Task("", protocol.AgentTask{ID: id, Type: protocol.TaskCommand, State: protocol.AgentRunning})
		a.Task("", protocol.AgentTask{ID: id, Type: protocol.TaskCommand, State: protocol.AgentDone, EndedAt: fmt.Sprintf("2026-01-01T00:%02d:00Z", i)})
	}
	tasks := a.Tasks()
	if len(tasks) != 25 || tasks[5].ID != "b30" {
		t.Errorf("there are %d tasks, the first that has ended is %q", len(tasks), tasks[5].ID)
	}
}

// What the program was doing ends with it, and what it said stays.
func TestEnd(t *testing.T) {
	_, a, r, sess := start(t)
	a.Converse("one")
	r.add("a", "first")
	a.Begin("t1")
	a.Task("Explore", protocol.AgentTask{ID: "a426", Type: protocol.TaskAgent, State: protocol.AgentRunning})
	_, s, _ := open(t, a)
	if queued, perr := a.Send(context.Background(), protocol.AgentSendParams{ID: "message-1", Text: "waits"}); perr != nil || !queued {
		t.Fatal(queued, perr)
	}
	sess.Input([]byte("exit\r"))
	until(t, "it is over", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		st := s.last.Status
		return st != nil && len(st.Can) == 0 && st.Now == nil
	})
	if info := sess.Info(); len(info.Agents) != 0 || !info.Readable {
		t.Errorf("the session is %+v", info)
	}
	if !s.shows("a") {
		t.Errorf("the view has %+v", s.steps)
	}
	// Nor is a message lost that waited. When another conversation begins, it was
	// not meant for that.
	s.mu.Lock()
	queue := s.last.Status.Queue
	s.mu.Unlock()
	if len(queue) != 1 || queue[0].Text != "waits" {
		t.Errorf("%+v waits", queue)
	}
	if out, perr := a.TakeBack("message-1"); perr != nil || out.Text != "waits" {
		t.Errorf("taking it back: %+v, %v", out, perr)
	}
}

// The conversation of a session names the files that it was sent, so they are
// there for as long as it is, and also for the next daemon.
func TestFilesStay(t *testing.T) {
	m := session.NewManager(termlog.Options{})
	t.Cleanup(m.Shutdown)
	argv, env := ptytest.Command(ptytest.Echo)
	s, perr := m.Create(protocol.SessionCreateParams{Cwd: t.TempDir(), Cols: 80, Rows: 24, Command: argv, Env: env})
	if perr != nil {
		t.Fatal(perr)
	}
	dir := filepath.Join(t.TempDir(), "sent")
	mine, gone := filepath.Join(dir, s.Info().ID, "a.png"), filepath.Join(dir, "s_gone", "b.png")
	for _, path := range []string{mine, gone} {
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte("x"), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	there := func(path string) bool { _, err := os.Stat(path); return err == nil }
	New(m, dir).Close()
	if !there(mine) || there(filepath.Dir(gone)) {
		t.Errorf("of a session that there is: %t, of one that is gone: %t", there(mine), there(filepath.Dir(gone)))
	}
	h := New(m, dir)
	t.Cleanup(h.Close)
	if _, perr := h.Agent(s.Info().ID); perr == nil {
		t.Fatal("there is an agent without a source")
	}
	if perr := m.Close(s.Info().ID); perr != nil {
		t.Fatal(perr)
	}
	until(t, "the files went with their session", func() bool { return !there(filepath.Dir(mine)) })
}

func TestTexts(t *testing.T) {
	for in, want := range map[string]string{
		"plain\ttext\n":              "plain\ttext\n",
		"\x1b[31mred\x1b[0m":         "\x1b[31mred\x1b[0m",
		"\x1b[2J\x1b[1;1Hx\x1b[?25l": "x",
		"\x1b]0;title\ax\x1b]8;;http://a\x1b\\link\x1b]8;;\x1b\\": "xlink",
		"10%\r20%\r30%\n":        "30%\n",
		"a\r\nb\r\n":             "a\nb\n",
		"ab\b\bc":                "c",
		"나\b다":                   "다",
		"bad \xff byte":          "bad \uFFFD byte",
		"bell\a null\x00 \u009b": "bell null ",
		"\x1b":                   "",
		"cut \x1b[3":             "cut ",
	} {
		if got := Clean(in); got != want {
			t.Errorf("%q becomes %q, want %q", in, got, want)
		}
	}
	if got := Plain("\x1b[31mred\x1b[0m"); got != "red" {
		t.Errorf("without colors it is %q", got)
	}
	text := strings.Repeat("한 줄\n", 5000)
	c := Cut(text, 1000, "ref")
	if c.Lines != 5000 || c.More != "ref" || len(c.Text) > 1000 || !strings.HasSuffix(c.Text, "한 줄") {
		t.Errorf("cut to %d bytes with %d lines", len(c.Text), c.Lines)
	}
	if c := Cut("", 10, "ref"); c.Lines != 0 || c.More != "" {
		t.Errorf("nothing becomes %+v", c)
	}
	var all strings.Builder
	big := strings.Repeat("가나다 abc\n", 100000)
	for at := 0; at >= 0; {
		var part string
		part, at = Part(big, at)
		if len(part) > MaxRead {
			t.Fatalf("a part of %d bytes", len(part))
		}
		all.WriteString(part)
	}
	if all.String() != big {
		t.Error("the parts are not the whole")
	}
}
