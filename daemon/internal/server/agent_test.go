package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/ptytest"
	"github.com/sirin-interact/worky/daemon/internal/session"
	"github.com/sirin-interact/worky/daemon/internal/termlog"
)

// parrot is a source with one step that repeats what is sent.
type parrot struct {
	a     *agentview.Agent
	mu    sync.Mutex
	n     int
	heard []string
	back  chan string
}

func (p *parrot) History(context.Context, string, string, int) (agentview.Page, error) {
	return agentview.Page{Steps: []protocol.AgentStep{{ID: "s0", Pos: 1, Kind: protocol.StepNotice, State: protocol.AgentDone}}}, nil
}
func (p *parrot) Watch(string) (string, func(), error) { return "1", func() {}, nil }
func (p *parrot) Read(context.Context, string) (string, string, error) {
	return "", "", agentview.ErrNotFound
}
func (p *parrot) Close() {}
func (p *parrot) Send(_ context.Context, m agentview.Message) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.n++
	p.a.Settle("", "", protocol.AgentStep{ID: m.ID, Pos: float64(p.n + 1), Kind: protocol.StepPrompt, State: protocol.AgentDone, Text: agentview.Cut(m.Text, 100, "")})
	return nil
}
func (p *parrot) Answer(context.Context, protocol.AgentAsk, protocol.AgentAnswerParams) error {
	return nil
}
func (p *parrot) HandBack(ask string) { p.back <- ask }
func (p *parrot) Hook(w http.ResponseWriter, _ *http.Request, body io.Reader) {
	data, _ := io.ReadAll(body)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.heard = append(p.heard, string(data))
	_, _ = w.Write([]byte("{}"))
}

func TestAgentView(t *testing.T) {
	workDir := t.TempDir()
	opts := testOptions(t, termlog.Options{})
	bird := &parrot{back: make(chan string, 10)}
	opts.Agents = agentview.New(opts.Sessions, t.TempDir(), func(_ *session.Session, a *agentview.Agent) agentview.Source {
		bird.a = a
		a.Set(func(s *agentview.State) { s.Can = []protocol.AgentAbility{protocol.CanSend, protocol.CanSendFiles} })
		a.Converse("one")
		return bird
	})
	t.Cleanup(opts.Agents.Close)
	d := serveTestDaemon(t, workDir, opts)
	c := connect(t, d)

	argv, env := ptytest.Command(ptytest.Echo)
	var created protocol.SessionResult
	c.mustCall(protocol.MethodSessionCreate, protocol.SessionCreateParams{Cwd: workDir, Cols: 80, Rows: 24, Command: argv, Env: env}, &created)
	id := created.Session.ID
	c.waitEvent(protocol.EventSessionUpdated, func(data json.RawMessage) bool {
		var now protocol.SessionResult
		return json.Unmarshal(data, &now) == nil && now.Session.Readable
	})
	c.mustCall(protocol.MethodAgentSubscribe, nil, nil)
	var out protocol.AgentOpenResult
	c.mustCall(protocol.MethodAgentOpen, protocol.AgentOpenParams{SessionID: id}, &out)
	if len(out.Steps) != 1 || out.Status == nil || out.Status.Conversation != "one" || out.Files == "" {
		t.Fatalf("it opens with %+v", out)
	}

	// Messages that are sent at once keep their order.
	for _, name := range []string{"aaaaaaaa", "bbbbbbbb", "cccccccc"} {
		c.mustCall(protocol.MethodAgentSend, protocol.AgentSendParams{SessionID: id, ID: name, Text: name}, nil)
	}
	var order []string
	c.waitEvent(protocol.EventAgentChanged, func(data json.RawMessage) bool {
		var e protocol.AgentChanged
		if json.Unmarshal(data, &e) != nil || e.View != out.View {
			t.Errorf("an event for another view: %s", data)
		}
		for _, s := range e.Steps {
			order = append(order, s.ID)
		}
		return len(order) >= 3
	})
	if got := strings.Join(order, " "); got != "aaaaaaaa bbbbbbbb cccccccc" {
		t.Errorf("they came as %s", got)
	}

	wantError(t, "a view that is not there", c.call(protocol.MethodAgentMore, protocol.AgentMoreParams{View: 99, Before: "1"}, nil), protocol.ErrNotFound)
	wantError(t, "a session that is not there", c.call(protocol.MethodAgentOpen, protocol.AgentOpenParams{SessionID: "s_none"}, nil), protocol.ErrNotFound)
	wantError(t, "interrupting", c.call(protocol.MethodAgentInterrupt, protocol.AgentInterruptParams{SessionID: id, Turn: "x"}, nil), protocol.ErrInvalidRequest)
	wantError(t, "a text that is not there", c.call(protocol.MethodAgentRead, protocol.AgentReadParams{SessionID: id, Ref: "x"}, nil), protocol.ErrNotFound)
	c.mustCall(protocol.MethodAgentClose, protocol.AgentViewParams{View: out.View}, nil)
	for range maxViews {
		c.mustCall(protocol.MethodAgentOpen, protocol.AgentOpenParams{SessionID: id}, nil)
	}
	wantError(t, "too many views", c.call(protocol.MethodAgentOpen, protocol.AgentOpenParams{SessionID: id}, nil), protocol.ErrLimit)

	// The asks go to the terminal when the client is gone.
	if !bird.a.Ask(protocol.AgentAsk{ID: "q", Kind: protocol.AskPermission, Here: true}) {
		t.Fatal("the ask is not held")
	}
	c.ws.CloseNow()
	if back := <-bird.back; back != "q" {
		t.Errorf("handed back %q", back)
	}
}

func TestHookEndpoint(t *testing.T) {
	workDir := t.TempDir()
	opts := testOptions(t, termlog.Options{})
	// The hub makes them on its own time.
	var mu sync.Mutex
	birds := make(map[string]*parrot)
	opts.Agents = agentview.New(opts.Sessions, "", func(s *session.Session, a *agentview.Agent) agentview.Source {
		bird := &parrot{a: a}
		mu.Lock()
		defer mu.Unlock()
		birds[s.Info().ID] = bird
		return bird
	})
	t.Cleanup(opts.Agents.Close)
	handler := New(opts)
	start := func() *session.Session {
		argv, env := ptytest.Command(ptytest.Echo)
		s, perr := opts.Sessions.Create(protocol.SessionCreateParams{Cwd: workDir, Cols: 80, Rows: 24, Command: argv, Env: env})
		if perr != nil {
			t.Fatal(perr)
		}
		return s
	}
	mine, other := start(), start()
	for _, tc := range []struct {
		name, addr, origin, auth string
		status                   int
	}{
		{"mine", "127.0.0.1:5555", "", "Bearer " + mine.Key(), http.StatusOK},
		{"from another machine", "192.0.2.1:5555", "", "Bearer " + mine.Key(), http.StatusUnauthorized},
		{"from a page", "127.0.0.1:5555", "http://tauri.localhost", "Bearer " + mine.Key(), http.StatusUnauthorized},
		{"no key", "[::1]:5555", "", "", http.StatusUnauthorized},
		{"the daemon's token", "127.0.0.1:5555", "", "Bearer " + testToken, http.StatusNotFound},
		{"half a key", "127.0.0.1:5555", "", "Bearer " + mine.Key()[:4], http.StatusNotFound},
	} {
		req := httptest.NewRequest(http.MethodPost, "/v1/hook", strings.NewReader(tc.name))
		req.RemoteAddr = tc.addr
		req.Header.Set("Origin", tc.origin)
		req.Header.Set("Authorization", tc.auth)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Errorf("%s: %d, want %d", tc.name, w.Code, tc.status)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if bird := birds[mine.Info().ID]; bird == nil || len(bird.heard) != 1 || bird.heard[0] != "mine" {
		t.Errorf("my session heard %+v", bird)
	}
	if bird := birds[other.Info().ID]; bird != nil && len(bird.heard) != 0 {
		t.Errorf("the other session heard %q", bird.heard)
	}
}
