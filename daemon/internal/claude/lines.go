package claude

import (
	"bytes"
	"io"
	"os"
)

const (
	chunk = 64 << 10
	// The longest line that is read. One with a few pictures has some MiB.
	maxLine = 64 << 20
)

// back reads the lines of a file from a place towards its start. A
// conversation can have hundreds of MiB, and only its end is of interest.
type back struct {
	r    io.ReaderAt
	from int64 // where buf begins in the file
	buf  []byte
	read int64 // how much was read
}

// backFrom returns a reader for the lines that end at or before end.
func backFrom(r io.ReaderAt, end int64) *back { return &back{r: r, from: end} }

// next returns the line before the ones there were, without its end, and where
// it begins. The line is good until the next call.
func (b *back) next() (line []byte, at int64, err error) {
	size := int64(chunk)
	for {
		// The end of the line itself does not count.
		text := bytes.TrimSuffix(b.buf, []byte("\n"))
		if i := bytes.LastIndexByte(text, '\n'); i >= 0 {
			line, at = text[i+1:], b.from+int64(i)+1
			b.buf = b.buf[:i+1]
			return line, at, nil
		}
		if b.from == 0 {
			if len(b.buf) == 0 {
				return nil, 0, io.EOF
			}
			b.buf = nil
			return text, 0, nil
		}
		size = min(size, b.from)
		if int64(len(b.buf))+size > maxLine {
			return nil, 0, io.ErrShortBuffer
		}
		more := make([]byte, size, size+int64(len(b.buf)))
		if _, err := b.r.ReadAt(more, b.from-size); err != nil {
			return nil, 0, err
		}
		b.read += size
		b.from -= size
		b.buf = append(more, b.buf...)
		size *= 2 // so that a long line is not copied again and again
	}
}

// ends returns where the last whole line of a file ends.
func ends(f *os.File) (int64, error) {
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	end := info.Size()
	buf := make([]byte, 4<<10)
	for end > 0 {
		n := min(int64(len(buf)), end)
		if _, err := f.ReadAt(buf[:n], end-n); err != nil {
			return 0, err
		}
		if i := bytes.LastIndexByte(buf[:n], '\n'); i >= 0 {
			return end - n + int64(i) + 1, nil
		}
		end -= n
	}
	return 0, nil
}

// lineAt returns the line that begins at a place.
func lineAt(f *os.File, at int64) ([]byte, error) {
	var line []byte
	for size := int64(chunk); ; size *= 2 {
		buf := make([]byte, size)
		n, err := f.ReadAt(buf, at+int64(len(line)))
		if i := bytes.IndexByte(buf[:n], '\n'); i >= 0 {
			return append(line, buf[:i]...), nil
		}
		line = append(line, buf[:n]...)
		if err != nil || len(line) > maxLine {
			return nil, io.ErrUnexpectedEOF
		}
	}
}
