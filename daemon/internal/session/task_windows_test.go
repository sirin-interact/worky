package session

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAgentRestartUsesNpmEntryWithoutPrompt(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "node_modules", "@openai", "codex", "bin", "codex.js")
	if err := os.MkdirAll(filepath.Dir(entry), 0o755); err != nil {
		t.Fatal(err)
	}
	node := filepath.Join(dir, "node.exe")
	for _, name := range []string{filepath.Join(dir, "codex.cmd"), node, entry} {
		if err := os.WriteFile(name, nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	t.Setenv("PATHEXT", ".EXE;.CMD")
	old := TaskAgents
	t.Cleanup(func() { TaskAgents = old })
	TaskAgents = func() []string { return []string{"codex"} }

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
