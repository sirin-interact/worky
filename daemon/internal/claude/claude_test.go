package claude_test

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/claude"
	"github.com/sirin-interact/worky/daemon/internal/claudetest"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/session"
	"github.com/sirin-interact/worky/daemon/internal/termlog"
)

const waitLimit = 20 * time.Second

// The test binary is also the stand-in, when it is called claude, and what the
// daemon has Claude run at its start.
func TestMain(m *testing.M) {
	if name := filepath.Base(os.Args[0]); name == "claude" || name == "claude.exe" {
		os.Exit(claudetest.Main(os.Args[1:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "report" {
		var input struct {
			ID    string `json:"session_id"`
			Model string `json:"model"`
		}
		_ = json.NewDecoder(os.Stdin).Decode(&input)
		body, _ := json.Marshal(protocol.Report{Conversation: &input.ID, Model: &input.Model})
		if resp, err := http.Post(os.Getenv("WORKY_REPORT"), "application/json", bytes.NewReader(body)); err == nil {
			resp.Body.Close()
		}
		os.Exit(0)
	}
	code := m.Run()
	if programDir != "" {
		// Windows lets go of a program a moment after it has ended.
		for end := time.Now().Add(5 * time.Second); os.RemoveAll(programDir) != nil && time.Now().Before(end); {
			time.Sleep(50 * time.Millisecond)
		}
	}
	os.Exit(code)
}

var programDir string

// program copies the test binary, once, to a file called claude.
var program = sync.OnceValues(func() (string, error) {
	dir, err := os.MkdirTemp("", "worky-standin-*")
	if err != nil {
		return "", err
	}
	programDir = dir
	path := filepath.Join(dir, "claude")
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
	home     string // Claude's directory
	work     string
	sessions *session.Manager
	hub      *agentview.Hub
	url      string
	// calls has what the hooks were answered, by their events.
	mu    sync.Mutex
	slow  time.Duration // how long the daemon takes for a hook
	calls map[string]int
}

func start(t *testing.T) *daemon {
	t.Helper()
	d := &daemon{t: t, home: t.TempDir(), work: t.TempDir(), calls: make(map[string]int)}
	t.Setenv("CLAUDE_CONFIG_DIR", d.home)
	t.Setenv("CLAUDE_CODE_TMPDIR", t.TempDir())
	t.Setenv(claudetest.EnvSpeed, "6")
	d.sessions = session.NewManager(termlog.Options{})
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/report/{key}", func(w http.ResponseWriter, r *http.Request) {
		var body protocol.Report
		_ = json.NewDecoder(r.Body).Decode(&body)
		_ = d.sessions.Report(r.PathValue("key"), body)
	})
	mux.HandleFunc("POST /v1/hook", func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		slow := d.slow
		d.mu.Unlock()
		time.Sleep(slow)
		d.hub.ServeHTTP(w, r)
	})
	srv := httptest.NewServer(mux)
	d.url = srv.URL
	d.sessions.SetReporting(srv.URL+"/v1/report/", os.Args[0])
	d.sessions.SetHooks(srv.URL+"/v1/hook", claude.Works)
	d.hub = agentview.New(d.sessions, filepath.Join(t.TempDir(), "sent"), claude.New)
	t.Cleanup(func() {
		d.hub.Close()
		d.sessions.Shutdown()
		srv.CloseClientConnections()
		srv.Close()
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
// record returns what Claude has written down of the conversation of a session.
func (d *daemon) record(s *session.Session) string {
	d.t.Helper()
	files, _ := filepath.Glob(filepath.Join(d.home, "projects", "*", s.Info().Conversation+".jsonl"))
	if len(files) != 1 {
		d.t.Fatalf("the conversation is in %q", files)
	}
	raw, err := os.ReadFile(files[0])
	if err != nil {
		d.t.Fatal(err)
	}
	return string(raw)
}

func (d *daemon) open(s *session.Session) *client {
	d.t.Helper()
	until(d.t, "the session can be read", func() bool { return s.Info().Readable })
	a, perr := d.hub.Agent(s.Info().ID)
	if perr != nil {
		d.t.Fatal(perr)
	}
	return view(d.t, a, "")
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
	events  int
	bytes   int // of all events
	wrong   []string
	each    func(st *protocol.AgentStatus, steps []protocol.AgentStep) // after every event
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
	c.events++
	raw, _ := json.Marshal(data)
	c.bytes += len(raw)
	if len(raw) > 900<<10 {
		c.wrong = append(c.wrong, fmt.Sprintf("a message of %d bytes", len(raw)))
	}
	if event == protocol.EventAgentOutput {
		o := data.(protocol.AgentOutput)
		if o.Skipped {
			c.outputs[o.ID] = ""
		}
		c.outputs[o.ID] += o.Text
		c.ended[o.ID] = c.ended[o.ID] || o.Ended
		return 0
	}
	e := data.(protocol.AgentChanged)
	if e.Reset {
		c.resets++
		clear(c.steps)
		clear(c.tasks)
		c.before = e.Before
	}
	if e.Status != nil {
		c.status = e.Status
	}
	for _, s := range e.Steps {
		if was, ok := c.steps[s.ID]; ok && was.Pos != s.Pos {
			c.wrong = append(c.wrong, fmt.Sprintf("step %s moved from %v to %v", s.ID, was.Pos, s.Pos))
		}
		c.steps[s.ID] = s
	}
	for _, more := range e.Append {
		s, ok := c.steps[more.ID]
		if !ok || s.Text == nil {
			c.wrong = append(c.wrong, "text for an unknown step")
			continue
		}
		text := *s.Text
		text.Text += more.Text
		s.Text = &text
		c.steps[more.ID] = s
	}
	for _, t := range e.Tasks {
		c.tasks[t.ID] = t
	}
	for _, id := range e.Gone {
		delete(c.steps, id)
		delete(c.tasks, id)
	}
	if c.each != nil {
		c.each(c.status, c.inOrder())
	}
	return 0
}

// inOrder returns the steps. The caller holds c.mu.
func (c *client) inOrder() []protocol.AgentStep {
	var steps []protocol.AgentStep
	for _, s := range c.steps {
		steps = append(steps, s)
	}
	slices.SortFunc(steps, func(a, b protocol.AgentStep) int { return cmp.Compare(a.Pos, b.Pos) })
	return steps
}

func (c *client) now() (*protocol.AgentStatus, []protocol.AgentStep, []protocol.AgentTask) {
	c.mu.Lock()
	defer c.mu.Unlock()
	steps := c.inOrder()
	var tasks []protocol.AgentTask
	for _, t := range c.tasks {
		tasks = append(tasks, t)
	}
	slices.SortFunc(tasks, func(a, b protocol.AgentTask) int { return cmp.Compare(a.StartedAt+a.ID, b.StartedAt+b.ID) })
	return c.status, steps, tasks
}

// brief writes steps as short lines.
func brief(steps []protocol.AgentStep) (out []string) {
	for _, s := range steps {
		line := string(s.Kind) + " " + string(s.State)
		if s.Title != "" {
			line += " " + s.Title
		}
		if t := s.Tool; t != nil {
			line += " " + t.Name + " " + t.What
			if t.ExitCode != nil {
				line += fmt.Sprintf(" =%d", *t.ExitCode)
			}
			if t.Count != nil {
				line += fmt.Sprintf(" #%d", *t.Count)
			}
			if t.Added+t.Removed > 0 {
				line += fmt.Sprintf(" +%d-%d", t.Added, t.Removed)
			}
		}
		if s.Text != nil {
			line += " " + strings.ReplaceAll(strings.TrimSpace(s.Text.Text), "\n", "|")
		}
		out = append(out, strings.TrimSpace(line))
	}
	return out
}

func (c *client) wait(what string, ok func(st *protocol.AgentStatus, steps []protocol.AgentStep, tasks []protocol.AgentTask) bool) {
	c.t.Helper()
	for end := time.Now().Add(waitLimit); !ok(c.now()); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			st, steps, tasks := c.now()
			raw, _ := json.Marshal(st)
			more, _ := json.Marshal(tasks)
			c.t.Fatalf("waited in vain until %s\n%s\n%s\n%s", what, strings.Join(brief(steps), "\n"), raw, more)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.wrong) > 0 {
		c.t.Fatalf("until %s: %s", what, strings.Join(c.wrong, "; "))
	}
}

func (c *client) idle() {
	c.t.Helper()
	c.wait("it is idle", func(st *protocol.AgentStatus, _ []protocol.AgentStep, _ []protocol.AgentTask) bool {
		_, works := c.a.Working()
		return !works && (st.Now == nil || st.Now.Turn == "")
	})
}

func (c *client) working() (turn string) {
	c.t.Helper()
	c.wait("it works", func(st *protocol.AgentStatus, _ []protocol.AgentStep, _ []protocol.AgentTask) bool {
		if st.Now != nil {
			turn = st.Now.Turn
		}
		return turn != ""
	})
	return turn
}

var sends int

func (c *client) trySend(p protocol.AgentSendParams) (bool, *protocol.Error) {
	if p.ID == "" {
		sends++
		p.ID = fmt.Sprintf("message-%d", sends)
	}
	return c.a.Send(context.Background(), p)
}

func (c *client) send(text string) {
	c.t.Helper()
	queued, perr := c.trySend(protocol.AgentSendParams{Text: text})
	if perr != nil || queued {
		c.t.Fatalf("sending %.40q: queued %v, %v", text, queued, perr)
	}
}

// says waits for a line among the steps.
func (c *client) says(line string) {
	c.t.Helper()
	c.wait("there is "+line, func(_ *protocol.AgentStatus, steps []protocol.AgentStep, _ []protocol.AgentTask) bool {
		return slices.ContainsFunc(brief(steps), func(l string) bool { return strings.HasPrefix(l, line) })
	})
}

// again compares the view with one that is opened now.
func (c *client) again() {
	c.t.Helper()
	fresh := func() []string {
		other := view(c.t, c.a, "")
		defer other.v.Close()
		_, steps, _ := other.now()
		return brief(steps)
	}
	var want, got []string
	for end := time.Now().Add(6 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		_, steps, _ := c.now()
		if want, got = fresh(), brief(steps); len(got) > len(want) {
			got = got[len(got)-len(want):] // one that is opened now has the last ones
		}
		if slices.Equal(want, got) {
			return
		}
	}
	at := 0
	for at < len(got) && at < len(want) && got[at] == want[at] {
		at++
	}
	from := max(0, at-3)
	c.t.Errorf("from step %d the view has\n%s\nand a new one\n%s", from, strings.Join(got[min(from, len(got)):min(from+8, len(got))], "\n"),
		strings.Join(want[min(from, len(want)):min(from+8, len(want))], "\n"))
}

func TestTurn(t *testing.T) {
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	c.send("work")
	turn := c.working()
	c.says("tool running Bash pnpm test refunds")
	if _, steps, _ := c.now(); true {
		id := steps[len(steps)-1].ID
		out, started, perr := c.v.Follow(id)
		if perr != nil {
			t.Fatal(perr)
		}
		c.mu.Lock()
		c.outputs[id] = out.Text
		c.mu.Unlock()
		started()
		until(t, "there is output", func() bool {
			c.mu.Lock()
			defer c.mu.Unlock()
			return strings.Contains(c.outputs[id], "\x1b[32m✓\x1b[39m refund.test.ts")
		})
		until(t, "the output ends", func() bool {
			c.mu.Lock()
			defer c.mu.Unlock()
			return c.ended[id]
		})
	}
	c.says("text done Refunds take")
	c.idle()
	want := []string{
		"prompt done work",
		"text done I will look at how refunds work first.",
		"thinking done",
		"tool done Read src/refunds/RefundForm.tsx",
		"tool done Read src/refunds/refund.ts",
		"tool done Update src/refunds/refund.ts +3-1",
		"tool done Update Todos",
		"tool done Bash pnpm test refunds --reporter=verbose =0",
		"text done Refunds take an **amount** and a `reason` now.||- all of it|- a part of it",
	}
	c.wait("all is settled", func(_ *protocol.AgentStatus, steps []protocol.AgentStep, _ []protocol.AgentTask) bool {
		return slices.Equal(brief(steps), want)
	})
	c.again()
	_, steps, _ := c.now()
	if ms := steps[2].Ms; ms < 1000 {
		t.Errorf("it thought for %d ms", ms)
	}
	if todos := steps[6].Tool.Todos; len(todos) != 4 || todos[2].State != protocol.AgentTodoDoing {
		t.Errorf("the list is %v", todos)
	}
	if patch := steps[5].Tool.Patch; patch == nil || !strings.HasPrefix(patch.Text, "@@ -21,3 +21,5 @@\n export") {
		t.Errorf("the patch is %+v", patch)
	}
	if out := steps[7].Tool.Output; out == nil || !strings.Contains(out.Text, "13 passed") {
		t.Errorf("the output is %+v", out)
	}
	if perr := c.a.Interrupt(context.Background(), turn); perr == nil || perr.Code != protocol.ErrConflict {
		t.Errorf("ending a turn that is over: %v", perr)
	}
	if st, _, _ := c.now(); st.Context == nil || st.Context.Tokens == 0 || st.Mode == nil || *st.Mode != protocol.ModeAsk || st.Model != "claude-opus-5-6" || st.Effort != "high" {
		t.Errorf("the status is %+v", st)
	}
	if got := s.Info().State; got == nil || *got != protocol.StateDone {
		t.Errorf("the session is %v", got)
	}
}

// The output of a session that nobody has open is held back at first, and a
// message has to wait for the screen.
func TestFirstMessage(t *testing.T) {
	d := start(t)
	d.sessions.SetHold(time.Second)
	c := d.open(d.launch(nil))
	c.send("at once")
	c.says("text done You said:|at once")
}
