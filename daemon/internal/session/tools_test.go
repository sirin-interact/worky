package session

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/termlog"
)

func TestClaudeSessionSettings(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMP", dir)
	t.Setenv("TEMP", dir)
	t.Setenv("TMPDIR", dir)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(dir, "config"))
	own, _ := os.Executable()
	command := claudeStatusLine(filepath.Join(dir, "Worky files", "$env", "workyd"))
	if !strings.HasPrefix(command, "\"") || !strings.Contains(command, "\\$env") || !strings.HasSuffix(command, "\" usage claude") || claudeStatusLine("workyd") != "" {
		t.Fatal(command)
	}
	args, remove, err := claudeArguments("claude", []string{"--model", "default"}, dir, "", true, &claudeHooks{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(remove)
	if len(args) != 4 || args[0] != "--settings" || args[2] != "--model" || args[3] != "default" {
		t.Fatal(args)
	}
	data, err := os.ReadFile(args[1])
	if err != nil {
		t.Fatal(err)
	}
	var settings map[string]map[string]string
	if json.Unmarshal(data, &settings) != nil || len(settings) != 1 || settings["statusLine"]["command"] != claudeStatusLine(own)+" >/dev/null" || settings["statusLine"]["type"] != "command" {
		t.Fatalf("unexpected Claude session settings")
	}
	remove()
	if _, err := os.Stat(args[1]); !os.IsNotExist(err) {
		t.Fatal("temporary settings retained")
	}
	for _, argv := range [][]string{{"claude", "--settings=x"}, {"claude.exe", "--settings", "custom"}, {"custom"}} {
		if _, remove, err := claudeArguments(argv[0], argv[1:], dir, "", true, &claudeHooks{}); err == nil {
			remove()
			t.Fatal("overwrote custom settings")
		}
	}
}

// A status line of the user's own shows what it did before. Worky only gets a
// copy of what Claude tells it.
func TestClaudeKeepsItsStatusLine(t *testing.T) {
	config, project := t.TempDir(), t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	put := func(path, command string) {
		t.Helper()
		data, _ := json.Marshal(map[string]any{"statusLine": map[string]any{"type": "command", "command": command, "padding": 2}})
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, data, 0o644)); err != nil {
			t.Fatal(err)
		}
	}
	line := func() map[string]any {
		t.Helper()
		args, remove, err := claudeArguments("claude", nil, project, "", true, &claudeHooks{})
		if err != nil {
			t.Fatal(err)
		}
		defer remove()
		data, _ := os.ReadFile(args[1])
		var settings struct {
			StatusLine map[string]any `json:"statusLine"`
		}
		if err := json.Unmarshal(data, &settings); err != nil {
			t.Fatal(err)
		}
		return settings.StatusLine
	}
	put(filepath.Join(config, "settings.json"), "cat; echo ' mine' # and a remark")
	got := line()
	command, _ := got["command"].(string)
	if got["padding"] != 2.0 || !strings.Contains(command, "usage claude") {
		t.Fatalf("status line: %v", got)
	}
	// The command of a project is not run on its behalf. Claude does that when
	// the user trusts the project.
	put(filepath.Join(project, ".claude", "settings.json"), "echo project")
	if args, _, err := claudeArguments("claude", []string{"--model", "x"}, project, "", true, &claudeHooks{}); err != nil || len(args) != 2 {
		t.Fatalf("in a project with a status line: %q, %v", args, err)
	}

	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no shell to run it in")
	}
	copied := filepath.Join(config, "copy")
	command = addUsage(map[string]any{"command": "cat; echo ' mine' # and a remark"}, "cat > '"+filepath.ToSlash(copied)+"'; echo noise")["command"].(string)
	run := exec.Command(sh, "-c", command)
	run.Stdin = strings.NewReader(`{"path":"C:\\new %s"}`)
	out, err := run.Output()
	if err != nil || string(out) != "{\"path\":\"C:\\\\new %s\"} mine\n" {
		t.Fatalf("it shows %q, %v", out, err)
	}
}

// Settings given as JSON reach Claude in a file, together with Worky's own.
func TestClaudeInlineSettings(t *testing.T) {
	for _, name := range []string{"TMP", "TEMP", "TMPDIR"} {
		t.Setenv(name, t.TempDir())
	}
	read := func(args []string) map[string]any {
		t.Helper()
		if len(args) < 2 || args[0] != "--settings" {
			t.Fatalf("no settings file in %q", args)
		}
		data, err := os.ReadFile(args[1])
		if err != nil {
			t.Fatal(err)
		}
		var settings map[string]any
		if err := json.Unmarshal(data, &settings); err != nil {
			t.Fatal(err)
		}
		return settings
	}
	for _, args := range [][]string{{"--model", "opus", "--settings", `{"fastMode":true}`, "-c"}, {"--model", "opus", `--settings={"fastMode":true}`, "-c"}} {
		out, remove, err := claudeArguments("claude", args, t.TempDir(), "", true, &claudeHooks{})
		if err != nil {
			t.Fatal(err)
		}
		if settings := read(out); settings["fastMode"] != true || settings["statusLine"] == nil {
			t.Fatalf("settings are %v", settings)
		}
		if got := strings.Join(out[2:], " "); got != "--model opus -c" {
			t.Fatalf("left over: %q", got)
		}
		remove()
	}
	out, remove, err := claudeArguments("claude.exe", []string{"--settings", `{"fastMode":true}`}, "", "", false, &claudeHooks{})
	if err != nil {
		t.Fatal(err)
	}
	if settings := read(out); len(settings) != 1 {
		t.Fatalf("settings are %v", settings)
	}
	remove()
	// What is no concern of Worky's is passed on as it is.
	for _, argv := range [][]string{{"claude", "--settings", "my.json"}, {"claude", "--settings"}, {"claude", "--settings", "{broken"}, {"codex", "--settings", "{}"}, {"claude", "-c"}} {
		out, _, err := claudeArguments(argv[0], argv[1:], "", "", false, &claudeHooks{})
		if err != nil || strings.Join(out, " ") != strings.Join(argv[1:], " ") {
			t.Fatalf("%q became %q, %v", argv, out, err)
		}
	}
}

func TestCodexModels(t *testing.T) {
	path := filepath.Join(t.TempDir(), "models.json")
	write := func(text string) {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"identity":"private","models":[
		{"slug":"a","display_name":"A","visibility":"list","supported_reasoning_levels":[{"effort":"low"},{"effort":"ultra"}],"default_reasoning_level":"low","service_tiers":[{"id":"priority"}]},
		{"slug":"hidden","visibility":"hide"},{"slug":"b","visibility":"list"},{"visibility":"list"}]}`)
	models := codexModels(path)
	if len(models) != 2 || models[0].Name != "A" || !models[0].Fast || strings.Join(models[0].Efforts, " ") != "low ultra" || models[0].Effort != "low" || models[1].Name != "b" || models[1].Fast || models[1].Efforts == nil {
		t.Fatalf("%+v", models)
	}
	for _, text := range []string{"", "[]", `{"models":3}`} {
		if write(text); codexModels(path) != nil {
			t.Fatalf("read models from %q", text)
		}
	}
	if codexModels(path+"x") != nil {
		t.Fatal("read models from no file")
	}
}

func TestAgentDefaults(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ANTHROPIC_MODEL", "")
	t.Setenv("CLAUDE_CODE_EFFORT_LEVEL", "")
	write := func(name, text string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	expect := func(what string, got, want protocol.AgentDefaults) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, want %+v", what, got, want)
		}
	}

	expect("Claude without settings", claudeDefaults(dir), protocol.AgentDefaults{})
	// The one for all models does not hold for the newer ones.
	write("settings.json", `{"model":"opus","effortLevel":"low","modelSettings":{"claude-opus-5-6":{"effortLevel":"xhigh"},"claude-haiku-5-5":{"autoCompactWindow":1000000}}}`)
	efforts := map[string]string{"claude-opus-5-6": "xhigh", "claude-haiku-5-5": ""}
	expect("Claude", claudeDefaults(dir), protocol.AgentDefaults{Model: "opus", Efforts: efforts})
	t.Setenv("ANTHROPIC_MODEL", "sonnet")
	t.Setenv("CLAUDE_CODE_EFFORT_LEVEL", "high")
	expect("Claude with an environment", claudeDefaults(dir), protocol.AgentDefaults{Model: "sonnet", Effort: "high", Efforts: efforts})
	t.Setenv("ANTHROPIC_MODEL", "")
	t.Setenv("CLAUDE_CODE_EFFORT_LEVEL", "")
	write("settings.json", `{"model":"default"}`)
	expect("Claude's default model", claudeDefaults(dir), protocol.AgentDefaults{})

	expect("Codex without settings", codexDefaults(filepath.Join(dir, "none")), protocol.AgentDefaults{})
	expect("Codex", codexDefaults(write("config.toml", "\uFEFFmodel = \"gpt-a\"\nmodel_reasoning_effort = \"xhigh\"\n[profiles.x]\nmodel = \"b\"\n")), protocol.AgentDefaults{Model: "gpt-a", Effort: "xhigh"})
	expect("Codex with a profile", codexDefaults(write("config.toml", "model = \"gpt-a\"\nprofile = \"x\"\n")), protocol.AgentDefaults{})
	expect("Codex with a broken file", codexDefaults(write("config.toml", "model = \n")), protocol.AgentDefaults{})
}

func TestCodexLimits(t *testing.T) {
	var calls bytes.Buffer
	reply := `{"id":1,"result":{}}
{"method":"ignored"}
{"id":2,"result":{"private":"secret","rateLimits":{"name":"secret","primary":{"usedPercent":0,"windowDurationMins":300,"resetsAt":2000000000},"secondary":{"usedPercent":62}}}}`
	ask := func(reply string) (protocol.RateLimits, error) {
		answer, err := codexRPC(&calls, strings.NewReader(reply), `"method":"account/rateLimits/read"`)
		if err != nil {
			return protocol.RateLimits{}, err
		}
		return codexLimits(answer)
	}
	limits, err := ask(reply)
	if err != nil || *limits.Primary.UsedPercent != 0 || *limits.Secondary.UsedPercent != 62 {
		t.Fatalf("%+v %v", limits, err)
	}
	result, _ := json.Marshal(limits)
	if bytes.Contains(result, []byte("secret")) || !strings.Contains(calls.String(), "account/rateLimits/read") {
		t.Fatal("unexpected payload or missing method")
	}
	for _, bad := range []string{`{"id":1,"error":{"message":"invalid"}}`, strings.ReplaceAll(reply, "62", "130"), "{}", "broken"} {
		if _, err := ask(bad); err == nil {
			t.Fatal("accepted invalid data")
		}
	}
}

// The settings made for a session go when its program does, and a restart
// gets its own.
func TestStatusLineFollowsTheProcess(t *testing.T) {
	temp, bin := t.TempDir(), t.TempDir()
	for _, name := range []string{"TMP", "TEMP", "TMPDIR"} {
		t.Setenv(name, temp)
	}
	program, script := filepath.Join(bin, "claude"), "#!/bin/sh\nexit 0\n"
	if runtime.GOOS == "windows" {
		program, script = program+".cmd", "@exit /b 0\r\n"
	}
	if err := os.WriteFile(program, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	m := NewManager(termlog.Options{})
	defer m.Shutdown()
	s, perr := m.Create(protocol.SessionCreateParams{Cwd: bin, Cols: 80, Rows: 24, Command: []string{program}, ClaudeStatusLine: true})
	if perr != nil {
		t.Fatal(perr)
	}
	for range 2 {
		s.mu.Lock()
		run, argv := s.run, s.info.Command
		s.mu.Unlock()
		if !strings.Contains(strings.Join(run.cmd.Args, " "), "--settings") || len(argv) != 1 {
			t.Fatalf("ran %q, listed as %q", run.cmd.Args, argv)
		}
		<-run.done
		if left, _ := filepath.Glob(filepath.Join(temp, "worky-claude-*")); len(left) > 0 {
			t.Fatalf("left behind: %q", left)
		}
		deadline := time.Now().Add(10 * time.Second)
		for s.Info().Status != protocol.StatusExited && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if _, perr := m.Restart(protocol.SessionRestartParams{SessionID: s.Info().ID}); perr != nil {
			t.Fatal(perr)
		}
	}
}

func TestHostInfoFindsPrograms(t *testing.T) {
	dir := t.TempDir()
	name := "claude"
	if runtime.GOOS == "windows" {
		name = "Claude.CMD"
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("echo"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Something of the right name that cannot be run is not the program.
	if err := os.Mkdir(filepath.Join(dir, "codex"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Join(dir, "gone")+string(os.PathListSeparator)+dir)
	found := HostInfo().Programs
	if !strings.EqualFold(found["claude"], filepath.Join(dir, name)) || found["codex"] != "" || found["git"] != "" {
		t.Fatalf("programs: %v", found)
	}
}
