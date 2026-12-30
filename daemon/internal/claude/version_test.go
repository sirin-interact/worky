package claude

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// A computer that is busy once must not cost the view until the daemon starts
// again.
func TestVersionIsAskedForAgain(t *testing.T) {
	was := askVersion
	defer func() { askVersion = was }()
	program := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(program, []byte("one"), 0o700); err != nil {
		t.Fatal(err)
	}
	asked := 0
	answer := func(version string, err error) {
		askVersion = func(string) (string, error) { asked++; return version, err }
	}
	answer("", errors.New("too slow"))
	if Works(program) || Works(program) || asked != 2 {
		t.Errorf("asked %d times", asked)
	}
	answer("2.1.340 (Claude Code)", nil)
	if !Works(program) || !Works(program) || asked != 3 {
		t.Errorf("asked %d times", asked)
	}
	if err := os.WriteFile(program, []byte("another"), 0o700); err != nil {
		t.Fatal(err)
	}
	answer("2.1.339 (Claude Code)", nil)
	if Works(program) || Works(program) || asked != 4 {
		t.Errorf("asked %d times", asked)
	}
}
