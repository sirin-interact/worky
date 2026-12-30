package termlog

import (
	"bytes"
	"testing"
)

// Wherever a client starts and however much the log has dropped, it gets the
// output as it was from there on, without a gap.
func FuzzReplay(f *testing.F) {
	f.Add([]byte("hello \x1b[31mred\x1b[0m 한글"), uint8(3), uint16(5), uint16(4))
	f.Add(bytes.Repeat([]byte("line\r\n"), 50), uint8(7), uint16(0), uint16(300))
	f.Add(bytes.Repeat([]byte("-"), 200), uint8(30), uint16(100), uint16(150))
	lowerBlockSize(f, 24)
	f.Fuzz(func(t *testing.T, output []byte, size uint8, backlog, from uint16) {
		l := New(Options{Capacity: 64, CheckpointEvery: 8, Cols: 80, Rows: 24})
		for i, rest := 0, output; len(rest) > 0; i++ {
			n := min(int(size)+1, len(rest))
			l.Write(rest[:n])
			rest = rest[n:]
			if i%3 == 0 {
				l.Resize(80, uint16(20+i%5))
			}
		}
		if l.Head() != uint64(len(output)) {
			t.Fatalf("the log ends at %d of %d", l.Head(), len(output))
		}
		wanted, start := uint64(backlog), uint64(from)
		for _, s := range []Start{l.Open(nil, nil), l.Open(nil, &wanted), l.Open(&start, nil)} {
			at := s.Cursor.Offset
			if at > uint64(len(output)) {
				t.Fatalf("a replay begins at %d of %d", at, len(output))
			}
			for {
				item, ok := l.Next(&s.Cursor, nil, 5)
				if !ok {
					break
				}
				switch item.Kind {
				case Truncated:
					t.Fatalf("a replay from %d is truncated at once", at)
				case Output:
					end := item.Offset + uint64(len(item.Data))
					if item.Offset != at || end > uint64(len(output)) || !bytes.Equal(item.Data, output[at:end]) {
						t.Fatalf("at %d came %q from %d", at, item.Data, item.Offset)
					}
					at = end
				}
			}
			if at != uint64(len(output)) {
				t.Errorf("a replay ended at %d of %d", at, len(output))
			}
		}
	})
}
