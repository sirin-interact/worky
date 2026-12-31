package claude

import (
	"strings"
	"testing"

	"github.com/sirin-interact/worky/daemon/internal/vt"
)

// The question as 2.1.354 draws it, and what only looks like it.
func TestFindTrust(t *testing.T) {
	rule := strings.Repeat("─", 46)
	wide := []string{"", rule, " Trust this folder?", "", ` C:\work\my shop`, "", " Files here can run code without asking. Learn", "", " ❯ No, exit", "   Yes, I trust this folder", "", " enter to confirm · esc to cancel"}
	narrow := []string{"", rule, " Trust this folder?", "", ` │ C:\work\a-long-`, " │ name", "", " Files here can run code without asking.", " Learn more", "", "   No, exit", " ❯ Yes, I trust this folder", "", " enter to confirm · esc to cancel"}
	find := func(lines []string) (trusting, bool) {
		s := vt.NewScreen(46, 20)
		s.Write([]byte(strings.Join(lines, "\r\n")))
		return findTrust(s)
	}
	if q, ok := find(wide); !ok || q.yes || q.folder != `C:\work\my shop` {
		t.Errorf("wide: %+v, %v", q, ok)
	}
	if q, ok := find(narrow); !ok || !q.yes || q.folder != `C:\work\a-long-name` {
		t.Errorf("narrow: %+v, %v", q, ok)
	}
	for what, change := range map[string][2]string{
		"another title": {" Trust this folder?", " Trust this server?"}, "no rule": {rule, ""}, "another no": {"No, exit", "No, go on"},
		"another yes": {"Yes, I trust this folder", "Yes, and all others"}, "no mark": {"❯", " "}, "no reason": {"Files here", "Files there"},
	} {
		lines := strings.Split(strings.ReplaceAll(strings.Join(wide, "\n"), change[0], change[1]), "\n")
		if q, ok := find(lines); ok {
			t.Errorf("%s: %+v", what, q)
		}
	}
	if _, ok := findTrust(nil); ok {
		t.Error("it is found on no screen")
	}
}
