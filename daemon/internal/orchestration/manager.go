package orchestration

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/sirin-interact/worky/daemon/internal/project"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/session"
)

// Manager is the only writer for one store. Under mu we replace immutable
// snapshots only after commit. Git/PTY work never runs under mu.
type Manager struct {
	store    *store
	projects *project.Manager
	sessions *session.Manager
	capacity int
	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	wake     chan struct{}

	// A removal and a new reservation cannot pass each other's checks.
	// Take resources before mu. Ordinary state changes do not need it.
	resources sync.RWMutex
	mu        sync.Mutex
	runs      map[string]*protocol.Run // unreleased only
	order     []string
	reserved  map[string]string // canonical tree -> run id, including retries
	active    map[string]context.CancelFunc
	workerURL string
	grants    map[string]*grant
	answers   map[string]chan string // one waiting worker per attempt
	// The answers that came when no worker was waiting, by attempt.
	unheard map[string]protocol.Decision
	subs    map[uint64]func(protocol.RunReceipt)
	nextSub uint64
	fault   error
}

func Open(dir string, projects *project.Manager, sessions *session.Manager, capacity int) (*Manager, error) {
	if capacity < 1 || capacity > 16 {
		return nil, fmt.Errorf("orchestration slots must be 1–16")
	}
	s, err := openStore(filepath.Join(dir, "orchestration"))
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{store: s, projects: projects, sessions: sessions, capacity: capacity, ctx: ctx, cancel: cancel,
		wake: make(chan struct{}, 1), runs: make(map[string]*protocol.Run), reserved: make(map[string]string),
		active: make(map[string]context.CancelFunc), subs: make(map[uint64]func(protocol.RunReceipt))}
	if err := m.recover(); err != nil {
		cancel()
		s.close()
		return nil, err
	}
	return m, nil
}

// Start after wiring the project/session managers together.
func (m *Manager) Start() {
	m.wg.Go(m.loop)
	m.signal()
}

// Stop aborts dispatch and unblocks long-polling worker questions before
// the HTTP server waits for its handlers. Close still owns final cleanup.
func (m *Manager) Stop() { m.cancel() }

func (m *Manager) Close() error {
	m.Stop()
	m.wg.Wait()
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.store.close()
}

// Busy reports whether a run still has something to do by itself. One that
// waits for the user, or for a retry, is kept in the store and can wait there.
func (m *Manager) Busy() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx.Err() != nil {
		return false
	}
	for _, r := range m.runs {
		for _, t := range r.Tasks {
			if held(r, &t) {
				continue
			}
			switch t.Status {
			case "ready", "verify_ready", "preparing", "launching", "running", "resume_ready", "reported", "collecting", "verifying", "stopping":
				return true
			}
		}
	}
	return false
}

func (m *Manager) StoreID() string { return m.store.id }
func (m *Manager) Capacity() int   { return m.capacity }

func (m *Manager) recover() error {
	rows, err := m.store.db.Query("SELECT snapshot FROM runs WHERE released=0 ORDER BY rowid")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var b []byte
		if err := rows.Scan(&b); err != nil {
			return err
		}
		r := new(protocol.Run)
		if err := json.Unmarshal(b, r); err != nil {
			return err
		}
		m.runs[r.ID] = r
		m.order = append(m.order, r.ID)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	reservations, err := m.store.db.Query(`SELECT run_id,tree,verify_tree FROM attempts
        JOIN runs ON runs.id=attempts.run_id WHERE released=0`)
	if err != nil {
		return err
	}
	defer reservations.Close()
	for reservations.Next() {
		var runID, tree, verify string
		if err := reservations.Scan(&runID, &tree, &verify); err != nil {
			return err
		}
		m.reserve(runID, tree, verify)
	}
	if err := reservations.Err(); err != nil {
		return err
	}
	for _, key := range m.order {
		r := m.runs[key]
		for i := range r.Tasks {
			t := &r.Tasks[i]
			if !inFlight(t.Status) || t.Status == "unknown" {
				continue
			}
			t.Reason = "Daemon restarted during " + string(t.Status) + ". Confirm termination before retrying."
			t.Status = "unknown"
			if err := m.commit(r, protocol.RunEvent{TaskID: t.ID, Kind: "interrupted", Message: t.Reason}, command{}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *Manager) signal() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Subscribe delivers hints only. The handler may not block or call Manager.
func (m *Manager) Subscribe(fn func(protocol.RunReceipt)) func() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextSub++
	key := m.nextSub
	m.subs[key] = fn
	return func() { m.mu.Lock(); delete(m.subs, key); m.mu.Unlock() }
}

// commit takes ownership of the snapshot. Only call while holding mu or
// during single-threaded startup. A write error fences all future launches.
func (m *Manager) commit(r *protocol.Run, ev protocol.RunEvent, c command) error {
	if m.fault != nil {
		return m.fault
	}
	settle(r)
	expireUpdates(r)
	r.Seq++
	r.UpdatedAt = stamp()
	ev.At, ev.RunID, ev.Seq, ev.Status = r.UpdatedAt, r.ID, r.Seq, protocol.EventStatus(r.Status)
	ev.Message = clip(ev.Message, 1024)
	if t := task(r, ev.TaskID); t != nil {
		ev.Status = protocol.EventStatus(t.Status)
		if t.Attempt != nil {
			ev.AttemptID = t.Attempt.ID
		}
	}
	if err := m.store.save(r, ev, c); err != nil {
		m.fault = err
		slog.Error("run store write failed, stopping dispatch", "err", err)
		m.cancel()
		return err
	}
	if r.Released {
		delete(m.runs, r.ID)
		m.order = slices.DeleteFunc(m.order, func(s string) bool { return s == r.ID })
		for path, owner := range m.reserved {
			if owner == r.ID {
				delete(m.reserved, path)
			}
		}
	} else {
		if m.runs[r.ID] == nil {
			m.order = append(m.order, r.ID)
		}
		m.runs[r.ID] = r
		if t := task(r, ev.TaskID); t != nil && t.Attempt != nil {
			m.reserve(r.ID, t.Attempt.Worktree, t.Attempt.VerifyPath)
		}
	}
	for _, fn := range m.subs {
		fn(ev.RunReceipt)
	}
	m.signal()
	return nil
}

func clip(s string, n int) string {
	if len(s) <= n {
		return strings.ToValidUTF8(s, "�")
	}
	return strings.ToValidUTF8(s[:n], "�") + "…"
}

func copyRun(r *protocol.Run) *protocol.Run {
	v := *r
	v.Updates = slices.Clone(r.Updates)
	v.Tasks = slices.Clone(r.Tasks)
	for i := range v.Tasks {
		if a := v.Tasks[i].Attempt; a != nil {
			next := *a
			if a.Decision != nil {
				d := *a.Decision
				next.Decision = &d
			}
			v.Tasks[i].Attempt = &next
		}
	}
	return &v
}

func pathKey(path string) string {
	path = filepath.Clean(path)
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		path = strings.ToLower(path)
	}
	return path
}

func (m *Manager) reserve(owner string, trees ...string) {
	for _, p := range trees {
		if p != "" {
			m.reserved[pathKey(p)] = owner
		}
	}
}

// Remove guards project removal (empty path) and removal/rename of reserved
// roots or their ancestors. External programs still have normal OS access.
func (m *Manager) Remove(projectID, path string, remove func() *protocol.Error) *protocol.Error {
	// Without an open run there is nothing to guard, and one removal on a drive
	// that does not answer must not hold up all the others. A run created in
	// the meantime finds its project gone when it starts.
	m.mu.Lock()
	idle := len(m.runs) == 0
	m.mu.Unlock()
	if idle {
		return remove()
	}
	m.resources.Lock()
	defer m.resources.Unlock()
	m.mu.Lock()
	owner := ""
	if path == "" {
		for _, r := range m.runs {
			if r.ProjectID == projectID {
				owner = r.ID
				break
			}
		}
		m.mu.Unlock()
	} else {
		// The exclusive resources lock keeps new reservations out while we
		// check file identities. Do not stall worker exits on filesystem I/O.
		reserved := maps.Clone(m.reserved)
		m.mu.Unlock()
		key := pathKey(path)
		info, _ := os.Stat(path)
		for tree, runID := range reserved {
			rel, err := filepath.Rel(key, tree)
			if err == nil && (rel == "." || filepath.IsLocal(rel)) {
				owner = runID
				break
			}
			if info != nil {
				if other, err := os.Stat(tree); err == nil && os.SameFile(info, other) {
					owner = runID
					break
				}
			}
		}
	}
	if owner != "" {
		return protocol.Errorf(protocol.ErrInUse, "reserved by run %s; release it first", owner)
	}
	return remove()
}

func problem(err error) *protocol.Error {
	if err == nil {
		return nil
	}
	var perr *protocol.Error
	if errors.As(err, &perr) {
		return perr
	}
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.Errorf(protocol.ErrNotFound, "run record not found")
	}
	return protocol.Errorf(protocol.ErrIO, "%v", err)
}

func (m *Manager) Query(method string, q protocol.RunQuery) (any, *protocol.Error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var result any
	var err error
	switch method {
	case protocol.MethodRunList:
		result, err = m.store.list(q)
	case protocol.MethodRunGet:
		result, err = m.store.get(q.RunID)
	case protocol.MethodRunEvents:
		result, err = m.store.events(q)
	case protocol.MethodCommandGet:
		result, err = m.store.receipt(command{id: q.CommandID})
	case protocol.MethodAttemptGet:
		result, err = loadJSON[protocol.Attempt](m.store.db.QueryRow("SELECT data FROM attempts WHERE id=? AND run_id=?", q.AttemptID, q.RunID))
	default:
		return nil, invalid("unknown run query")
	}
	return result, problem(err)
}
