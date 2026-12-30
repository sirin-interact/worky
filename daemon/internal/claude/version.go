package claude

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/session"
)

// The first version of Claude Code that the view works with. Before it, hooks
// could not always reach an address on the same machine, and a key could answer
// a dialog that had just opened. An older one keeps the hooks it always had,
// and shows its terminal only.
var oldest = [3]int{2, 1, 340}

var versionText = regexp.MustCompile(`\b(\d+)\.(\d+)\.(\d+)\b`)

type versions struct {
	mu    sync.Mutex
	known map[string]bool // by the file, its size and its time
}

var seen = versions{known: make(map[string]bool)}

// Works reports whether the Claude Code in a file is new enough. The answer is
// kept for as long as the file is the same.
func Works(program string) bool {
	info, err := os.Stat(program)
	if err != nil {
		return false
	}
	key := program + "|" + strconv.FormatInt(info.Size(), 10) + "|" + info.ModTime().String()
	seen.mu.Lock()
	defer seen.mu.Unlock()
	works, ok := seen.known[key]
	if !ok {
		works = newEnough(versionOf(program))
		seen.known[key] = works
	}
	return works
}

// Prepare finds out about the Claude Code there is, so that the first session
// does not wait for that.
func Prepare() {
	if program := session.ClaudeProgram(); program != "" {
		Works(program)
	}
}

func newEnough(version string) bool {
	m := versionText.FindStringSubmatch(version)
	if m == nil {
		return false
	}
	for i, least := range oldest {
		n, _ := strconv.Atoi(m[i+1])
		if n != least {
			return n > least
		}
	}
	return true
}

// versionOf looks beside the program first, since running it takes a second.
func versionOf(program string) string {
	paths := []string{program}
	if to, err := filepath.EvalSymlinks(program); err == nil && to != program {
		paths = append(paths, to)
	}
	for _, path := range paths {
		dir := filepath.Dir(path)
		for _, name := range []string{
			filepath.Join(dir, "package.json"), filepath.Join(dir, "..", "package.json"),
			filepath.Join(dir, "node_modules", "@anthropic-ai", "claude-code", "package.json"),
		} {
			var p struct{ Name, Version string }
			if data, err := os.ReadFile(name); err == nil && json.Unmarshal(data, &p) == nil && p.Name == "@anthropic-ai/claude-code" {
				return p.Version
			}
		}
		if filepath.Base(dir) == "versions" { // the native installer's
			return filepath.Base(path)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, "--version")
	session.HideWindow(cmd)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
