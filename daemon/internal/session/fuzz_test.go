package session

import (
	"testing"
	"unicode"
	"unicode/utf8"
)

// Titles come out of a program's output, in pieces of any size.
func FuzzTitle(f *testing.F) {
	f.Add([]byte("\x1b]0;fix login\x07"), uint8(3))
	f.Add([]byte("\x1b]2;한글\x1b\\text\x1b]0;\xff\x07"), uint8(1))
	f.Fuzz(func(t *testing.T, output []byte, size uint8) {
		var whole, pieces titleScanner
		want, found := whole.write(output)
		var got string
		var ok bool
		for rest := output; len(rest) > 0; {
			n := min(int(size)+1, len(rest))
			if title, seen := pieces.write(rest[:n]); seen {
				got, ok = title, true
			}
			rest = rest[n:]
		}
		if got != want || ok != found {
			t.Errorf("in one piece %q, %v; in pieces %q, %v", want, found, got, ok)
		}
		if !utf8.ValidString(got) {
			t.Errorf("the title %q is not valid", got)
		}
		for _, r := range got {
			if unicode.IsControl(r) {
				t.Errorf("the title %q has a control character", got)
			}
		}
		taskOf(got)
		if model := cleanModel(string(output)); !utf8.ValidString(model) || utf8.RuneCountInString(model) > maxModel {
			t.Errorf("the model %q", model)
		}
	})
}
