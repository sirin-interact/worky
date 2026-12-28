package main

import (
	"context"
	"net/http"
	"sync"
	"time"
)

// The bundled service may finish after the last desktop window closes. A
// standalone workyd has no such limit. A WebSocket owns its handler until
// disconnect. Serializing admission with the final check avoids a race with
// a client opening a new shell as the timer expires.
type idleGate struct {
	next http.Handler

	mu       sync.Mutex
	active   int
	last     time.Time
	draining bool
}

func (g *idleGate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	if g.draining {
		g.mu.Unlock()
		http.Error(w, "workyd is stopping", http.StatusServiceUnavailable)
		return
	}
	g.active++
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		g.active--
		g.last = time.Now()
		g.mu.Unlock()
	}()
	g.next.ServeHTTP(w, r)
}

func (g *idleGate) expired(now time.Time, delay time.Duration, hasSessions func() bool) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.active > 0 || g.draining || now.Sub(g.last) < delay {
		return false
	}
	// Preserve detached sessions and their terminal history until the user
	// closes them explicitly, even if the process already exited.
	if hasSessions() {
		g.last = now
		return false
	}
	g.draining = true
	return true
}

func (g *idleGate) wait(ctx context.Context, delay time.Duration, hasSessions func() bool, stop func()) {
	tick := time.NewTicker(min(delay, time.Second))
	defer tick.Stop()
	for {
		select {
		case now := <-tick.C:
			if g.expired(now, delay, hasSessions) {
				stop()
				return
			}
		case <-ctx.Done():
			return
		}
	}
}
