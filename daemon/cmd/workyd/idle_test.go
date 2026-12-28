package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestIdleGate(t *testing.T) {
	now := time.Now()
	empty := func() bool { return false }
	g := &idleGate{last: now.Add(-time.Hour)}
	g.next = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if g.expired(time.Now(), time.Minute, empty) {
			t.Error("idle while client connected")
		}
		w.WriteHeader(http.StatusNoContent)
	})
	probe := func() int {
		w := httptest.NewRecorder()
		g.ServeHTTP(w, httptest.NewRequest("GET", "/v1/ws", nil))
		return w.Code
	}
	if probe() != http.StatusNoContent || g.expired(time.Now(), time.Minute, empty) {
		t.Fatal("no grace period from final disconnect")
	}
	now = time.Now().Add(time.Hour)
	if g.expired(now, time.Minute, func() bool { return true }) {
		t.Fatal("lost a detached terminal")
	}
	if !g.expired(now.Add(2*time.Minute), time.Minute, empty) || probe() != http.StatusServiceUnavailable {
		t.Fatal("did not drain before shutdown")
	}
}
