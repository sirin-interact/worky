package session

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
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

// isClaude tells Claude Code by the name of its program.
func isClaude(program string) bool {
	switch strings.ToLower(filepath.Base(program)) {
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
// would garble, and Worky's status line when that is wanted. It never reads or
// modifies the user's Claude configuration. The session keeps the command as it
// was given, so a restart gets a fresh file.
func claudeArguments(program string, args []string, statusLine bool) ([]string, func(), error) {
	keep := func() {}
	if !isClaude(program) {
		if statusLine {
			return nil, nil, errors.New("Claude status line requires the Claude executable")
		}
		return args, keep, nil
	}
	settings, rest, given := inlineSettings(args)
	if given && settings == nil {
		if statusLine {
			return nil, nil, errors.New("Claude settings already supplied")
		}
		return args, keep, nil
	}
	if settings == nil && !statusLine {
		return args, keep, nil
	}
	if settings == nil {
		settings = map[string]any{}
	}
	if statusLine {
		own, err := os.Executable()
		if err != nil || claudeStatusLine(own) == "" {
			return nil, nil, errors.New("cannot locate Worky usage command")
		}
		settings["statusLine"] = map[string]string{"type": "command", "command": claudeStatusLine(own)}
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
