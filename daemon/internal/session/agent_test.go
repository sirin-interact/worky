package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/ptytest"
	"github.com/sirin-interact/worky/daemon/internal/termlog"
)

// Claude calls the daemon beside the hooks of its user, and has a command only
// where it cannot call.
func TestClaudeCallsTheDaemon(t *testing.T) {
	mine := `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"mine"}]}]},"model":"opus"}`
	args, remove, err := claudeArguments("claude", []string{"--settings", mine, "-c"}, t.TempDir(), t.TempDir(), false,
		&claudeHooks{command: "workyd report -hook", url: "http://127.0.0.1:1/v1/hook", key: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	defer remove()
	data, err := os.ReadFile(args[1])
	if err != nil {
		t.Fatal(err)
	}
	var settings struct {
		Model string
		Hooks map[string][]struct {
			Matcher string
			Hooks   []struct {
				Type, Command, URL string
				Timeout            int
				Headers            map[string]string
			}
		}
	}
	if err := json.Unmarshal(data, &settings); err != nil {
		t.Fatal(err)
	}
	if settings.Model != "opus" || args[2] != "-c" {
		t.Errorf("what the user gave is gone: %s, %q", data, args)
	}
	for event, groups := range settings.Hooks {
		ours := groups[len(groups)-1].Hooks[0]
		wait := hookWait
		if event == "PermissionRequest" {
			wait = askWait
		}
		switch {
		case event == "SessionStart":
			if len(groups) != 1 || ours.Type != "command" || ours.Command != "workyd report -hook" {
				t.Errorf("at the start: %+v", groups)
			}
		case ours.Type != "http" || ours.URL != "http://127.0.0.1:1/v1/hook" || ours.Headers["Authorization"] != "Bearer secret" || ours.Timeout != wait:
			t.Errorf("%s: %+v", event, ours)
		}
		if strings.Contains(ours.URL, "secret") {
			t.Errorf("%s: the key is in the address", event)
		}
	}
	if own := settings.Hooks["PreToolUse"]; len(own) != 2 || own[0].Hooks[0].Command != "mine" || own[0].Matcher != "Bash" {
		t.Errorf("the user's own hook: %+v", own)
	}
	for _, event := range []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "PermissionRequest", "Stop", "SubagentStop"} {
		if len(settings.Hooks[event]) == 0 {
			t.Errorf("nothing at %s", event)
		}
	}
}

func TestWhoCallsTheDaemon(t *testing.T) {
	const address = "http://127.0.0.1:1/v1/hook"
	works := true
	m := NewManager(termlog.Options{})
	m.SetHooks(address, func(string) bool { return works })
	for _, tt := range []struct {
		name            string
		user, local     string
		args, env       []string
		managed, silent bool
		want            bool
	}{
		{name: "any other", want: true, user: `{"hooks":{},"env":{"X":"y"}}`, env: []string{"HTTP_PROXY=", "PATH=x"}},
		{name: "addresses are given", user: `{"allowedHttpHookUrls":["https://a.example/*"]}`},
		{name: "none are allowed", local: `{"allowedHttpHookUrls":[]}`},
		{name: "a sandbox", local: `{"sandbox":{"enabled":true}}`},
		{name: "a sandbox that is off", local: `{"sandbox":{"enabled":false}}`, want: true},
		{name: "a sandbox on the command line", args: []string{"--settings", `{"sandbox":{"enabled":true}}`}},
		{name: "a proxy", env: []string{"HTTP_PROXY=http://proxy.example:3128"}},
		{name: "a proxy in small letters", env: []string{"https_proxy=http://proxy.example:3128", "no_proxy=localhost"}},
		{name: "a proxy in the settings", user: `{"env":{"HTTPS_PROXY":"http://proxy.example"}}`},
		{name: "a proxy for others", want: true, env: []string{"HTTP_PROXY=http://proxy.example", "NO_PROXY=localhost, 127.0.0.1,::1"}},
		{name: "a proxy for nobody", want: true, env: []string{"HTTP_PROXY=http://proxy.example", "NO_PROXY=*"}},
		{name: "a session of a team's or a run's", managed: true},
		{name: "nobody listens", silent: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			home, cwd := t.TempDir(), t.TempDir()
			for path, text := range map[string]string{filepath.Join(home, "settings.json"): tt.user, filepath.Join(cwd, ".claude", "settings.local.json"): tt.local} {
				if text == "" {
					continue
				}
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			m.SetReporting("http://127.0.0.1:1/v1/report/", filepath.Join(home, "workyd"))
			if tt.silent {
				m.SetReporting("", "")
			}
			got := m.claudeHooks("claude", []string{"claude"}, tt.managed, home, cwd, "key", tt.args, tt.env)
			if (got.url != "") != tt.want || (got.key != "") != tt.want || got.url != "" && got.url != address {
				t.Errorf("%+v", got)
			}
			if (got.command == "") != (tt.managed || tt.silent) {
				t.Errorf("the command is %q", got.command)
			}
		})
	}
	works = false
	if got := m.claudeHooks("claude", []string{"claude"}, false, t.TempDir(), t.TempDir(), "key", nil, nil); got.url != "" || m.claudeHooks("codex", []string{"codex"}, false, "", "", "key", nil, nil).command != "" {
		t.Errorf("one that is too old, or another program: %+v", got)
	}
}

func TestByKey(t *testing.T) {
	m, _ := newManager(t)
	argv, env := ptytest.Command(ptytest.Echo)
	s, perr := m.Create(protocol.SessionCreateParams{Cwd: workDir, Cols: 80, Rows: 24, Command: argv, Env: env})
	if perr != nil {
		t.Fatal(perr)
	}
	key := s.Key()
	if got, ok := m.ByKey(key); !ok || got != s {
		t.Error("a session is not found by its key")
	}
	for _, wrong := range []string{"", key[:8], key + "x"} {
		if _, ok := m.ByKey(wrong); ok {
			t.Errorf("%q finds one", wrong)
		}
	}
	if perr := m.Close(s.Info().ID); perr != nil {
		t.Fatal(perr)
	}
	if _, ok := m.ByKey(key); ok {
		t.Error("the key works after the session")
	}
}

// Look has what the terminal shows, before and after more output and another
// size.
func TestLook(t *testing.T) {
	m, _ := newManager(t)
	argv, env := ptytest.Command(ptytest.Echo)
	s, perr := m.Create(protocol.SessionCreateParams{Cwd: workDir, Cols: 80, Rows: 24, Command: argv, Env: env})
	if perr != nil {
		t.Fatal(perr)
	}
	look := s.Look()
	shows := func(text string) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			screen := look.Screen()
			for y := range screen.Rows {
				if strings.Contains(screen.Text(y), text) {
					return
				}
			}
			if time.Now().After(end) {
				t.Fatalf("%q is not to be seen", text)
			}
		}
	}
	s.Input([]byte("first\r"))
	shows("first")
	if _, perr := s.Resize(t, "client", 60, 10); perr != nil {
		t.Fatal(perr)
	}
	s.Input([]byte("second\r"))
	shows("second")
	if screen := look.Screen(); screen.Cols != 60 || screen.Rows != 10 {
		t.Errorf("the screen has %dx%d", screen.Cols, screen.Rows)
	}
	look = s.Look()
	shows("second")
}
