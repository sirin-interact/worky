package server

import (
	"testing"
	"time"
)

func TestTreeLocks(t *testing.T) {
	var l treeLocks
	if !l.look("a") {
		t.Fatal("a worktree nobody removes cannot be looked into")
	}
	removing := make(chan struct{})
	go func() {
		l.remove("a", time.Minute)
		close(removing)
	}()
	for deadline := time.Now().Add(10 * time.Second); l.look("a"); time.Sleep(time.Millisecond) {
		l.lookDone("a")
		if time.Now().After(deadline) {
			t.Fatal("looks go on while a removal waits")
		}
	}
	if !l.look("b") {
		t.Error("another worktree cannot be looked into meanwhile")
	}
	select {
	case <-removing:
		t.Error("the removal did not wait for the look")
	case <-time.After(50 * time.Millisecond):
	}
	l.lookDone("a")
	select {
	case <-removing:
	case <-time.After(10 * time.Second):
		t.Fatal("the removal goes on waiting")
	}
	l.removeDone("a")
	if !l.look("a") {
		t.Error("the worktree cannot be looked into after the removal")
	}

	// A look that hangs does not hold up the removal of its worktree for ever.
	start := time.Now()
	l.remove("b", 50*time.Millisecond)
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("it waited %v", took)
	}
	if len(l.looks) != 2 || len(l.removals) != 1 {
		t.Errorf("left are %v and %v", l.looks, l.removals)
	}
}
