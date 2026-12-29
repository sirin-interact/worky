package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/userenv"
)

func TestMain(m *testing.M) {
	// The daemon under test has the user's shell run this program.
	if len(os.Args) > 1 && os.Args[1] == userenv.PrintCommand {
		if userenv.Print() != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestLocalAddr(t *testing.T) {
	for addr, want := range map[string]string{
		"127.0.0.1:7433":  "127.0.0.1:7433",
		"0.0.0.0:7433":    "127.0.0.1:7433",
		"[::]:7433":       "127.0.0.1:7433",
		"[::1]:7433":      "[::1]:7433",
		"100.64.0.2:7433": "100.64.0.2:7433",
	} {
		tcp, err := net.ResolveTCPAddr("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		if got := localAddr(tcp); got != want {
			t.Errorf("%s: got %q, want %q", addr, got, want)
		}
	}
}

func TestReport(t *testing.T) {
	var got []protocol.Report
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body protocol.Report
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || r.Method != http.MethodPost || r.URL.Path != "/v1/report/key" {
			t.Errorf("%s %s: %v", r.Method, r.URL.Path, err)
		}
		got = append(got, body)
		if body.State != nil && *body.State == "bored" {
			http.Error(w, "no such state", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	t.Setenv("WORKY_REPORT", srv.URL+"/v1/report/key")

	tests := []struct {
		args  string
		stdin string
		state protocol.State // "" when none is sent
		model string         // the same
		fails bool
	}{
		{args: "-state waiting", state: protocol.StateWaiting},
		{args: "-state working -model o9", state: protocol.StateWorking, model: "o9"},
		{args: "-model @model", stdin: `{"model":"claude-opus-5-6"}`, model: "claude-opus-5-6"},
		{args: "-model @model.id", stdin: `{"model":{"id":"o9"}}`, model: "o9"},
		{args: "-state done -model @model", stdin: `{}`, state: protocol.StateDone},
		{args: "-state bored", state: "bored", fails: true},
	}
	for _, tt := range tests {
		got = nil
		err := report(strings.Fields(tt.args), strings.NewReader(tt.stdin))
		if (err != nil) != tt.fails {
			t.Errorf("%s: %v", tt.args, err)
		}
		if len(got) != 1 {
			t.Errorf("%s: %d reports", tt.args, len(got))
			continue
		}
		var state protocol.State
		var model string
		if got[0].State != nil {
			state = *got[0].State
		}
		if got[0].Model != nil {
			model = *got[0].Model
		}
		if state != tt.state || model != tt.model {
			t.Errorf("%s: sent state %q, model %q", tt.args, state, model)
		}
	}

	text := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	for _, tt := range []struct{ hook, want string }{ // state, conversation, model, limited, settled
		{`{"hook_event_name":"SessionStart","source":"startup","session_id":"x"}`, "|x||"},
		{`{"hook_event_name":"SessionStart","source":"fork","session_id":"y","model":"opus"}`, "||opus|"},
		{`{"hook_event_name":"UserPromptSubmit","session_id":"y"}`, "working|y||"},
		{`{"hook_event_name":"Notification","session_id":"y"}`, "waiting|||"},
		{`{"hook_event_name":"Interrupt","session_id":"y"}`, "done|||"},
		{`{"hook_event_name":"Stop","session_id":"y"}`, "done|||false"},
		{`{"hook_event_name":"Stop","background_tasks":[]}`, "done|||false"},
		{`{"hook_event_name":"Stop","background_tasks":[{"id":"1"}]}`, "working|||false"},
		{`{"hook_event_name":"Stop","background_tasks":[],"session_crons":[]}`, "done|||false, settled"},
		{`{"hook_event_name":"Stop","background_tasks":[{"id":"1"}],"session_crons":[]}`, "working|||false"},
		{`{"hook_event_name":"Stop","background_tasks":[],"session_crons":[{"id":"1"}]}`, "done|||false"},
		{`{"hook_event_name":"StopFailure","error":"rate_limit"}`, "done|||true"},
		{`{"hook_event_name":"StopFailure","error":"server_error"}`, "done|||false"},
		{`{"hook_event_name":"SessionStart","source":"fork"}`, ""},
		{`{"hook_event_name":"SubagentStop","session_id":"y","model":"opus"}`, ""},
		{`{`, ""},
	} {
		got = nil
		if err := report([]string{"-hook"}, strings.NewReader(tt.hook)); err != nil {
			t.Errorf("%s: %v", tt.hook, err)
		}
		sent := ""
		for _, r := range got {
			limited := ""
			if r.Limited != nil {
				limited = strconv.FormatBool(*r.Limited)
			}
			sent += text((*string)(r.State)) + "|" + text(r.Conversation) + "|" + text(r.Model) + "|" + limited
			if r.Settled != nil && *r.Settled {
				sent += ", settled"
			}
		}
		if sent != tt.want {
			t.Errorf("%s: sent %q, want %q", tt.hook, sent, tt.want)
		}
	}
	got = nil
	if err := report([]string{"-model", "@model"}, strings.NewReader(`{"model":7}`)); err != nil || len(got) != 0 {
		t.Errorf("a field that is no text: %v, %d reports", err, len(got))
	}
	if err := report([]string{"-model", "@model"}, strings.NewReader("")); err == nil {
		t.Error("no JSON on standard input went unnoticed")
	}
	t.Setenv("WORKY_REPORT", "")
	if err := report([]string{"-state", "done"}, nil); err == nil {
		t.Error("a report outside a session went unnoticed")
	}
}
