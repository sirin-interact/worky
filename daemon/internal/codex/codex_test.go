package codex_test

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/codex"
	"github.com/sirin-interact/worky/daemon/internal/codextest"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/session"
	"github.com/sirin-interact/worky/daemon/internal/termlog"
)

const waitLimit = 20 * time.Second

// The test binary is also the stand-in, when it is called codex.
func TestMain(m *testing.M) {
	if name := filepath.Base(os.Args[0]); name == "codex" || name == "codex.exe" {
		os.Exit(codextest.Main(os.Args[1:]))
	}
	if os.Getenv("WORKY_TEST_DAEMON") != "" {
		runDaemon()
	}
	code := m.Run()
	if programDir != "" {
		_ = os.RemoveAll(programDir)
	}
	os.Exit(code)
}

var programDir string

// program copies the test binary, once, to a file called codex.
var program = sync.OnceValues(func() (string, error) {
	dir, err := os.MkdirTemp("", "worky-codex-*")
	if err != nil {
		return "", err
	}
	programDir = dir
	path := filepath.Join(dir, "codex")
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	from, err := os.Open(os.Args[0])
	if err != nil {
		return "", err
	}
	defer from.Close()
	to, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o700)
	if err != nil {
		return "", err
	}
	defer to.Close()
	_, err = io.Copy(to, from)
	return path, err
})

type daemon struct {
	t        *testing.T
	home     string // Codex's directory
	work     string
	sessions *session.Manager
	hub      *agentview.Hub
	servers  *codex.Servers
	client   func() // one that can answer has left
}

// start makes a daemon with a client that can answer. The folder is one that
// Codex's user trusts.
func start(t *testing.T) *daemon {
	t.Helper()
	d := &daemon{t: t, home: t.TempDir(), work: t.TempDir()}
	if real, err := filepath.EvalSymlinks(d.work); err == nil {
		d.work = real
	}
	t.Setenv("CODEX_HOME", d.home)
	t.Setenv(codextest.EnvSpeed, "6")
	if err := codextest.Trust(d.home, d.work); err != nil {
		t.Fatal(err)
	}
	// Short, for the path of a socket.
	sockets, err := os.MkdirTemp("", "wk")
	if err != nil {
		t.Fatal(err)
	}
	d.servers = codex.NewServers(filepath.Join(sockets, "c"))
	d.sessions = session.NewManager(termlog.Options{})
	d.sessions.SetCodex(d.servers.Start)
	d.hub = agentview.New(d.sessions, filepath.Join(t.TempDir(), "sent"), d.servers.New)
	d.client = d.hub.Subscribe()
	t.Cleanup(func() {
		d.hub.Close()
		d.sessions.Shutdown()
		d.servers.Close()
		_ = os.RemoveAll(sockets)
	})
	return d
}

func (d *daemon) launch(env map[string]string, args ...string) *session.Session {
	d.t.Helper()
	path, err := program()
	if err != nil {
		d.t.Fatal(err)
	}
	s, perr := d.sessions.Create(protocol.SessionCreateParams{Cwd: d.work, Cols: 100, Rows: 30, Command: append([]string{path}, args...), Env: env})
	if perr != nil {
		d.t.Fatal(perr)
	}
	return s
}

// open waits until a session can be read, and opens it.
func (d *daemon) open(s *session.Session) *client {
	d.t.Helper()
	until(d.t, "the session can be read", func() bool { return s.Info().Readable })
	a, perr := d.hub.Agent(s.Info().ID)
	if perr != nil {
		d.t.Fatal(perr)
	}
	c := view(d.t, a, "")
	until(d.t, "messages can be sent", func() bool { return slices.Contains(c.now().Can, protocol.CanSend) })
	return c
}

func (d *daemon) screen(s *session.Session) string {
	screen := s.Look().Screen()
	if screen == nil {
		return ""
	}
	var lines []string
	for y := range screen.Rows {
		lines = append(lines, screen.Text(y))
	}
	return strings.Join(lines, "\n")
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(waitLimit); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("waited in vain until %s", what)
		}
	}
}

// client keeps what an app would, from the first answer and the events.
type client struct {
	t *testing.T
	a *agentview.Agent
	v *agentview.View

	mu      sync.Mutex
	status  *protocol.AgentStatus
	steps   map[string]protocol.AgentStep
	tasks   map[string]protocol.AgentTask
	outputs map[string]string
	ended   map[string]bool
	before  string
	resets  int
}

func view(t *testing.T, a *agentview.Agent, agent string) *client {
	t.Helper()
	c := &client{t: t, a: a, steps: map[string]protocol.AgentStep{}, tasks: map[string]protocol.AgentTask{}, outputs: map[string]string{}, ended: map[string]bool{}}
	v, out, perr := a.Open(context.Background(), 1, agent, 0, c.take)
	if perr != nil {
		t.Fatalf("open: %v", perr)
	}
	c.v = v
	t.Cleanup(v.Close)
	c.mu.Lock()
	c.status, c.before = out.Status, out.Before
	for _, s := range out.Steps {
		c.steps[s.ID] = s
	}
	for _, task := range out.Tasks {
		c.tasks[task.ID] = task
	}
	c.mu.Unlock()
	v.Start()
	return c
}

func (c *client) take(event string, data any) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch d := data.(type) {
	case protocol.AgentChanged:
		if d.Reset {
			c.resets++
			c.steps, c.tasks, c.before = map[string]protocol.AgentStep{}, map[string]protocol.AgentTask{}, d.Before
		}
		if d.Status != nil {
			c.status = d.Status
		}
		for _, s := range d.Steps {
			if was, ok := c.steps[s.ID]; ok && was.Pos != s.Pos {
				c.t.Errorf("%s moved from %v to %v", s.ID, was.Pos, s.Pos)
			}
			c.steps[s.ID] = s
		}
		for _, a := range d.Append {
			s, ok := c.steps[a.ID]
			if !ok || s.Text == nil {
				c.t.Errorf("a piece of text for %q, which is not there", a.ID)
				continue
			}
			text := *s.Text
			text.Text += a.Text
			s.Text = &text
			c.steps[a.ID] = s
		}
		for _, t := range d.Tasks {
			c.tasks[t.ID] = t
		}
		for _, id := range d.Gone {
			delete(c.steps, id)
			delete(c.tasks, id)
		}
	case protocol.AgentOutput:
		c.outputs[d.ID] += d.Text
		c.ended[d.ID] = c.ended[d.ID] || d.Ended
	}
	return 0
}

func (c *client) now() protocol.AgentStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	return *c.status
}

// list returns the steps in their order, each in one line.
func (c *client) list() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	steps := make([]protocol.AgentStep, 0, len(c.steps))
	for _, s := range c.steps {
		if !s.Quiet {
			steps = append(steps, s)
		}
	}
	slices.SortFunc(steps, func(a, b protocol.AgentStep) int { return cmp.Compare(a.Pos, b.Pos) })
	out := make([]string, len(steps))
	for i, s := range steps {
		out[i] = line(s)
	}
	return out
}

func line(s protocol.AgentStep) string {
	out := string(s.Kind) + " " + string(s.State)
	if s.Tool != nil {
		out += fmt.Sprintf(" %s %s(%s)", s.Tool.Type, s.Tool.Name, s.Tool.What)
	}
	if s.Text != nil {
		text, _, _ := strings.Cut(s.Text.Text, "\n")
		out += " " + text
	}
	return out
}

func (c *client) find(ok func(protocol.AgentStep) bool) (protocol.AgentStep, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range c.steps {
		if ok(s) {
			return s, true
		}
	}
	return protocol.AgentStep{}, false
}

// send sends a message, and returns the ID it was sent with.
func (c *client) send(text string, now bool) string {
	c.t.Helper()
	id := agentview.NewID("m_")
	if _, perr := c.a.Send(context.Background(), protocol.AgentSendParams{ID: id, Text: text, Now: now}); perr != nil {
		c.t.Fatalf("send %q: %v", text, perr)
	}
	return id
}

func (c *client) idle() {
	c.t.Helper()
	until(c.t, "the turn is over", func() bool { return c.now().Now == nil && len(c.now().Queue) == 0 })
}

// idleTurn waits for the end of the turn alone.
func (c *client) idleTurn() {
	c.t.Helper()
	until(c.t, "no turn goes on", func() bool { _, working := c.a.Working(); return !working })
}

// says waits for a text of the agent's.
func (c *client) says(text string) {
	c.t.Helper()
	for end := time.Now().Add(waitLimit); ; time.Sleep(10 * time.Millisecond) {
		if _, ok := c.find(func(s protocol.AgentStep) bool {
			return s.Kind == protocol.StepText && s.State == protocol.AgentDone && s.Text != nil && strings.Contains(s.Text.Text, text)
		}); ok {
			return
		}
		if time.Now().After(end) {
			c.t.Fatalf("Codex does not say %q; there is\n%s", text, strings.Join(c.list(), "\n"))
		}
	}
}

func (c *client) ask(kind protocol.AgentAskKind) protocol.AgentAsk {
	c.t.Helper()
	var found protocol.AgentAsk
	until(c.t, "there is an ask of the kind "+string(kind), func() bool {
		for _, a := range c.now().Asks {
			if a.Kind == kind {
				found = a
				return true
			}
		}
		return false
	})
	return found
}

func (c *client) answer(p protocol.AgentAnswerParams) {
	c.t.Helper()
	if perr := c.a.Answer(context.Background(), p); perr != nil {
		c.t.Fatalf("answer: %v", perr)
	}
}

func show(v any) string {
	data, _ := json.MarshalIndent(v, "", " ")
	return string(data)
}

func TestWork(t *testing.T) {
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	c.send("work", false)
	c.says("Refunds take an")
	c.idle()
	want := []string{
		"prompt done work",
		"thinking done **Looking at refunds** They are in one file, as it seems.",
		"text done I will look at how refunds work first.",
		"tool done read Read(src/refunds/RefundForm.tsx)",
		"tool done read Read(src/refunds/refund.ts)",
		"tool done edit Edit(src/refunds/refund.ts)",
		"tool done todos Update Todos(Choose between all and a part)",
		"tool done command Run(pnpm test refunds --reporter=verbose)",
		"text done Refunds take an **amount** and a `reason` now.",
	}
	if got := c.list(); !slices.Equal(got, want) {
		t.Fatalf("the steps are\n%s", strings.Join(got, "\n"))
	}
	edit, _ := c.find(func(s protocol.AgentStep) bool { return s.Tool != nil && s.Tool.Type == protocol.ToolEdit })
	if edit.Tool.Added != 3 || edit.Tool.Removed != 1 || !strings.HasPrefix(edit.Tool.Patch.Text, "@@ -21,3 +21,5 @@\n") {
		t.Errorf("the edit is %s", show(edit))
	}
	ran, _ := c.find(func(s protocol.AgentStep) bool { return s.Tool != nil && s.Tool.Type == protocol.ToolCommand })
	if ran.Tool.ExitCode == nil || *ran.Tool.ExitCode != 0 || !strings.Contains(ran.Tool.Output.Text, "Tests  13 passed") || ran.Tool.Input.Text != "pnpm test refunds --reporter=verbose" {
		t.Errorf("the command is %s", show(ran))
	}
	st := c.now()
	if st.Model != "gpt-6-luna" || st.Effort != "low" || st.Mode == nil || *st.Mode != protocol.ModeSandbox || st.Context == nil || st.Context.Tokens < 12000 {
		t.Errorf("the status is %s", show(st))
	}
	// Another view of the same has the same steps.
	if got := view(t, c.a, "").list(); !slices.Equal(got, want) {
		t.Errorf("a second view has\n%s", strings.Join(got, "\n"))
	}
	until(t, "the terminal shows it as well", func() bool { return strings.Contains(d.screen(s), "Refunds take an") })
	if info := s.Info(); info.Model != "gpt-6-luna" || info.State == nil || *info.State != protocol.StateDone {
		t.Errorf("the session is %s", show(info))
	}
}
