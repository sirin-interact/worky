package lockfile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "worky", "workyd.lock")
	held := func(want bool) {
		t.Helper()
		if got, err := Held(path); err != nil || got != want {
			t.Errorf("held is %v, %v; want %v", got, err, want)
		}
	}
	held(false)
	if _, err := os.Stat(filepath.Dir(path)); err == nil {
		t.Error("looking for a lock made its directory")
	}
	first, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Acquire(path); !errors.Is(err, ErrHeld) {
		t.Errorf("taking a lock that is held: %v", err)
	}
	held(true)
	if err := first.Release(); err != nil {
		t.Fatal(err)
	}
	held(false)
	second, err := Acquire(path)
	if err != nil {
		t.Fatalf("taking a lock that was given back: %v", err)
	}
	if err := second.Release(); err != nil {
		t.Fatal(err)
	}
}
