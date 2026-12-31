package agentview

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/sirin-interact/worky/daemon/internal/guard"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/session"
)

// Hub has the agents of all sessions.
type Hub struct {
	sessions  *session.Manager
	dir       string
	factories []Factory
	ctx       context.Context
	cancel    context.CancelFunc
	worker    sync.WaitGroup
	leave     func()

	// syncMu is held while an agent is brought in line with its session.
	syncMu sync.Mutex

	mu      sync.Mutex
	agents  map[string]*Agent // by the session's ID
	clients int               // that can answer
	dirty   map[string]bool   // sessions to look at
	wake    chan struct{}
}

// New returns a Hub for the sessions there are and will be. dir is where the
// files go that clients send to the agents. They stay for as long as their
// session, whose conversation names them. The factories are asked in their order.
func New(sessions *session.Manager, dir string, factories ...Factory) *Hub {
	tidy(sessions, dir)
	h := &Hub{
		sessions: sessions, dir: dir, factories: factories, agents: make(map[string]*Agent),
		dirty: make(map[string]bool), wake: make(chan struct{}, 1),
	}
	h.ctx, h.cancel = context.WithCancel(context.Background())
	// An event is told under a lock of the manager's, so it is only noted.
	h.leave = sessions.Subscribe(func(_ string, data any) {
		switch data := data.(type) {
		case protocol.SessionResult:
			h.look(data.Session.ID)
		case protocol.SessionIDParams:
			h.look(data.SessionID)
		}
	})
	sessions.OnTyped(h.look)
	for _, s := range sessions.List() {
		h.look(s.ID)
	}
	h.worker.Go(h.work)
	return h
}

// Close ends every agent.
func (h *Hub) Close() {
	h.leave()
	h.cancel()
	h.worker.Wait()
	h.mu.Lock()
	agents := h.agents
	h.agents = nil
	h.mu.Unlock()
	for _, a := range agents {
		a.close()
	}
}

// tidy removes the files of sessions that are gone. A daemon can have ended
// before it did, and not every session outlives one.
func tidy(sessions *session.Manager, dir string) {
	if dir == "" {
		return
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if _, ok := sessions.Get(e.Name()); !ok {
			_ = os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
}

func (h *Hub) look(id string) {
	h.mu.Lock()
	h.dirty[id] = true
	h.mu.Unlock()
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

func (h *Hub) work() {
	for {
		select {
		case <-h.ctx.Done():
			return
		case <-h.wake:
		}
		h.mu.Lock()
		dirty := h.dirty
		h.dirty = make(map[string]bool)
		h.mu.Unlock()
		for id := range dirty {
			guard.Do("the agent of a session", func() { h.bring(id) })
		}
	}
}

// SessionWatcher is a source that wants to know when something about its
// session has changed.
type SessionWatcher interface{ SessionChanged() }

// bring brings the agent of a session in line with it, and returns it, or nil.
func (h *Hub) bring(id string) *Agent {
	h.syncMu.Lock()
	defer h.syncMu.Unlock()
	h.mu.Lock()
	a, open := h.agents[id], h.agents != nil
	h.mu.Unlock()
	if !open {
		return nil
	}
	sess, ok := h.sessions.Get(id)
	if !ok {
		if a != nil {
			h.mu.Lock()
			delete(h.agents, id)
			h.mu.Unlock()
			a.close()
			if h.dir != "" {
				_ = os.RemoveAll(h.dir + string(os.PathSeparator) + id)
			}
		}
		return nil
	}
	key, info := sess.Key(), sess.Info()
	runs := info.Status == protocol.StatusRunning
	if a == nil {
		a = newAgent(h, sess)
		h.mu.Lock()
		h.agents[id] = a
		h.mu.Unlock()
		a.begin(key, runs, h.make)
	}
	a.mu.Lock()
	again, over, src := a.key != key, a.runs && !runs, a.src
	a.mu.Unlock()
	switch {
	case again:
		a.begin(key, runs, h.make)
	case over:
		a.ended()
		fallthrough
	default:
		if w, ok := src.(SessionWatcher); ok {
			w.SessionChanged()
		}
	}
	return a
}

// make asks the factories for a source.
func (h *Hub) make(s *session.Session, a *Agent) Source {
	for _, f := range h.factories {
		if src := f(s, a); src != nil {
			return src
		}
	}
	return nil
}

// Agent returns the agent of a session.
func (h *Hub) Agent(id string) (*Agent, *protocol.Error) {
	if _, ok := h.sessions.Get(id); !ok {
		return nil, protocol.Errorf(protocol.ErrNotFound, "no session %q", id)
	}
	h.mu.Lock()
	a := h.agents[id]
	h.mu.Unlock()
	if a == nil || a.source() == nil { // it may just be made
		a = h.bring(id)
	}
	if a == nil || a.source() == nil {
		return nil, protocol.Errorf(protocol.ErrNotFound, "the session has no agent that can be shown")
	}
	return a, nil
}

func (h *Hub) answering() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.clients > 0
}

// Subscribe counts a client that can answer, until leave is called. When the
// last one is gone, the terminals have to ask.
func (h *Hub) Subscribe() (leave func()) {
	h.mu.Lock()
	h.clients++
	h.mu.Unlock()
	return sync.OnceFunc(func() {
		h.mu.Lock()
		h.clients--
		var agents []*Agent
		if h.clients == 0 {
			for _, a := range h.agents {
				agents = append(agents, a)
			}
		}
		h.mu.Unlock()
		for _, a := range agents {
			_ = a.HandBack("")
		}
	})
}

// ServeHTTP takes the calls of the agents' hooks: from this machine, by the
// key of a session in its header, and about that session only. A hook never
// fails for its agent, who shows its user what goes wrong here.
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || key == "" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	sess, ok := h.sessions.ByKey(key)
	if !ok {
		http.Error(w, "no such session", http.StatusNotFound)
		return
	}
	id := sess.Info().ID
	h.mu.Lock()
	a := h.agents[id]
	h.mu.Unlock()
	if a != nil {
		a.mu.Lock()
		if a.key != key {
			a.mu.Unlock()
			a = nil
		} else {
			a.mu.Unlock()
		}
	}
	if a == nil {
		a = h.bring(id)
	}
	if a != nil {
		if hooks, ok := a.source().(HookReceiver); ok {
			if !guard.Do("a hook", func() { hooks.Hook(w, r, r.Body) }) {
				slog.Warn("a hook was dropped", "session", id)
			}
			return
		}
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 1<<20))
}
