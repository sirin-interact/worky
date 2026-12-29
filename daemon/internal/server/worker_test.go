package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sirin-interact/worky/daemon/internal/orchestration"
	"github.com/sirin-interact/worky/daemon/internal/termlog"
)

func runOptions(t *testing.T) Options {
	t.Helper()
	opts := testOptions(t, termlog.Options{})
	m, err := orchestration.Open(t.TempDir(), opts.Projects, opts.Sessions, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	opts.Runs = m
	return opts
}

func TestWorkerEndpointRejectsUnscopedRequests(t *testing.T) {
	handler := New(runOptions(t))
	const body = `{"kind":"ask","message":"ready?"}`
	for _, tc := range []struct {
		name, addr, origin, auth, body string
		status                         int
	}{
		{"daemon token", "127.0.0.1:5555", "", "Bearer secret", body, http.StatusUnauthorized},
		{"expired grant", "[::1]:5555", "", "Bearer expired", body, http.StatusUnauthorized},
		{"other host", "192.0.2.1:1234", "", "Bearer token", "invalid", http.StatusUnauthorized},
		{"browser", "127.0.0.1:5555", "http://tauri.localhost", "Bearer token", "invalid", http.StatusUnauthorized},
		{"missing bearer", "127.0.0.1:5555", "", "", body, http.StatusUnauthorized},
		{"second object", "127.0.0.1:5555", "", "Bearer token", body + body, http.StatusBadRequest},
		{"oversize", "127.0.0.1:5555", "", "Bearer token", body + strings.Repeat(" ", 8192), http.StatusBadRequest},
		{"target override", "127.0.0.1:5555", "", "Bearer token", `{"kind":"ask","attemptId":"other"}`, http.StatusBadRequest},
		{"forwarded question", "127.0.0.1:5555", "", "Bearer token", `{"kind":"ask","to":"other","message":"secret"}`, http.StatusBadRequest},
		{"forged sender", "127.0.0.1:5555", "", "Bearer token", `{"kind":"share","from":"main","to":"api"}`, http.StatusBadRequest},
		{"other inbox", "127.0.0.1:5555", "", "Bearer token", `{"kind":"inbox","runId":"another"}`, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/v1/worker", strings.NewReader(tc.body))
			req.RemoteAddr = tc.addr
			req.Header.Set("Origin", tc.origin)
			req.Header.Set("Authorization", tc.auth)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, req)
			if recorder.Code != tc.status {
				t.Fatalf("want %d, got %d", tc.status, recorder.Code)
			}
		})
	}
}
