package session

import (
	"cmp"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// Claude runs the status line through a shell, including Git Bash on
// Windows. Use our own absolute executable and preserve spaces in the
// path. User-specified launcher arguments never enter the shell command.
func claudeStatusLine(exe string) string {
	if !filepath.IsAbs(exe) || strings.ContainsAny(exe, "\r\n\x00") {
		return ""
	}
	escaped := strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "$", "\\$", "\x60", "\\\x60").Replace(filepath.ToSlash(exe))
	return "\"" + escaped + "\" usage claude"
}

// claudeSettings is what matters here of one of Claude's settings files.
type claudeSettings struct {
	StatusLine    map[string]any `json:"statusLine"`
	RemoteControl bool           `json:"remoteControlAtStartup"`
	EditorMode    string         `json:"editorMode"`
	Model         string         `json:"model"`
	Models        map[string]struct {
		Effort string `json:"effortLevel"`
	} `json:"modelSettings"`
}

// readSettings returns what one of Claude's settings files says, if it is
// there. The files are only read, never changed.
func readSettings(path ...string) (settings claudeSettings) {
	if data, err := os.ReadFile(filepath.Join(path...)); err == nil {
		_ = json.Unmarshal(data, &settings)
	}
	return settings
}

// envClaudeConfig names the directory Claude keeps everything in.
const envClaudeConfig = "CLAUDE_CONFIG_DIR"

// userStatusLine returns the status line the user has set up for all projects
// in the directory config, or in Claude's usual one when that is "".
func userStatusLine(config string) map[string]any {
	dir := cmp.Or(config, os.Getenv(envClaudeConfig))
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		dir = filepath.Join(home, ".claude")
	}
	return readSettings(dir, "settings.json").StatusLine
}

// claudeDefaults returns the model that the user's settings in the directory
// config name, and the effort they keep for each. Claude no longer reads a single
// one for all models from there.
func claudeDefaults(config string) protocol.AgentDefaults {
	settings := readSettings(config, "settings.json")
	own := protocol.AgentDefaults{Model: cmp.Or(os.Getenv("ANTHROPIC_MODEL"), settings.Model), Effort: os.Getenv("CLAUDE_CODE_EFFORT_LEVEL")}
	if own.Model == "default" {
		own.Model = "" // which one that is depends on the account
	}
	for id, model := range settings.Models {
		if own.Efforts == nil {
			own.Efforts = make(map[string]string, len(settings.Models))
		}
		own.Efforts[id] = model.Effort
	}
	return own
}

// projectStatusLine reports whether the project in cwd brings a status line. Its
// command can be anybody's. It is for Claude to run once the user trusts the
// project, so Worky neither replaces nor repeats it.
func projectStatusLine(cwd string) bool {
	return readSettings(cwd, ".claude", "settings.local.json").StatusLine != nil || readSettings(cwd, ".claude", "settings.json").StatusLine != nil
}

// addUsage has a status line keep the usage limits on the side. It shows what
// it showed before, or nothing. Claude gives a status line its data once, so a
// command that is there already gets a copy.
func addUsage(line map[string]any, usage string) map[string]any {
	out := map[string]any{"type": "command"}
	maps.Copy(out, line)
	command, _ := out["command"].(string)
	if out["type"] != "command" || strings.TrimSpace(command) == "" {
		return map[string]any{"type": "command", "command": usage + " >/dev/null"}
	}
	out["command"] = "input=$(cat)\nprintf %s \"$input\" | " + usage + " >/dev/null 2>&1\nprintf %s \"$input\" | {\n" + command + "\n}"
	return out
}

func programName(program string) string { return strings.ToLower(filepath.Base(program)) }

// isClaude tells Claude Code by the name of its program.
func isClaude(program string) bool {
	switch programName(program) {
	case "claude", "claude.exe", "claude.cmd", "claude.bat":
		return true
	}
	return false
}

// inlineSettings returns the settings a command line carries as JSON, and the
// arguments without them. given says that it names settings of either kind.
func inlineSettings(args []string) (settings map[string]any, rest []string, given bool) {
	for i, arg := range args {
		value, joined := strings.CutPrefix(arg, "--settings=")
		if !joined && (arg != "--settings" || i+1 >= len(args)) {
			continue
		}
		next := i + 1
		if !joined {
			value, next = args[i+1], i+2
		}
		if !strings.HasPrefix(strings.TrimSpace(value), "{") || json.Unmarshal([]byte(value), &settings) != nil {
			return nil, args, true
		}
		return settings, append(append([]string{}, args[:i]...), args[next:]...), true
	}
	return nil, args, false
}

// claudeArguments puts the settings meant for one session into a file of its
// own: the ones the command line carries as JSON, which npm's .cmd launcher
// would garble, and Worky's status line when that is wanted. It never modifies
// the user's Claude configuration. The session keeps the command as it was
// given, so a restart gets a fresh file. config is the directory Claude is told
// to use, or "", and hooks have it tell what goes on in it. They are cleared
// when the program does not get them.
func claudeArguments(program string, args []string, cwd, config string, statusLine bool, hooks *claudeHooks) ([]string, func(), error) {
	keep := func() {}
	if !isClaude(program) {
		if statusLine {
			return nil, nil, errors.New("Claude status line requires the Claude executable")
		}
		*hooks = claudeHooks{}
		return args, keep, nil
	}
	settings, rest, given := inlineSettings(args)
	if given && settings == nil {
		if statusLine {
			return nil, nil, errors.New("Claude settings already supplied")
		}
		*hooks = claudeHooks{}
		return args, keep, nil
	}
	line, own := settings["statusLine"].(map[string]any)
	if !own {
		line = userStatusLine(config)
		statusLine = statusLine && !projectStatusLine(cwd)
	}
	if len(args) > 0 && isWord(args[0]) {
		// It is a command such as auth, and some of them do not start with
		// settings. A prompt of one word goes without the hooks as well.
		*hooks = claudeHooks{}
	}
	if settings == nil && !statusLine && hooks.command == "" {
		return args, keep, nil
	}
	if settings == nil {
		settings = map[string]any{}
	}
	if statusLine {
		self, err := os.Executable()
		if err != nil || claudeStatusLine(self) == "" {
			return nil, nil, errors.New("cannot locate Worky usage command")
		}
		settings["statusLine"] = addUsage(line, claudeStatusLine(self))
	}
	if hooks.command != "" {
		addHooks(settings, *hooks)
	}
	f, err := os.CreateTemp("", "worky-claude-*.json")
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { _ = os.Remove(f.Name()) }
	writeErr := json.NewEncoder(f).Encode(settings)
	closeErr := f.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		cleanup()
		return nil, nil, err
	}
	input := f.Name()
	if ext := strings.ToLower(filepath.Ext(program)); ext == ".cmd" || ext == ".bat" {
		input = settingsArgument(input)
	}
	return append([]string{"--settings", input}, rest...), cleanup, nil
}
