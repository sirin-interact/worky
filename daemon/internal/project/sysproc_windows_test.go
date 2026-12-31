package project

import (
	"context"
	"errors"
	"testing"
	"time"
)

// What git started ends with it. It would go on, and the wait for it as well.
func TestStoppedWithAllItStarted(t *testing.T) {
	repo := newRepo(t, "app")
	began := time.Now()
	_, err := git(2*time.Second, repo, "-c", "alias.wait=!sleep 30", "wait")
	if !errors.Is(err, context.DeadlineExceeded) || !isInterrupted(err) || isGone(err) {
		t.Errorf("a command that takes too long: %v", err)
	}
	if took := time.Since(began); took > 2*time.Second+waitDelay {
		t.Errorf("it took %v", took)
	}
}
