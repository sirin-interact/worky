package server

import (
	"sync"
	"time"
)

// treeLocks keeps the daemon's own looks into a worktree and the removal of
// that worktree apart. On Windows a git that runs in a directory keeps it from
// being deleted. Worktrees go by the path of their entry in the project.
type treeLocks struct {
	mu       sync.Mutex
	looks    map[string]int
	removals map[string]int
}

// look begins a look into a worktree. It reports false when the worktree is
// being removed, and is ended by lookDone otherwise.
func (l *treeLocks) look(path string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.removals[path] > 0 {
		return false
	}
	if l.looks == nil {
		l.looks = make(map[string]int)
	}
	l.looks[path]++
	return true
}

func (l *treeLocks) lookDone(path string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.looks[path]--; l.looks[path] == 0 {
		delete(l.looks, path)
	}
}

// remove begins the removal of a worktree. It waits until nobody looks into
// it, for limit at most, and is ended by removeDone.
func (l *treeLocks) remove(path string, limit time.Duration) {
	l.mu.Lock()
	if l.removals == nil {
		l.removals = make(map[string]int)
	}
	l.removals[path]++
	l.mu.Unlock()
	for deadline := time.Now().Add(limit); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		l.mu.Lock()
		busy := l.looks[path] > 0
		l.mu.Unlock()
		if !busy {
			return
		}
	}
}

func (l *treeLocks) removeDone(path string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.removals[path]--; l.removals[path] == 0 {
		delete(l.removals, path)
	}
}
