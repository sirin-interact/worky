package termlog

import (
	"bytes"
	"compress/flate"
	"io"
	"sync"
)

// blockSize is how much output one block holds. It is small enough to read
// one from the middle of a long history in no time, and large enough to
// compress well. Tests lower it.
var blockSize = 64 << 10

// blocks holds a run of output. Terminal output repeats itself a lot, and
// what is more than a screen or two old is hardly ever read again. So all but
// the end of it is kept compressed, which takes about a tenth of the space.
type blocks struct {
	full []block // of blockSize bytes each
	last []byte  // what came after them, less than blockSize

	// The block read last, so that a reader does not expand it for every
	// piece it takes.
	open   []byte
	openAt uint64

	start, end uint64 // the offsets of the first byte kept and past the last
}

type block struct {
	data   []byte
	packed bool
}

// append adds p at the end.
func (b *blocks) append(p []byte) {
	b.end += uint64(len(p))
	for len(p) > 0 {
		n := min(len(p), blockSize-len(b.last))
		b.last = append(b.last, p[:n]...)
		p = p[n:]
		if len(b.last) < blockSize {
			break
		}
		// The readers that follow the output are about here, so this block
		// stays as it is until the next one is full.
		if n := len(b.full); n > 0 {
			b.full[n-1] = pack(b.full[n-1])
		}
		b.full = append(b.full, block{data: b.last})
		b.last = nil
	}
}

// dropBefore lets go of the blocks that end at or before offset.
func (b *blocks) dropBefore(offset uint64) {
	n := 0
	for n < len(b.full) && b.start+uint64(blockSize) <= offset {
		b.full[n] = block{}
		b.start += uint64(blockSize)
		n++
	}
	if b.full = b.full[n:]; b.open != nil && b.openAt < b.start {
		b.open = nil
	}
}

// reset forgets everything. The next byte is the one at offset.
func (b *blocks) reset(offset uint64) { *b = blocks{start: offset, end: offset} }

// read appends the n bytes from offset on to dst. All of them must be there.
func (b *blocks) read(dst []byte, offset uint64, n int) []byte {
	for n > 0 {
		i := int(offset-b.start) / blockSize
		data := b.last
		if i < len(b.full) {
			data = b.expand(i)
		}
		data = data[int(offset-b.start)%blockSize:]
		data = data[:min(n, len(data))]
		dst = append(dst, data...)
		offset += uint64(len(data))
		n -= len(data)
	}
	if offset == b.end {
		// This reader has caught up and needs no old block for now.
		b.open = nil
	}
	return dst
}

func (b *blocks) expand(i int) []byte {
	if !b.full[i].packed {
		return b.full[i].data
	}
	at := b.start + uint64(i*blockSize)
	if b.open == nil || b.openAt != at {
		b.open, b.openAt = unpack(b.full[i].data), at
	}
	return b.open
}

// A compressor takes more space than several blocks, so all logs share a few.
var packers = sync.Pool{New: func() any {
	w, err := flate.NewWriter(nil, flate.BestSpeed)
	if err != nil {
		panic(err) // the level is a valid one
	}
	return w
}}

func pack(b block) block {
	if b.packed {
		return b
	}
	var out bytes.Buffer
	w := packers.Get().(*flate.Writer)
	defer packers.Put(w)
	w.Reset(&out)
	// Neither can fail, as a Buffer takes everything.
	_, _ = w.Write(b.data)
	_ = w.Close()
	if out.Len() > len(b.data)*3/4 {
		return b // not worth it
	}
	return block{data: bytes.Clone(out.Bytes()), packed: true}
}

func unpack(data []byte) []byte {
	out := make([]byte, blockSize)
	if _, err := io.ReadFull(flate.NewReader(bytes.NewReader(data)), out); err != nil {
		panic("termlog: a block does not expand: " + err.Error())
	}
	return out
}
