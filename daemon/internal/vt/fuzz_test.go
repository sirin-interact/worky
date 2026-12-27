package vt

import (
	"bytes"
	"testing"
)

// Whatever a program prints, the tracker has to come to the same end however
// the output was cut into pieces, and what it restores has to restore that.
func FuzzTracker(f *testing.F) {
	for _, seed := range []string{
		"hello", "\x1b[?1049h\x1b[?25l", "\x1b]0;제목\x07", "\x1b[>1u\x1b[<1u\x1b[=5;2u", "\x1bP1$r0m\x1b\\",
		"\x1b[!p\x1b[4 q", "한글\x1b[31m\xed\x95", "\x1b[>4;2m\x1b=\x1bc", "\x1b[c\x1b[0c\x1b[1;2c", "\x1b[99999999999999999999h",
	} {
		f.Add([]byte(seed), uint8(1))
	}
	f.Fuzz(func(t *testing.T, output []byte, size uint8) {
		var whole, pieces Tracker
		whole.Write(output)
		for rest := output; len(rest) > 0; {
			n := min(int(size)+1, len(rest))
			pieces.Write(rest[:n])
			rest = rest[n:]
		}
		if whole.Safe() != pieces.Safe() || whole.AltScreen() != pieces.AltScreen() {
			t.Errorf("in one piece: safe %v, alt %v; in pieces: safe %v, alt %v",
				whole.Safe(), whole.AltScreen(), pieces.Safe(), pieces.AltScreen())
		}
		if a, b := whole.TakePrimaryDA(), pieces.TakePrimaryDA(); a != b {
			t.Errorf("%d queries in one piece, %d in pieces", a, b)
		}
		restored := whole.Restore()
		if !bytes.Equal(restored, pieces.Restore()) {
			t.Errorf("in one piece it restores %q, in pieces %q", restored, pieces.Restore())
		}

		var fresh Tracker
		fresh.Write(restored)
		if !fresh.Safe() {
			t.Errorf("%q ends in the middle of something", restored)
		}
		if again := fresh.Restore(); !bytes.Equal(again, restored) {
			t.Errorf("restored %q leads to %q", restored, again)
		}
	})
}
