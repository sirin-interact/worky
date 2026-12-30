package account

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestFoldersThatAgentsRemember(t *testing.T) {
	home := t.TempDir()
	t.Setenv(envClaudeHome, home)
	t.Setenv(envCodexHome, home)
	if got := Folders(); len(got) != 0 {
		t.Fatalf("without any files: %q", got)
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(home, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Only what is directly in projects is a folder, wherever else a key by that
	// name may be.
	write(".claude.json", `{"numStartups": 3, "tips": {"projects": {"/no": {}}, "list": [1, [2, {"projects": 1}], "]"]},
		"projects": {"/work/one": {"history": [{"display": "a secret", "projects": {"/no/more": 1}}], "allowedTools": []}, "C:/Users/me/두 번째": null},
		"later": {"/no": 1}}`)
	write("config.toml", "model = \"x\"\n[projects.\"/work/three\"]\ntrust_level = \"trusted\"\n[projects.'C:\\four']\ntrust_level = \"trusted\"\n[mcp_servers.projects]\ncommand = \"/no\"\n")
	got := Folders()
	slices.Sort(got)
	if want := []string{"/work/one", "/work/three", "C:/Users/me/두 번째", `C:\four`}; !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	before, _ := os.ReadDir(home)
	if len(before) != 2 {
		t.Fatal("something was written")
	}
	// What is broken gives what comes before the break, and never an error.
	for _, text := range []string{"", "[]", `{"projects": 1}`, `{"projects": {"/a": {`, `{"a": [`, `{"projects": {"/a": 1}`, "\xff"} {
		if got := claudeFolders(keep(t, home, text)); len(got) > 1 || len(got) == 1 && got[0] != "/a" {
			t.Errorf("%q: %q", text, got)
		}
	}
	if got := codexFolders(keep(t, home, "[projects")); got != nil {
		t.Errorf("got %q", got)
	}
	if got := claudeFolders(home); got != nil {
		t.Errorf("a folder in its place: %q", got)
	}
	big := keep(t, home, `{"cache": "`+strings.Repeat("x", 1<<20)+`", "projects": {"/late": {}}}`)
	if got := claudeFolders(big); !slices.Equal(got, []string{"/late"}) {
		t.Errorf("after a long value: %q", got)
	}
}

func keep(t *testing.T, dir, text string) string {
	t.Helper()
	path := filepath.Join(dir, "other")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
