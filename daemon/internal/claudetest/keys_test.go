package claudetest

import (
	"strings"
	"testing"
	"time"
)

// A terminal can cut what is typed anywhere, also in the middle of a key.
func TestWhole(t *testing.T) {
	typed := "a" + string(pasteBegin) + "one\r두" + string(pasteEnd) + "\x1b[A\r"
	for at := 1; at < len(typed); at++ {
		read := make(chan []byte)
		go func() {
			defer close(read)
			read <- []byte(typed[:at])
			read <- []byte(typed[at:])
		}()
		var got []string
		for p := range whole(read) {
			got = append(got, string(p))
		}
		if strings.Join(got, "") != typed {
			t.Fatalf("cut at %d it is %q", at, got)
		}
		for _, p := range got[:len(got)-1] {
			if isCut([]byte(p)) {
				t.Errorf("cut at %d a key is in two: %q", at, got)
			}
		}
	}
	read := make(chan []byte)
	defer close(read)
	keys := whole(read)
	read <- []byte("\x1b")
	select {
	case p := <-keys:
		if string(p) != "\x1b" {
			t.Errorf("Escape is %q", p)
		}
	case <-time.After(5 * time.Second):
		t.Error("Escape does not get through")
	}
}
