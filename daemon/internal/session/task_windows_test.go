package session

import (
	"os"
	"os/exec"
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
	if got := TaskAgents(); !slices.Equal(got, []string{"codex"}) {
		t.Fatalf("available agents: %q", got)
	}
	if got := HostInfo().TaskAgents; !slices.Equal(got, []string{"codex"}) {
		t.Fatalf("available agents, told later: %q", got)
	}

	command := []string{"codex"}
	task := "Check & keep %PATH% literal"
	program, args, perr := agentCommand(command, &task)
	if perr != nil || len(program) != 2 || len(args) != 1 || !strings.HasSuffix(args[0], task) {
		t.Fatalf("launch: %q %q, %v", program, args, perr)
	}
	// Antigravity comes as a program of its own. A script by its name is not it.
	if err := os.WriteFile(filepath.Join(dir, "agy.cmd"), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := taskProgram("agy"); got != nil {
		t.Fatalf("agy from a script: %q", got)
	}
	native := filepath.Join(dir, "agy.exe")
	if err := os.WriteFile(native, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	agy, rest, perr := agentCommand([]string{"agy", "--effort", "high"}, &task)
	if perr != nil || !slices.Equal(agy, []string{native}) || len(rest) != 4 || rest[2] != "--prompt-interactive" || !strings.HasSuffix(rest[3], task) {
		t.Fatalf("agy: %q %q, %v", agy, rest, perr)
	}
	again, args, perr := agentCommand(command, nil)
	if perr != nil || !slices.Equal(again, program) || len(args) != 0 || !strings.EqualFold(again[0], node) || again[1] != entry {
		t.Fatalf("restart: %q %q, %v", again, args, perr)
	}
	// What cmd.exe would garble goes to the program itself.
	options := []string{"-m", "one", "fix \"this\" & that"}
	program, args, perr = agentCommand(append([]string{"codex"}, options...), nil)
	if perr != nil || !slices.Equal(program, again) || !slices.Equal(args, options) {
		t.Fatalf("options: %q %q, %v", program, args, perr)
	}
}

func TestBatchArgumentsArriveAsTheyWere(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "show.cmd")
	spaced := filepath.Join(dir, "with space", "show.cmd")
	if err := os.Mkdir(filepath.Dir(spaced), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{plain, spaced} {
		if err := os.WriteFile(path, []byte("@echo off\r\necho [%~1][%~2]\r\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	show := func(path string, args ...string) string {
		t.Helper()
		program, args, err := launchCommand(path, args)
		if err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(program, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if !strings.Contains(plain, " ") {
		if got := show(plain, "fix the bug", "two"); got != "[fix the bug][two]" {
			t.Fatal(got)
		}
	}
	if got := show(spaced, "one", "two"); got != "[one][two]" {
		t.Fatal(got)
	}
	// cmd.exe would take these apart, or run them.
	for _, args := range [][]string{{"a & calc"}, {"%PATH%"}, {"a\nb"}, {`say "hi"`}} {
		if _, _, err := launchCommand(plain, args); err == nil {
			t.Fatalf("accepted %q", args)
		}
	}
	if _, _, err := launchCommand(spaced, []string{"fix the bug"}); err == nil {
		t.Fatal("accepted a quoted argument after a quoted path")
	}
}
