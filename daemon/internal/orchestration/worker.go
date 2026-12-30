package orchestration

import (
	"context"
	"crypto/rand"
	"fmt"
	"net"
	"os"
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
	m.unheard = make(map[string]protocol.Decision)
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
	if exe, err := os.Executable(); err == nil {
		env["WORKYD"] = exe
	}
	return func() { close(g.ready) }, func() {
		m.mu.Lock()
		delete(m.grants, token)
		delete(m.unheard, j.task.Attempt.ID)
		m.mu.Unlock()
	}
}

func (m *Manager) HasWorkerAPI() bool { return m.workerURL != "" }

func (m *Manager) Worker(ctx context.Context, token string, req protocol.WorkerRequest) (string, *protocol.Error) {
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
	kind, message := req.Kind, req.Message
	method := "worker.note"
	switch kind {
	case "share", "inbox", "ack":
		return m.collaborate(ctx, token, g, req)
	case "ask":
		method = protocol.MethodAttemptAsk
	case "ask-async":
		method = "worker.ask"
	case "check", "wait":
		return m.readAnswer(ctx, j, message, kind == "wait")
	case "note":
	default:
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
	if kind == "ask-async" {
		p.DecisionID = id("d_")
	}
	again := false
	if kind == "ask" {
		answer = make(chan string, 1)
		// Whoever asked may have been ended before the answer came, as by the
		// time limit of an agent's tool, and asks again. The question stands
		// and so does an answer nobody heard: asking twice must not have the
		// user answer twice.
		m.mu.Lock()
		if d, ok := m.unheard[a.ID]; ok && d.Question == message {
			delete(m.unheard, a.ID)
			m.mu.Unlock()
			return d.Answer, nil
		}
		if r := m.runs[j.run.ID]; r != nil && m.answers[a.ID] == nil {
			if now := task(r, t.ID); now != nil && now.Attempt != nil && now.Attempt.ID == a.ID && waitingForResume(now.Status) {
				if d := now.Attempt.Decision; d != nil && !d.Async && d.Question == message {
					m.answers[a.ID], again = answer, true
				}
			}
		}
		m.mu.Unlock()
	}
	if !again {
		if _, err := m.command(method, "worker:"+a.ID, p, answer); err != nil {
			return "", err
		}
	}
	if kind == "note" {
		return "ok", nil
	}
	if kind == "ask-async" {
		return p.DecisionID, nil
	}
	return m.awaitAnswer(ctx, j, answer)
}

// A question by itself does not lend out the worker's slot. Only wait can do
// so. Check and park under the same lock as resolution to avoid a lost wakeup.
func (m *Manager) readAnswer(ctx context.Context, j *job, decisionID string, wait bool) (string, *protocol.Error) {
	m.mu.Lock()
	r := m.runs[j.run.ID]
	if r == nil || j.ctx.Err() != nil {
		m.mu.Unlock()
		return "", conflict("attempt ended")
	}
	t := task(r, j.task.ID)
	if t == nil || t.Attempt == nil || t.Attempt.ID != j.task.Attempt.ID || (t.Status != "running" && !waitingForResume(t.Status)) {
		m.mu.Unlock()
		return "", conflict("not an active worker")
	}
	d := t.Attempt.Decision
	if d == nil || !d.Async || d.ID != decisionID {
		m.mu.Unlock()
		return "", conflict("no such question in this attempt")
	}
	if d.Answer != "" && t.Status == "running" {
		m.mu.Unlock()
		return d.Answer, nil
	}
	if !wait {
		m.mu.Unlock()
		return "", nil
	}
	if m.answers[t.Attempt.ID] != nil {
		m.mu.Unlock()
		return "", conflict("already waiting")
	}
	if t.Status == "running" {
		next := copyRun(r)
		task(next, t.ID).Status = "waiting_input"
		if err := m.commit(next, protocol.RunEvent{Kind: "worker.wait", TaskID: t.ID}, command{}); err != nil {
			m.mu.Unlock()
			return "", problem(err)
		}
	}
	answer := make(chan string, 1)
	m.answers[t.Attempt.ID] = answer
	m.mu.Unlock()
	return m.awaitAnswer(ctx, j, answer)
}

func (m *Manager) awaitAnswer(ctx context.Context, j *job, answer chan string) (string, *protocol.Error) {
	a := j.task.Attempt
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
	} else if m.unheard != nil && a.Decision != nil && !a.Decision.Async {
		// Kept for the worker to ask again. One that asked with an ID reads
		// the answer with it.
		m.unheard[a.ID] = *a.Decision
	}
}

func inputContext(j *job) string {
	type input struct {
		ID        string   `json:"id"`
		SHA       string   `json:"sha"`
		Summary   string   `json:"summary,omitempty"`
		Code      bool     `json:"code"`
		Files     []string `json:"files,omitempty"`
		MoreFiles bool     `json:"moreFiles,omitempty"`
		Verified  bool     `json:"verified"`
	}
	t := j.task
	list := []input{}
	for _, dep := range slices.Concat(t.DependsOn, t.After) {
		a := task(j.run, dep).Attempt
		// Bound the inherited environment. Pass facts about the exact input,
		// never a transcript, worker credentials, full logs or user answers.
		item := input{ID: dep, SHA: a.OutputSHA, Summary: a.Summary, Code: slices.Contains(t.DependsOn, dep), Verified: task(j.run, dep).Status == "passed", MoreFiles: a.MoreChanges}
		for _, path := range a.Changes {
			if len(item.Files) >= 8 || len(encode(item.Files))+jsonSize(path) > 384 {
				item.MoreFiles = true
				break
			}
			item.Files = append(item.Files, path)
		}
		list = append(list, item)
	}
	return string(encode(list))
}
