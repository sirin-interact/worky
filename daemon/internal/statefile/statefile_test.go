package statefile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type state struct {
	Name string `json:"name"`
}

func TestWriteAndRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "worky", "state.json")
	got := state{Name: "untouched"}
	if err := Read(path, &got); err != nil || got.Name != "untouched" {
		t.Fatalf("a missing file: %+v, %v", got, err)
	}
	for _, name := range []string{"하나", "two"} {
		if err := Write(path, state{Name: name}); err != nil {
			t.Fatal(err)
		}
		if err := Read(path, &got); err != nil || got.Name != name {
			t.Errorf("got %+v, %v; want %q", got, err, name)
		}
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Errorf("left behind: %v, %v", entries, err)
	}

	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Read(path, &got); !errors.Is(err, ErrBroken) {
		t.Errorf("a broken file: %v", err)
	}
	if got, err := Load[state](path); err != nil || got != (state{}) {
		t.Errorf("loading a broken file: %+v, %v", got, err)
	}
	if data, err := os.ReadFile(path + ".bad"); err != nil || string(data) != "{" {
		t.Errorf("the broken file was not kept: %q, %v", data, err)
	}
	if got, err := Load[state](path); err != nil || got != (state{}) {
		t.Errorf("loading a file that is not there: %+v, %v", got, err)
	}
}
