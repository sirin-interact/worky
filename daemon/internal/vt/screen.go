package vt

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Screen is what a terminal shows, as far as it takes to see what has the
// focus before keys are sent to a program. It is made for that moment and then
// thrown away: nothing that is shown to a user comes from it, and the output
// goes to the clients as it is.
//
// It knows what programs that draw line by line use. What it does not know it
// leaves out, so a reader has to be content with not finding what it looks for.
type Screen struct {
	Cols, Rows int
	// X and Y are where the cursor is, from 0, and Cursor whether it is shown.
	X, Y   int
	Cursor bool

	cells    []Cell
	other    []Cell // of the screen that is not in use
	alt      bool
	dim      bool
	wrap     bool // the next character goes to the next line
	top, end int  // the lines that scroll
	saveX    int
	saveY    int
	lastRune rune
	p        Tracker // reads the sequences
	partial  [utf8.UTFMax]byte
	partialN int
}

// Cell is one place on a screen. Rune is 0 where nothing was written, and at
// the second half of a wide character.
type Cell struct {
	Rune rune
	Dim  bool
}

// maxCells is the largest screen that is looked at.
const maxCells = 1 << 18

// NewScreen returns an empty screen, or nil for a size that is too large.
func NewScreen(cols, rows int) *Screen {
	if cols < 1 || rows < 1 || cols*rows > maxCells {
		return nil
	}
	return &Screen{Cols: cols, Rows: rows, Cursor: true, cells: make([]Cell, cols*rows), end: rows - 1}
}

// Row returns the cells of a line.
func (s *Screen) Row(y int) []Cell { return s.cells[y*s.Cols : (y+1)*s.Cols] }

// Text returns what a line says, without the space at its end.
func (s *Screen) Text(y int) string {
	var out strings.Builder
	row := s.Row(y)
	for x, c := range row {
		switch {
		case c.Rune != 0:
			out.WriteRune(c.Rune)
		case x == 0 || !wide(row[x-1].Rune):
			out.WriteByte(' ')
		}
	}
	return strings.TrimRight(out.String(), " \u00a0")
}

// Resize changes the size. A program draws everything again after that.
func (s *Screen) Resize(cols, rows int) bool {
	next := NewScreen(cols, rows)
	if next == nil {
		return false
	}
	for y := range min(rows, s.Rows) {
		copy(next.Row(y), s.Row(y))
	}
	s.cells, s.other = next.cells, nil
	s.Cols, s.Rows, s.top, s.end = cols, rows, 0, rows-1
	s.X, s.Y, s.wrap = min(s.X, cols-1), min(s.Y, rows-1), false
	return true
}

// Write draws output.
func (s *Screen) Write(p []byte) {
	for i := 0; i < len(p); {
		b := p[i]
		if s.p.st == ground {
			if b >= 0x20 && b < 0x7f && s.partialN == 0 {
				s.put(rune(b))
				i++
				continue
			}
			if b >= 0x80 || s.partialN > 0 {
				i += s.character(p[i:])
				continue
			}
		}
		s.step(b)
		i++
	}
}

// character takes a character of several bytes, or a part of one. It returns
// how many bytes were used.
func (s *Screen) character(p []byte) int {
	n := copy(s.partial[s.partialN:], p)
	have := s.partial[:s.partialN+n]
	if !utf8.FullRune(have) && len(have) < utf8.UTFMax {
		s.partialN = len(have)
		return n
	}
	r, size := utf8.DecodeRune(have)
	used := size - s.partialN
	s.partialN = 0
	if used <= 0 {
		return 0 // what began it was no character, and is dropped
	}
	s.put(r)
	return used
}

func (s *Screen) step(b byte) {
	was := s.p.st
	if was == ground {
		switch b {
		case '\r':
			s.X, s.wrap = 0, false
		case '\n', '\v', '\f':
			s.down()
		case '\b':
			s.X, s.wrap = max(0, s.X-1), false
		case '\t':
			s.X, s.wrap = min(s.Cols-1, s.X/8*8+8), false
		}
	}
	if was == csi && b >= 0x40 && b <= 0x7e {
		s.dispatch(b)
	}
	if was == escape || was == stringEsc {
		switch b {
		case '7':
			s.saveX, s.saveY = s.X, s.Y
		case '8':
			s.to(s.saveX, s.saveY)
		case 'D':
			s.down()
		case 'E':
			s.X = 0
			s.down()
		case 'M':
			s.up()
		case 'c':
			*s = *NewScreen(s.Cols, s.Rows)
			return
		}
	}
	s.p.step(b)
}

func (s *Screen) to(x, y int) {
	s.X, s.Y, s.wrap = min(max(x, 0), s.Cols-1), min(max(y, 0), s.Rows-1), false
}

func (s *Screen) down() {
	s.wrap = false
	if s.Y == s.end {
		s.scroll(s.top, 1)
	} else if s.Y < s.Rows-1 {
		s.Y++
	}
}

func (s *Screen) up() {
	s.wrap = false
	if s.Y == s.top {
		s.scroll(s.top, -1)
	} else if s.Y > 0 {
		s.Y--
	}
}

// scroll moves the lines from one to the end of the region up by n, or down.
func (s *Screen) scroll(from, n int) {
	area := s.cells[from*s.Cols : (s.end+1)*s.Cols]
	by := min(max(n, -n)*s.Cols, len(area))
	if n > 0 {
		copy(area, area[by:])
		clear(area[len(area)-by:])
	} else if n < 0 {
		copy(area[by:], area)
		clear(area[:by])
	}
}

func (s *Screen) put(r rune) {
	size := Width(r)
	if size == 0 {
		s.join(r)
		return
	}
	if s.wrap || s.X+size > s.Cols {
		s.X = 0
		s.down()
	}
	row := s.Row(s.Y)
	if row[s.X].Rune == 0 && s.X > 0 && wide(row[s.X-1].Rune) {
		row[s.X-1] = Cell{}
	}
	row[s.X] = Cell{r, s.dim}
	if size == 2 && s.X+1 < s.Cols {
		row[s.X+1] = Cell{}
	}
	s.lastRune = r
	if s.X+size >= s.Cols {
		s.X, s.wrap = s.Cols-1, true
	} else {
		s.X += size
	}
}

// join puts a part of a Korean syllable to the character before it.
func (s *Screen) join(r rune) {
	x := s.X
	if !s.wrap {
		x--
	}
	row := s.Row(s.Y)
	if x > 0 && row[x].Rune == 0 && wide(row[x-1].Rune) {
		x--
	}
	if x >= 0 {
		if whole, ok := Join(row[x].Rune, r); ok {
			row[x].Rune = whole
		}
	}
}

func (s *Screen) dispatch(final byte) {
	t := &s.p
	if t.interN > 0 {
		return
	}
	if t.prefix == '?' {
		if final == 'h' || final == 'l' {
			for _, mode := range t.params[:min(t.nparams, maxParams)] {
				s.mode(mode, final == 'h')
			}
		}
		return
	}
	if t.prefix != 0 {
		return
	}
	n := t.param(0, 1)
	row := s.Row(s.Y)
	rest := row[s.X:]
	switch final {
	case 'A':
		s.to(s.X, s.Y-n)
	case 'B', 'e':
		s.to(s.X, s.Y+n)
	case 'C', 'a':
		s.to(s.X+n, s.Y)
	case 'D':
		s.to(s.X-n, s.Y)
	case 'E':
		s.to(0, s.Y+n)
	case 'F':
		s.to(0, s.Y-n)
	case 'G', '`':
		s.to(n-1, s.Y)
	case 'd':
		s.to(s.X, n-1)
	case 'H', 'f':
		s.to(t.param(1, 1)-1, n-1)
	case 'J':
		here := s.Y*s.Cols + s.X
		switch t.param(0, 0) {
		case 0:
			clear(s.cells[here:])
		case 1:
			clear(s.cells[:here+1])
		case 2:
			clear(s.cells)
		}
	case 'K':
		switch t.param(0, 0) {
		case 0:
			clear(rest)
		case 1:
			clear(row[:s.X+1])
		case 2:
			clear(row)
		}
	case 'X':
		clear(rest[:min(n, len(rest))])
	case 'P':
		n = min(n, len(rest))
		copy(rest, rest[n:])
		clear(rest[len(rest)-n:])
	case '@':
		n = min(n, len(rest))
		copy(rest[n:], rest)
		clear(rest[:n])
	case 'L', 'M':
		if s.Y >= s.top && s.Y <= s.end {
			if final == 'L' {
				n = -n
			}
			s.scroll(s.Y, n)
			s.X = 0
		}
	case 'S':
		s.scroll(s.top, n)
	case 'T':
		s.scroll(s.top, -n)
	case 'b':
		for range min(n, s.Cols) {
			s.put(s.lastRune)
		}
	case 'r':
		top, end := n-1, t.param(1, s.Rows)-1
		if top < end && end < s.Rows {
			s.top, s.end = top, end
			s.to(0, 0)
		}
	case 's':
		s.saveX, s.saveY = s.X, s.Y
	case 'u':
		s.to(s.saveX, s.saveY)
	case 'm':
		s.color()
	}
}

func (s *Screen) color() {
	t := &s.p
	if t.nparams == 0 {
		s.dim = false
	}
	for i := 0; i < min(t.nparams, maxParams); i++ {
		switch t.params[i] {
		case 0, 22:
			s.dim = false
		case 2:
			s.dim = true
		case 38, 48, 58:
			// A color of its own follows, whose numbers mean nothing here.
			if i+1 < maxParams && t.params[i+1] == 2 {
				i += 4
			} else {
				i += 2
			}
		}
	}
}

func (s *Screen) mode(mode int, on bool) {
	switch mode {
	case 25:
		s.Cursor = on
	case 47, 1047, 1049:
		if s.alt == on {
			return
		}
		if s.other == nil {
			s.other = make([]Cell, len(s.cells))
		}
		s.alt = on
		s.cells, s.other = s.other, s.cells
		if on {
			clear(s.cells)
			s.saveX, s.saveY = s.X, s.Y
		} else {
			s.to(s.saveX, s.saveY)
		}
	}
}

// Join returns the Korean syllable that a character is with the vowel or the end
// that comes after it. There are two ways to write one, which look the same.
func Join(before, r rune) (whole rune, ok bool) {
	const first, vowel, end, syllable = 0x1100, 0x1161, 0x11a7, 0xac00
	switch {
	case before >= first && before < first+19 && r >= vowel && r < vowel+21:
		return syllable + ((before-first)*21+r-vowel)*28, true
	case before >= syllable && before <= 0xd7a3 && (before-syllable)%28 == 0 && r > end && r < end+28:
		return before + r - end, true
	}
	return 0, false
}

// Width returns how many places a character takes, about as a terminal has it.
// One that takes none belongs to the one before it, and is not on a Screen.
func Width(r rune) int {
	switch {
	case r < 0x300:
		return 1
	case r >= 0x1160 && r <= 0x11ff, r >= 0x200b && r <= 0x200f, r >= 0x2060 && r <= 0x2064, r == 0xfeff, r >= 0xe0000 && r <= 0xe0fff:
		// The first are the vowels and ends of Korean syllables that are written
		// in parts, as a Mac does in the names of files.
		return 0
	case unicode.In(r, unicode.Mn, unicode.Me):
		return 0 // accents, and the vowels of some scripts
	case wide(r):
		return 2
	}
	return 1
}

func wide(r rune) bool {
	switch {
	case r < 0x1100:
		return false
	case r <= 0x115f, r >= 0x2e80 && r <= 0x303e, r >= 0x3041 && r <= 0xa4cf, r >= 0xa960 && r <= 0xa97f,
		r >= 0xac00 && r <= 0xd7a3, r >= 0xf900 && r <= 0xfaff, r >= 0xfe30 && r <= 0xfe6f, r >= 0xff00 && r <= 0xff60,
		r >= 0xffe0 && r <= 0xffe6, r >= 0x1f300 && r <= 0x1f64f, r >= 0x1f680 && r <= 0x1f6ff, r >= 0x1f900 && r <= 0x1faff,
		r >= 0x20000 && r <= 0x3fffd:
		return true
	}
	return false
}
