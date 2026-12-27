package logfile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestStartsOverWhenLarge(t *testing.T) {
	path := filepath.Join(t.TempDir(), "worky", "workyd.log")
	entry := strings.Repeat("x", 39) + "\n"

	l, err := Open(path, 100)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, err := l.Write([]byte(entry)); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if got := read(t, path); got != entry {
		t.Errorf("the log holds %d bytes, want the last entry only", len(got))
	}
	if got := read(t, path+".1"); got != entry+entry {
		t.Errorf("the part before holds %d bytes, want two entries", len(got))
	}

	// Another run goes on where this one stopped.
	if l, err = Open(path, 100); err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, err := l.Write([]byte("more\n")); err != nil {
		t.Fatal(err)
	}
	if got := read(t, path); got != entry+"more\n" {
		t.Errorf("after opening it again: %q", got)
	}
}
