package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/termlog"
)

func TestHealth(t *testing.T) {
	h := New(testOptions(t, termlog.Options{}))

	req := httptest.NewRequest(http.MethodGet, "/v1/health", nil)
	req.Header.Set("Authorization", "Bearer secret")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var got protocol.Health
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	want := protocol.Health{Name: "workyd", Version: "test", Protocol: protocol.Supported}
	if got != want {
		t.Fatalf("health = %+v, want %+v", got, want)
	}
}

func TestHealthRequiresToken(t *testing.T) {
	h := New(testOptions(t, termlog.Options{}))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/health", nil))

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

// Every method the clients are told about has to lead somewhere.
func TestEveryMethodIsHandled(t *testing.T) {
	data, err := os.ReadFile(filepath.FromSlash("../../../packages/protocol/testdata/contract.json"))
	if err != nil {
		t.Fatal(err)
	}
	var contract struct {
		Methods map[string]json.RawMessage `json:"methods"`
	}
	if err := json.Unmarshal(data, &contract); err != nil || len(contract.Methods) == 0 {
		t.Fatalf("%d methods, %v", len(contract.Methods), err)
	}
	// None of the agents of whoever runs this is to be asked for its limits.
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(git))
	// The contract includes the optional run methods.
	c := connect(t, serveTestDaemon(t, t.TempDir(), runOptions(t)))
	for method := range contract.Methods {
		// Without params, none of them does anything.
		if perr := c.call(method, nil, nil); perr != nil && perr.Code == protocol.ErrUnknownMethod {
			t.Errorf("the daemon does not know %s", method)
		}
	}
	wantError(t, "a method there is none of", c.call("session.dance", nil, nil), protocol.ErrUnknownMethod)
}
