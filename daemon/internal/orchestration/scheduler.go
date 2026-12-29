package orchestration

import (
	"context"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

type job struct {
	ctx    context.Context
	run    *protocol.Run
	task   *protocol.RunTask
	verify bool
}

func (m *Manager) loop() {
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-m.wake:
		}
		for {
			j := m.claim()
			if j == nil {
				break
			}
			m.wg.Go(func() { m.finish(j, m.execute(j)) })
		}
	}
}

func slots(r *protocol.Run) int {
	used := 0
	for _, t := range r.Tasks {
		if inFlight(t.Status) && !waitingForResume(t.Status) {
			used++
		}
	}
	return used
}

// Check the current snapshots under m.mu, before adding one runnable worker.
func (m *Manager) hasRoom(run *protocol.Run) bool {
	if run != nil && slots(run) >= run.Limit {
		return false
	}
	used := 0
	for _, r := range m.runs {
		used += slots(r)
		if used >= m.capacity {
			return false
		}
	}
	return true
}

// Within a parallel plan, start the longest chain first so later tasks
// don't have to wait behind independent leaves. The plan is a validated DAG.
func nextReady(r *protocol.Run) int {
	// Resume an answered worker before starting more work in the same run.
	for i, t := range r.Tasks {
		if t.Status == "resume_ready" {
			return i
		}
	}
	depth := make([]int, len(r.Tasks))
	var height func(int) int
	height = func(i int) int {
		if depth[i] == 0 {
			depth[i] = 1
			for j, child := range r.Tasks {
				id := r.Tasks[i].ID
				if slices.Contains(child.DependsOn, id) || slices.Contains(child.After, id) {
					depth[i] = max(depth[i], 1+height(j))
				}
			}
		}
		return depth[i]
	}
	best := -1
	for i, t := range r.Tasks {
		if t.Status != "ready" && t.Status != "verify_ready" || held(r, &t) {
			continue
		}
		if r.Limit == 1 {
			return i
		}
		if best < 0 || height(i) > height(best) {
			best = i
		}
	}
	return best
}

// One critical section covers both limits and the durable transition out
// of the queue. No spawn is allowed until this transaction succeeds.
func (m *Manager) claim() *job {
	m.resources.RLock()
	defer m.resources.RUnlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx.Err() != nil || !m.hasRoom(nil) {
		return nil
	}
	for i, key := range m.order {
		current := m.runs[key]
		if (current.Status != "running" && current.Status != "attention") || slots(current) >= current.Limit {
			continue
		}
		ix := nextReady(current)
		if ix < 0 {
			continue
		}
		r := copyRun(current)
		next := &r.Tasks[ix]
		if next.Status == "ready" {
			next.Attempt = assign(r, next)
			if next.Mode == "check" {
				next.Attempt.OutputSHA = next.Attempt.InputSHA
				next.Status = "verify_ready"
			}
		}
		verify := next.Status == "verify_ready"
		resume := next.Status == "resume_ready"
		kind := "assigned"
		switch {
		case resume:
			kind, next.Status = "resumed", "running"
		case verify:
			next.Status = "verifying"
			if !commitDiff(next) {
				next.Attempt.VerifySessionID = id("v_")
			}
		default:
			next.Status = "preparing"
		}
		next.Reason = ""
		if err := m.commit(r, protocol.RunEvent{Kind: kind, TaskID: next.ID}, command{}); err != nil {
			return nil
		}
		// Each run gets one turn before the next one is considered.
		m.order = append(m.order[i+1:], m.order[:i+1]...)
		if resume {
			// The original job still owns its process. commit signalled the
			// loop to fill any other free slots, without a second spawn.
			m.deliverAnswer(next)
			return nil
		}
		ctx, stop := context.WithCancel(m.ctx)
		m.active[next.Attempt.ID] = stop
		return &job{ctx: ctx, run: r, task: next, verify: verify}
	}
	return nil
}

func assign(r *protocol.Run, t *protocol.RunTask) *protocol.Attempt {
	a := &protocol.Attempt{ID: strings.ToLower(id("a_")), Generation: 1, StartedAt: stamp(), InputSHA: r.BaseSHA}
	if t.Attempt != nil {
		a.Generation = t.Attempt.Generation + 1
	}
	for _, parent := range t.DependsOn {
		a.Parents = append(a.Parents, task(r, parent).Attempt.OutputSHA)
	}
	if len(a.Parents) == 1 {
		a.InputSHA = a.Parents[0]
	}
	root := r.ProjectPath + ".worktrees"
	if t.Mode != "check" {
		a.Branch = "worky/" + a.ID
		a.Worktree = filepath.Join(root, "worky-"+a.ID)
	}
	if !commitDiff(t) {
		a.VerifyPath = filepath.Join(root, "verify-"+a.ID)
	}
	return a
}

// change records an intermediate step. The runner keeps its assigned
// snapshot while user commands may be committed against a newer one.
func (m *Manager) change(j *job, kind string, edit func(*protocol.RunTask)) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if j.ctx.Err() != nil {
		return false
	}
	r := copyRun(m.runs[j.run.ID])
	t := task(r, j.task.ID)
	if t.Attempt.ID != j.task.Attempt.ID || r.Status == "cancelled" {
		return false
	}
	edit(t)
	return m.commit(r, protocol.RunEvent{Kind: kind, TaskID: t.ID}, command{}) == nil
}

type result struct {
	exit                   *int
	log, head              string
	changes                []string
	err                    error
	unknown, mergeConflict bool
	limited                protocol.Agent // the one that ran into its usage limit
}

func (m *Manager) finish(j *job, out result) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := j.task.Attempt.ID
	m.active[key]()
	delete(m.active, key)
	r := copyRun(m.runs[j.run.ID])
	t := task(r, j.task.ID)
	a := t.Attempt
	if a.ID != key {
		return
	}
	if j.verify {
		a.VerifyExitCode, a.VerifyLog = out.exit, out.log
	} else {
		a.ExitCode = out.exit
	}
	if !out.unknown {
		a.PID = 0
	}
	switch {
	case out.unknown:
		t.Status, t.Reason = "unknown", "Unable to confirm process exit"
	case r.Status == "cancelled":
		t.Status = "cancelled"
	case m.ctx.Err() != nil:
		t.Status, t.Reason = "failed", "Daemon stopped during execution"
	case out.mergeConflict:
		t.Status, t.Reason = "conflict", clip(out.err.Error(), 1024)
	case out.err != nil:
		t.Status, t.Reason = "failed", clip(out.err.Error(), 1024)
		if out.limited != "" && !slices.Contains(r.Limited, out.limited) {
			r.Limited = append(slices.Clone(r.Limited), out.limited)
		}
	case j.verify:
		if t.Approval {
			t.Status = "awaiting_approval"
			a.Decision = &protocol.Decision{ID: id("d_"), ArtifactID: a.OutputSHA, Question: "Approve verified result?"}
		} else {
			t.Status = "passed"
		}
	case waitingForResume(t.Status) || pendingQuestion(t):
		t.Status, t.Reason = "failed", "Worker exited with an unanswered question"
	case t.Mode == "manual" && t.Status != "reported":
		t.Status = "awaiting_report"
	default:
		if out.head != "" {
			recordOutput(a, out.head, out.changes)
		}
		t.Status = "verify_ready"
	}
	if t.Status == "failed" || t.Status == "passed" || t.Status == "cancelled" {
		a.FinishedAt = stamp()
	}
	_ = m.commit(r, protocol.RunEvent{Kind: "completed", TaskID: t.ID, Message: t.Reason}, command{})
}
