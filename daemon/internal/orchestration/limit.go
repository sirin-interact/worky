package orchestration

import (
	"regexp"
	"slices"
	"strings"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/session"
)

var (
	// Titles, styles and cursor moves. Windows draws the screen by itself and
	// moves the cursor where a program printed a line break or spaces.
	control = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b\[[0-?]*[ -/]*[@-~]|\x1b[ -/]*[0-~]`)
	// Claude Code names the limit, as in "hit your 5-hour limit" or "hit your
	// monthly spend limit". Codex has a "usage limit" and a "spend cap".
	usageLimit = regexp.MustCompile(`(?i)\bhit your (?:[\w'’-]+ ){0,3}(?:limit|cap)\b`)
)

// lastWords returns the line that says why a worker gave up: the one about a
// usage limit when it is among the last few, and otherwise the very last.
func lastWords(out []byte) (line string, limited bool) {
	text := control.ReplaceAllStringFunc(strings.ToValidUTF8(string(out), "�"), func(s string) string {
		if strings.HasPrefix(s, "\x1b[") {
			switch s[len(s)-1] {
			case 'H', 'f', 'E':
				return "\n"
			case 'C':
				return " "
			}
		}
		return ""
	})
	seen := 0
	for _, l := range slices.Backward(strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' })) {
		l = strings.Join(strings.Fields(l), " ")
		if l == "" {
			continue
		}
		if usageLimit.MatchString(l) {
			return clip(l, 300), true
		}
		if line == "" {
			line = clip(l, 300)
		}
		if seen++; seen == 5 {
			break
		}
	}
	return line, false
}

func agentOf(t *protocol.RunTask) protocol.Agent {
	if len(t.Command) == 0 {
		return ""
	}
	return session.AgentOf(t.Command[0])
}

// held tells whether a task stays in the queue because its agent ran into a
// usage limit in this run. Another worker would only fail the same way. The
// user says when to go on, by a retry.
func held(r *protocol.Run, t *protocol.RunTask) bool {
	return t.Status == "ready" && len(r.Limited) > 0 && slices.Contains(r.Limited, agentOf(t))
}
