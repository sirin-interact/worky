package termlog

import "testing"

func TestTailWrapAndOwnership(t *testing.T) {
	l := New(Options{Capacity: 8, Cols: 80, Rows: 24})
	if b := l.Tail(30); len(b) != 0 {
		t.Fatalf("empty log: %q", b)
	}
	l.Write([]byte("012345"))
	l.Write([]byte("6789"))
	b := l.Tail(4)
	if string(b) != "6789" {
		t.Fatalf("wrapped tail: %q", b)
	}
	b[0] = 'X'
	if got := string(l.Tail(30)); got != "23456789" || l.Head() != 10 {
		t.Fatalf("tail changed log: %q, head %d", got, l.Head())
	}
}
