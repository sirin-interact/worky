package termlog

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"testing"
)

func lowerBlockSize(t testing.TB, size int) {
	before := blockSize
	blockSize = size
	t.Cleanup(func() { blockSize = before })
}

// agentOutput looks like what an agent at work puts out: a few lines that it
// draws again and again, with some text in between.
func agentOutput(size int) []byte {
	var out bytes.Buffer
	for i := 0; out.Len() < size; i++ {
		if i%20 == 0 {
			fmt.Fprintf(&out, "\x1b[4A\x1b[J● Reading src/file%d.tsx, line %d\r\n\r\n\r\n\r\n\r\n", i, rand.IntN(9999))
		}
		fmt.Fprintf(&out, "\x1b[4A\x1b[38;5;174m✻ Working… \x1b[2m(%ds · ↑ %d tokens)\x1b[0m\x1b[K\r\n> \x1b[K\r\n\r\n\r\n", i/10, i*37)
	}
	return out.Bytes()[:size]
}

func noise(size int) []byte {
	out := make([]byte, size)
	for i := range out {
		out[i] = byte(rand.Uint32())
	}
	return out
}

// held is how much memory the output in b takes.
func held(b *blocks) int {
	n := cap(b.last) + cap(b.open)
	for _, block := range b.full {
		n += cap(block.data)
	}
	return n
}

// Two readers that take turns, one of them far behind, both get the output
// as it was, whether or not it could be compressed.
func TestReplayOfManyBlocks(t *testing.T) {
	output := append(append(agentOutput(5*blockSize/2), noise(3*blockSize)...), agentOutput(4*blockSize+17)...)
	l := New(Options{Capacity: len(output), Cols: 80, Rows: 24})
	for rest := output; len(rest) > 0; {
		n := min(1+rand.IntN(50000), len(rest))
		l.Write(rest[:n])
		rest = rest[n:]
	}
	all, half := l.Open(u64(0), nil).Cursor, l.Open(u64(uint64(len(output)/2)), nil).Cursor
	var fromStart, fromHalf []byte
	for {
		a, more := l.Next(&all, nil, 40000)
		fromStart = append(fromStart, a.Data...)
		b, moreToo := l.Next(&half, nil, 7001)
		fromHalf = append(fromHalf, b.Data...)
		if !more && !moreToo {
			break
		}
	}
	if !bytes.Equal(fromStart, output) || !bytes.Equal(fromHalf, output[len(output)/2:]) {
		t.Fatal("a replay is not what was written")
	}
	if tail := l.Tail(3 * blockSize); !bytes.Equal(tail, output[len(output)-3*blockSize:]) {
		t.Fatal("the tail is not what was written")
	}
}

func TestHistoryTakesLittleMemory(t *testing.T) {
	l := New(Options{Cols: 80, Rows: 24})
	l.Write([]byte("$ "))
	if n := held(&l.output); n > 1024 {
		t.Errorf("a prompt takes %d bytes", n)
	}
	output := agentOutput(DefaultCapacity + 3*blockSize)
	for rest := output; len(rest) > 0; {
		n := min(32<<10, len(rest))
		l.Write(rest[:n])
		rest = rest[n:]
	}
	if n := held(&l.output); n > DefaultCapacity/4 {
		t.Errorf("a full history takes %d bytes", n)
	}
	s := l.Open(nil, nil)
	want := output[int(s.Cursor.Offset)-2:]
	if got := drain(t, l, &s.Cursor, 100000); got != string(want) {
		t.Error("the replay is not what was written")
	}
	if l.output.open != nil {
		t.Error("an old block stays open after everyone has read it")
	}
	l.Restart()
	if n := held(&l.output); n != 0 {
		t.Errorf("a history that begins again takes %d bytes", n)
	}
}

func BenchmarkWrite(b *testing.B) {
	output := agentOutput(1 << 20)
	b.SetBytes(int64(len(output)))
	l := New(Options{Cols: 80, Rows: 24})
	for b.Loop() {
		for rest := output; len(rest) > 0; rest = rest[min(8<<10, len(rest)):] {
			l.Write(rest[:min(8<<10, len(rest))])
		}
	}
	b.ReportMetric(float64(held(&l.output)), "kept-bytes")
}
