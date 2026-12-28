package orchestration

import (
	"context"
	"crypto/rand"
	"fmt"
	"net"
	"slices"
	"strings"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// A worker grant has no access to the daemon's normal RPC surface. It is
// issued before spawn, not persisted, and revoked on exit or cancellation.
type grant struct {
	job   *job
	ready chan struct{}
}

// BindWorkerAPI configures the address of the daemon's existing listener
// before Start. A worker must be able to reach it via loopback.
func (m *Manager) BindWorkerAPI(addr net.Addr) {
	a, ok := addr.(*net.TCPAddr)
	if !ok || (!a.IP.IsLoopback() && !a.IP.IsUnspecified()) {
		return
	}
	host := a.IP.String()
	if a.IP.IsUnspecified() {
		host = "127.0.0.1"
		if a.IP.To4() == nil {
			host = "::1"
		}
	}
	m.workerURL = "http://" + net.JoinHostPort(host, fmt.Sprint(a.Port)) + "/v1/worker"
	m.grants = make(map[string]*grant)
	m.answers = make(map[string]chan string)
}

func (m *Manager) register(j *job, env map[string]string) (ready, release func()) {
	if j.verify || m.workerURL == "" {
		return func() {}, func() {}
	}
	token := rand.Text()
	g := &grant{job: j, ready: make(chan struct{})}
	m.mu.Lock()
	m.grants[token] = g
	m.mu.Unlock()
	env["WORKY_WORKER_TOKEN"], env["WORKY_WORKER_URL"] = token, m.workerURL
	return func() { close(g.ready) }, func() {
		m.mu.Lock()
		delete(m.grants, token)
		m.mu.Unlock()
	}
}

func (m *Manager) Worker(ctx context.Context, token, kind, message string) (string, *protocol.Error) {
	m.mu.Lock()
	g := m.grants[token]
	m.mu.Unlock()
	if g == nil {
		return "", protocol.Errorf(protocol.ErrUnauthorized, "invalid worker grant")
	}
	j := g.job
	select {
	case <-ctx.Done():
		return "", conflict("client disconnected")
	case <-j.ctx.Done():
		return "", conflict("attempt ended")
	case <-g.ready:
	}
	method := "worker.note"
	if kind == "ask" {
		method = protocol.MethodAttemptAsk
	} else if kind != "note" {
		return "", invalid("unsupported worker action")
	}
	if strings.TrimSpace(message) == "" {
		return "", invalid("empty message")
	}
	t := j.task
	a := t.Attempt
	p := protocol.RunCommand{StoreID: m.StoreID(), CommandID: id("worker_"), RunID: j.run.ID,
		TaskID: t.ID, AttemptID: a.ID, Generation: a.Generation, Message: message}
	var answer chan string
	if kind == "ask" {
		answer = make(chan string, 1)
	}
	if _, err := m.command(method, "worker:"+a.ID, p, answer); err != nil {
		return "", err
	}
	if kind == "note" {
		return "ok", nil
	}
	defer func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.answers[a.ID] == answer {
			delete(m.answers, a.ID)
		}
	}()
	select {
	case <-ctx.Done():
		return "", conflict("client disconnected")
	case <-j.ctx.Done():
		return "", conflict("attempt ended")
	case value := <-answer:
		return value, nil
	}
}

// Called under m.mu only after the slot and the answer have been committed.
func (m *Manager) deliverAnswer(t *protocol.RunTask) {
	if t.Status != "running" {
		return
	}
	a := t.Attempt
	if ch := m.answers[a.ID]; ch != nil {
		delete(m.answers, a.ID)
		ch <- a.Decision.Answer
	}
}

func inputContext(j *job) string {
	type input struct {
		ID      string `json:"id"`
		SHA     string `json:"sha"`
		Summary string `json:"summary,omitempty"`
		Code    bool   `json:"code"`
	}
	t := j.task
	list := []input{}
	for _, dep := range slices.Concat(t.DependsOn, t.After) {
		a := task(j.run, dep).Attempt
		list = append(list, input{dep, a.OutputSHA, a.Summary, slices.Contains(t.DependsOn, dep)})
	}
	return string(encode(list))
}
