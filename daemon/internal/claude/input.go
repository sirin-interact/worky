package claude

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/vt"
)

// Before any key goes to Claude, and again before the one that sends a
// message, the screen has to show that Claude's input has the focus. A dialog,
// a menu or a question to trust a directory has it otherwise, and a key could
// choose something there.

// input is Claude's input as the screen shows it.
type input struct {
	text string // without what is only proposed
	// first is what stands in front of it: ❯, or ! for a shell command.
	first rune
	start bool // the cursor is at its start
	// tall is for one with more lines than the terminal has. Its start is not
	// to be seen, and first not known.
	tall bool
}

// findInput finds the input on a screen, if it has the focus: lines between two
// rules, with ❯ in front of the first and the cursor among them. Claude puts
// the cursor there for input methods, and only there. Of one that is tall the
// lines are all there is above the second rule.
func findInput(s *vt.Screen) (in input, ok bool) {
	if s == nil || !s.Cursor {
		return in, false
	}
	top := s.Y
	for top >= 0 && !isRule(s, top) {
		top--
	}
	end := s.Y
	for end < s.Rows && !isRule(s, end) {
		end++
	}
	if end >= s.Rows || top >= s.Y || end <= s.Y || s.X < 2 || s.Cols < 4 {
		return in, false
	}
	first := s.Row(top + 1)
	marked := (first[0].Rune == '❯' || first[0].Rune == '>' || first[0].Rune == '!') && blank(first[1])
	if in.tall = top < 0; !in.tall {
		if !marked {
			return in, false
		}
		in.first, in.start = first[0].Rune, s.Y == top+1 && s.X == 2
	}
	var out strings.Builder
	for y := top + 1; y < end; y++ {
		row := s.Row(y)
		if !(y == top+1 && marked) && !(blank(row[0]) && blank(row[1])) {
			return in, false // the lines of a text are set in
		}
		for _, c := range row[2:] {
			if c.Rune != 0 && !c.Dim {
				out.WriteRune(c.Rune)
			}
		}
		out.WriteByte('\n')
	}
	in.text = strings.TrimSpace(strings.ReplaceAll(out.String(), "\u00a0", " "))
	return in, !in.tall || in.text != ""
}

func blank(c vt.Cell) bool { return c.Rune == 0 || c.Rune == ' ' || c.Rune == '\u00a0' }

// isRule tells the lines that Claude draws from one side to the other. A name
// can be in them.
func isRule(s *vt.Screen, y int) bool {
	n := 0
	row := s.Row(y)
	for _, c := range row {
		if c.Rune == '─' {
			n++
		}
	}
	return row[0].Rune == '─' && n >= len(row)/2
}

var placeholder = regexp.MustCompile(`\[(?:Image|Pasted text|Pasted|File)[^\]\n]*\]`)

// letters returns what of a text can be compared with a screen: no space,
// nothing whose width is a matter of taste, and nothing that has none.
func letters(text string) string {
	return strings.Map(func(r rune) rune {
		if vt.Width(r) > 0 && (r < 0x2000 && unicode.IsPrint(r) && r != ' ' || unicode.IsLetter(r)) {
			return r
		}
		return -1
	}, joined(text))
}

// joined returns a text with every Korean syllable as one character. A Mac has
// them in parts in the names of files, and Claude can show them whole.
func joined(text string) string {
	out := make([]rune, 0, len(text))
	for _, r := range text {
		if n := len(out); n > 0 {
			if whole, ok := vt.Join(out[n-1], r); ok {
				out[n-1] = whole
				continue
			}
		}
		out = append(out, r)
	}
	return string(out)
}

// holds reports whether the input has a message in it and nothing else. A long
// one is shown in part, and a pasted one by a mark in its place. Of a tall one
// all that is to be seen has to be the end of the message.
func (in input) holds(text string) bool {
	if in.text == "" {
		return false
	}
	want := letters(text)
	if in.tall {
		seen := letters(in.text)
		return seen != "" && strings.HasSuffix(want, seen)
	}
	if in.first == '!' {
		want = strings.TrimPrefix(want, "!")
	}
	for _, piece := range placeholder.Split(in.text, -1) {
		if !strings.Contains(want, letters(piece)) {
			return false
		}
	}
	return true
}

const (
	lookEvery = 15 * time.Millisecond
	// How long the input may take to have the focus. The screen is in the
	// middle of being drawn now and then, and the output of a new session is
	// held back for a second when no client has its terminal open.
	focusLimit = 1500 * time.Millisecond
	drawLimit  = 2 * time.Second
	echoLimit  = 300 * time.Millisecond
)

// errOther is for an input that has the focus and something else in it.
var errOther = errors.New("the input is not as expected")

// see waits until the input is as it should be. When none has the focus it
// returns ErrDialog.
func (c *Source) see(ctx context.Context, look screen, limit time.Duration, good func(input) bool) (in input, err error) {
	for end := time.Now().Add(limit); ; {
		var ok bool
		if in, ok = findInput(look.Screen()); !ok {
			err = agentview.ErrDialog
		} else if good(in) {
			return in, nil
		} else {
			err = errOther
		}
		if time.Now().After(end) {
			return in, err
		}
		select {
		case <-time.After(lookEvery):
		case <-ctx.Done():
			return in, ctx.Err()
		case <-c.ctx.Done():
			return in, agentview.ErrOver
		}
	}
}

// screen is a session.Look.
type screen interface{ Screen() *vt.Screen }
