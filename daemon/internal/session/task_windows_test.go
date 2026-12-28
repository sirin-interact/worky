package session

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestAgentRestartUsesNpmEntryWithoutPrompt(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "node_modules", "@openai", "codex", "bin", "codex.js")
	if err := os.MkdirAll(filepath.Dir(entry), 0o755); err != nil {
		t.Fatal(err)
	}
	// Prefer the first supported installation on PATH, skip scripts that
	// cannot be launched directly and never use a node.cmd wrapper.
	later := t.TempDir()
	node := filepath.Join(later, "node.exe")
	for _, name := range []string{
		filepath.Join(dir, "codex.cmd"), entry, filepath.Join(later, "codex.exe"),
		filepath.Join(dir, "node.cmd"), node, filepath.Join(dir, "gemini.ps1"),
	} {
		if err := os.WriteFile(name, nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+";"+later)
	t.Setenv("PATHEXT", ".PS1;.EXE;.CMD")
	old := TaskAgents
	t.Cleanup(func() { TaskAgents = old })
	TaskAgents = sync.OnceValue(discoverTaskAgents)
	if got := TaskAgents(); !slices.Equal(got, []string{"codex"}) {
		t.Fatalf("available agents: %q", got)
	}

	command := []string{"codex"}
	task := "Check & keep %PATH% literal"
	argv, perr := agentCommand(command, &task)
	if perr != nil || len(argv) != 3 || !strings.HasSuffix(argv[2], task) {
		t.Fatalf("launch: %q, %v", argv, perr)
	}
	again, perr := agentCommand(command, nil)
	if perr != nil || !slices.Equal(again, argv[:2]) || !strings.EqualFold(again[0], node) || again[1] != entry {
		t.Fatalf("restart: %q, %v", again, perr)
	}
}
