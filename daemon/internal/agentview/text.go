package agentview

import (
	"strings"
	"unicode/utf8"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// How much of a text goes along with a step, and how much one read gives.
const (
	MaxText  = 16 << 10
	MaxSaid  = 64 << 10 // of what an agent says, which is there to be read
	MaxInOut = 4 << 10
	MaxPatch = 32 << 10
	MaxRead  = 256 << 10
	maxLine  = 300
)

// Limit is how much of the text of a step of a kind goes along with it.
func Limit(kind protocol.AgentStepKind) int {
	if kind == protocol.StepText {
		return MaxSaid
	}
	return MaxText
}

// Cut returns the start of a text. ref is what reads all of it, or "" when
// nothing can.
func Cut(text string, limit int, ref string) *protocol.AgentText {
	text = strings.TrimRight(text, "\r\n")
	out := &protocol.AgentText{Lines: 1 + strings.Count(text, "\n")}
	if text == "" {
		out.Lines = 0
	}
	if len(text) > limit {
		// A copy, or the rest of it would stay in memory as well.
		text = strings.Clone(head(text, limit))
		out.More = ref
	}
	out.Text = Clean(text)
	return out
}

// Growing returns the start of a text that goes on. Its last line may not be
// over, and nothing is taken off its end, since more is put there.
func Growing(text string, limit int) *protocol.AgentText {
	text = Clean(text[:whole(text, limit)])
	return &protocol.AgentText{Text: text, Lines: 1 + strings.Count(text, "\n")}
}

// head returns at most limit bytes of a text, up to the end of a line if there
// is one in the last half.
func head(text string, limit int) string {
	text = text[:whole(text, limit)]
	if at := strings.LastIndexByte(text, '\n'); at > limit/2 {
		return text[:at]
	}
	return text
}

// whole returns the last place up to at that is between two characters.
func whole(text string, at int) int {
	if at >= len(text) {
		return len(text)
	}
	for at > 0 && !utf8.RuneStart(text[at]) {
		at--
	}
	return at
}

// Part returns the piece of a text that begins at a place in it, and the place
// of the next one, or -1 at the end.
func Part(text string, at int) (part string, next int) {
	if at < 0 || at > len(text) {
		return "", -1
	}
	at = whole(text, at)
	end := whole(text, at+MaxRead)
	if end >= len(text) {
		return Clean(text[at:]), -1
	}
	// Not within a sequence or a line, if that can be.
	if line := strings.LastIndexByte(text[at:end], '\n'); line > 0 {
		end = at + line + 1
	}
	return Clean(text[at:end]), end
}

// Tail returns the end of a text, from the start of a line if there is one in
// its first half. cut says that something is left out.
func Tail(text string, limit int) (tail string, cut bool) {
	if len(text) <= limit {
		return text, false
	}
	from := len(text) - limit
	for from < len(text) && !utf8.RuneStart(text[from]) {
		from++
	}
	text = text[from:]
	if at := strings.IndexByte(text, '\n'); at >= 0 && at < limit/2 {
		text = text[at+1:]
	}
	return text, true
}

// Line returns a text as one short line.
func Line(text string) string {
	text = strings.Join(strings.Fields(Plain(text)), " ")
	if len(text) > maxLine {
		text = text[:whole(text, maxLine)] + "…"
	}
	return text
}

// Clean takes out what only a terminal can make sense of. Colors stay. Of a
// line that was written over, as progress is, the last is left.
func Clean(text string) string { return clean(text, true) }

// Plain is Clean without the colors.
func Plain(text string) string { return clean(text, false) }

func clean(text string, colors bool) string {
	if utf8.ValidString(text) && strings.IndexFunc(text, control) < 0 {
		return text
	}
	text = strings.ToValidUTF8(text, "\uFFFD")
	out := make([]byte, 0, len(text))
	line := 0 // where the present line begins in out
	for i := 0; i < len(text); {
		c := text[i]
		switch {
		case c == '\x1b':
			n, color := sequence(text[i:])
			if color && colors {
				out = append(out, text[i:i+n]...)
			}
			i += n
			continue
		case c == '\n':
			out = append(out, c)
			line = len(out)
		case c == '\t':
			out = append(out, c)
		case c == '\r':
			if i+1 < len(text) && text[i+1] != '\n' && text[i+1] != '\r' {
				out = out[:line]
			}
		case c == '\b':
			_, n := utf8.DecodeLastRune(out[line:])
			out = out[:len(out)-n]
		case c < ' ' || c == '\x7f':
		default:
			r, n := utf8.DecodeRuneInString(text[i:])
			if r < 0x80 || r > 0x9f {
				out = append(out, text[i:i+n]...)
			}
			i += n
			continue
		}
		i++
	}
	return string(out)
}

func control(r rune) bool { return r < ' ' && r != '\n' && r != '\t' || r >= 0x7f && r <= 0x9f }

// sequence returns the length of the escape sequence a text begins with, and
// whether it sets colors.
func sequence(text string) (n int, color bool) {
	if len(text) < 2 {
		return len(text), false
	}
	switch text[1] {
	case '[':
		for i := 2; i < len(text); i++ {
			switch c := text[i]; {
			case c >= 0x40 && c <= 0x7e:
				return i + 1, c == 'm' && strings.Trim(text[2:i], "0123456789;:") == ""
			case c < 0x20 || c > 0x7e:
				return i, false
			}
		}
		return len(text), false
	case ']', 'P', '_', '^', 'X':
		for i := 2; i < len(text); i++ {
			if text[i] == '\a' {
				return i + 1, false
			}
			if text[i] == '\x1b' {
				if i+1 < len(text) && text[i+1] == '\\' {
					return i + 2, false
				}
				return i, false
			}
		}
		return len(text), false
	case '(', ')', '*', '+', '#', ' ', '%':
		return min(3, len(text)), false
	}
	_, size := utf8.DecodeRuneInString(text[1:])
	return 1 + size, false
}
