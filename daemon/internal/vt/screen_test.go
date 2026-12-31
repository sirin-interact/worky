package vt

import (
	"strings"
	"testing"
)

func TestScreen(t *testing.T) {
	for _, tt := range []struct {
		name, out string
		want      string // the lines, joined by |
		x, y      int
	}{
		{"text", "ab\r\ncd", "ab|cd", 2, 1},
		{"wrapped", "abcdefghijkl", "abcdefghij|kl", 2, 1},
		{"at the edge", "abcdefghij\rX", "Xbcdefghij", 1, 0},
		{"wide", "가나x\x1b[1;3Hy", "가y x", 3, 0},
		{"wide at the edge", "abcdefghi가", "abcdefghi|가", 2, 1},
		{"moves", "\x1b[3;4Ha\x1b[Ab\x1b[2Dc\x1b[1Gd\x1b[4de", "|d  cb|   a| e", 2, 3},
		{"erases", "abcdef\x1b[3G\x1b[K\r\nxyz\x1b[1K\r\nuvw\x1b[2G\x1b[X", "ab||u w", 1, 2},
		{"clears", "abc\r\ndef\x1b[1;2H\x1b[J", "a", 1, 0},
		{"inserts and deletes", "abcdef\x1b[2G\x1b[2@\x1b[6G\x1b[P", "a  bcef", 5, 0},
		{"scrolls", "1\n\r2\n\r3\n\r4\n\r5", "2|3|4|5", 1, 3},
		{"scrolls a part", "1\r\n2\r\n3\r\n4\x1b[2;3r\x1b[3;1H\n\x1b[r", "1|3||4", 0, 0},
		{"inserts lines", "1\r\n2\r\n3\x1b[2;1H\x1b[Lx", "1|x|2|3", 1, 1},
		{"repeats", "-\x1b[4b", "-----", 5, 0},
		{"another screen", "abc\x1b[?1049hxyz\x1b[?1049l", "abc", 3, 0},
		{"strings", "\x1b]0;title\x07a\x1bP1$r\x1b\\b\x1b[>1u\x1b[?25hc", "abc", 3, 0},
		{"split", "a\xea\xb0", "a", 1, 0},
		{"syllables in parts", "a\u1112\u1161\u11ab\u1100\u1173\u11afb", "a한글b", 6, 0},
		{"in parts at the edge", "abcdefgh\u1112\u1161\u11ab\u1100\u1173", "abcdefgh한|그", 2, 1},
		{"accents", "e\u0301x\u0e01\u0e31y", "ex\u0e01y", 4, 0},
	} {
		s := NewScreen(10, 4)
		for i := range len(tt.out) {
			s.Write([]byte(tt.out[i : i+1]))
		}
		var rows []string
		for y := range s.Rows {
			rows = append(rows, s.Text(y))
		}
		if got := strings.TrimRight(strings.Join(rows, "|"), "|"); got != tt.want || s.X != tt.x || s.Y != tt.y {
			t.Errorf("%s: %q at %d,%d, want %q at %d,%d", tt.name, got, s.X, s.Y, tt.want, tt.x, tt.y)
		}
	}
	s := NewScreen(20, 2)
	s.Write([]byte("a\x1b[2mb\x1b[38;2;2;2;2mc\x1b[22md\x1b[38;5;2me\x1b[0;2mf\x1b[mg\x1b[?25l"))
	var dim string
	for _, c := range s.Row(0) {
		if c.Dim {
			dim += string(c.Rune)
		}
	}
	if dim != "bcf" || s.Cursor {
		t.Errorf("dim are %q, and the cursor is shown: %v", dim, s.Cursor)
	}
	if !s.Resize(3, 5) || s.Text(0) != "abc" || s.Resize(1<<12, 1<<12) || NewScreen(0, 1) != nil {
		t.Errorf("after another size it is %q", s.Text(0))
	}
}

func FuzzScreen(f *testing.F) {
	f.Add([]byte("a\x1b[2;3Hb\x1b[3L\x1b[?1049h가\x1b[5;1r\x1b[9999b\x1bM"), 5, 3)
	f.Fuzz(func(t *testing.T, p []byte, cols, rows int) {
		cols, rows = 1+(cols&63), 1+(rows&63)
		s := NewScreen(cols, rows)
		s.Write(p)
		if s.X < 0 || s.X >= cols || s.Y < 0 || s.Y >= rows {
			t.Fatalf("the cursor is at %d,%d of %dx%d", s.X, s.Y, cols, rows)
		}
		s.Resize(rows, cols)
		s.Write(p)
		for y := range s.Rows {
			_ = s.Text(y)
		}
	})
}
