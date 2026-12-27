package project

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// File names, branches and other people's repositories end up in what git
// prints.
func FuzzGitOutput(f *testing.F) {
	f.Add("# branch.oid abc\x00# branch.ab +2 -1\x001 .M N... 1 2 3 a b src/a file.ts\x002 R. N... 1 2 3 a b R100 to\x00from\x00? new\x00")
	f.Add("18\t4\tsrc/a.ts\x00-\t-\timg.png\x003\t1\t\x00from\x00to\x00")
	f.Add("worktree /src/app\nHEAD 1\nbranch refs/heads/main\n\nworktree /b\nbare\n")
	f.Fuzz(func(t *testing.T, out string) {
		var res protocol.GitStatusResult
		parseStatus(out, &res)
		for _, file := range res.Files {
			if len(file.Index) != 1 || len(file.Worktree) != 1 {
				t.Errorf("the letters of %+v", file)
			}
		}
		parseNumstat(out)
		l := parseWorktrees(out, func(string) bool { return true })
		for _, wt := range l.worktrees {
			if wt.Path != filepath.Clean(wt.Path) {
				t.Errorf("a worktree at %q", wt.Path)
			}
		}
		if name := dirName(out); name == "" || strings.ContainsAny(name, `/\:*?"<>|`) {
			t.Errorf("a directory called %q", name)
		}
	})
}
