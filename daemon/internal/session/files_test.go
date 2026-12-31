package session

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/termlog"
)

func TestFilesGoAlongWithATask(t *testing.T) {
	m := NewManager(termlog.Options{})
	dir := filepath.Join(t.TempDir(), "sent")
	m.SetFiles(dir)
	from := m.uploads()
	put := func(name string) string {
		path := filepath.Join(from, name)
		if err := os.WriteFile(path, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	take := func(agent, task string, files ...string) (string, []string, func(), *protocol.Error) {
		text, pictures, back, perr := m.takeFiles("s_1", protocol.SessionCreateParams{Command: []string{agent}, Task: &task, Files: files})
		if perr != nil {
			return "", nil, nil, perr
		}
		return *text, pictures, back, nil
	}
	picture, notes := put("a1b2c3d4e-shot.PNG"), put("a1b2c3d4f-my notes.txt")
	moved := func(path string) string { return filepath.Join(dir, "s_1", filepath.Base(path)) }

	text, pictures, back, perr := take("claude", "Look ", picture, notes)
	mention := func(path string) string {
		if strings.Contains(path, " ") {
			return `@"` + path + `"`
		}
		return "@" + path
	}
	if want := "Look " + mention(moved(picture)) + " " + mention(moved(notes)); perr != nil || text != want || pictures != nil {
		t.Fatalf("claude: %q, want %q, %q, %v", text, want, pictures, perr)
	}
	if data, err := os.ReadFile(moved(notes)); err != nil || string(data) != "a1b2c3d4f-my notes.txt" {
		t.Fatalf("a file is not with the session: %q, %v", data, err)
	}
	// Nothing has started, and they can be sent again.
	back()
	if _, err := os.Stat(filepath.Join(dir, "s_1")); err == nil {
		t.Error("the directory of a session that never was is still there")
	}
	text, pictures, back, perr = take("codex", "Look", picture, notes)
	if perr != nil || text != "Look\n"+moved(notes) || !slices.Equal(pictures, []string{moved(picture)}) {
		t.Fatalf("codex: %q %q, %v", text, pictures, perr)
	}
	back()
	// Without a word the names are all there is to begin with.
	if text, pictures, back, perr = take("codex", " ", picture); perr != nil || text != moved(picture) || pictures != nil {
		t.Fatalf("codex without a word: %q %q, %v", text, pictures, perr)
	}
	back()

	// Only what was uploaded for this is moved, and then all of it or nothing.
	outside := filepath.Join(t.TempDir(), "mine.txt")
	if err := os.WriteFile(outside, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, wrong := range []string{outside, filepath.Join(from, "gone.txt"), from, filepath.Join(from, "..", "x"), "a1b2c3d4e-shot.PNG", from + string(filepath.Separator)} {
		if _, _, _, perr := take("claude", "Look", picture, wrong); perr == nil {
			t.Errorf("%q is taken", wrong)
		}
		if _, err := os.Stat(picture); err != nil {
			t.Fatalf("beside %q another one is gone: %v", wrong, err)
		}
	}
	if _, err := os.Stat(outside); err != nil {
		t.Error("a file of the user's was moved")
	}
	if _, _, _, perr := m.takeFiles("s_1", protocol.SessionCreateParams{Command: []string{"claude"}, Files: []string{picture}}); perr == nil {
		t.Error("files go without a task")
	}
	// A start that fails gives them back.
	task := "Look"
	if _, perr := m.Create(protocol.SessionCreateParams{Cwd: t.TempDir(), Cols: 80, Rows: 24, Command: []string{"sh"}, Task: &task, Files: []string{picture}}); perr == nil {
		t.Error("a shell takes a task")
	}
	if _, err := os.Stat(picture); err != nil {
		t.Errorf("after a start that failed: %v", err)
	}
}

func TestDumbTerminalIsNotPassedOn(t *testing.T) {
	is := func(env []string) string {
		for _, entry := range env {
			if value, ok := strings.CutPrefix(entry, "TERM="); ok {
				return value
			}
		}
		return ""
	}
	if got := is(buildEnv([]string{"A=1", "TERM=dumb"})); got != "xterm-256color" {
		t.Errorf("a program gets TERM=%q", got)
	}
	// Who asks for it in a session gets it.
	if got := is(buildEnv([]string{"TERM=dumb"}, map[string]string{"TERM": "dumb"})); got != "dumb" {
		t.Errorf("one that asks for it gets TERM=%q", got)
	}
}
