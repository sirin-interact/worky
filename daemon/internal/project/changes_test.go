package project

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

func diff(t *testing.T, p protocol.GitDiffParams) (string, protocol.GitDiffResult) {
	t.Helper()
	res, perr := Diff(p)
	if perr != nil {
		t.Fatalf("diff %s: %v", p.File, perr)
	}
	return string(res.Patch), res
}

func wantLines(t *testing.T, what, patch string, lines ...string) {
	t.Helper()
	got := strings.Split(strings.ReplaceAll(patch, "\r\n", "\n"), "\n")
	for _, line := range lines {
		if !slices.Contains(got, line) {
			t.Errorf("%s: no line %q in\n%s", what, line, patch)
		}
	}
}

func TestDiff(t *testing.T) {
	repo := newRepo(t, "app")
	put(t, repo, "a.txt", "one\ntwo\n")
	put(t, repo, "from.txt", strings.Repeat("the same line\n", 20))
	put(t, repo, "logo.png", "\x89PNG\x00\x01")
	run(t, repo, "add", ".")
	run(t, repo, "commit", "-m", "second")
	// A patch is the same whatever the user likes to look at.
	run(t, repo, "config", "diff.noprefix", "true")
	run(t, repo, "config", "color.ui", "always")
	run(t, repo, "config", "diff.suppressBlankEmpty", "true")

	put(t, repo, "a.txt", "one\nstaged\n")
	run(t, repo, "add", "a.txt")
	put(t, repo, "a.txt", "one\nstaged\nnot staged\n")
	put(t, repo, "README.md", "# app\n\nend\n")
	run(t, repo, "add", "README.md")
	put(t, repo, "README.md", "# app\n\nthe end\n")
	blank, _ := diff(t, protocol.GitDiffParams{Path: repo, File: "README.md"})
	wantLines(t, "a blank line", blank, " ", "+the end")
	run(t, repo, "checkout", "HEAD", "README.md")
	patch, _ := diff(t, protocol.GitDiffParams{Path: repo, File: "a.txt", Staged: true})
	wantLines(t, "the staged side", patch, "--- a/a.txt", "+++ b/a.txt", "-two", "+staged")
	if strings.Contains(patch, "not staged") {
		t.Errorf("the staged side shows the other one:\n%s", patch)
	}
	// The names are relative to the root, wherever the client asks from.
	put(t, repo, "docs/새 문서.md", "# 계획\n끝")
	patch, _ = diff(t, protocol.GitDiffParams{Path: filepath.Join(repo, "docs"), File: "a.txt"})
	wantLines(t, "the side not staged", patch, " staged", "+not staged")

	patch, res := diff(t, protocol.GitDiffParams{Path: repo, File: "docs/새 문서.md"})
	wantLines(t, "a new file", patch, "--- /dev/null", "+# 계획", "+끝")
	if !strings.Contains(patch, "b/docs/새 문서.md") || res.Binary || res.Truncated {
		t.Errorf("a new file: %+v\n%s", res, patch)
	}

	run(t, repo, "mv", "from.txt", "to.txt")
	patch, _ = diff(t, protocol.GitDiffParams{Path: repo, File: "to.txt", OrigPath: "from.txt", Staged: true})
	wantLines(t, "a rename", patch, "rename from from.txt", "rename to to.txt")

	put(t, repo, "logo.png", "\x89PNG\x00\x02")
	if _, res := diff(t, protocol.GitDiffParams{Path: repo, File: "logo.png"}); !res.Binary {
		t.Errorf("a binary file: %+v", res)
	}
	if patch, _ := diff(t, protocol.GitDiffParams{Path: repo, File: "README.md"}); patch != "" {
		t.Errorf("a file without changes:\n%s", patch)
	}

	put(t, repo, "big.txt", strings.Repeat("a line of a large file\n", 40000))
	patch, res = diff(t, protocol.GitDiffParams{Path: repo, File: "big.txt"})
	if !res.Truncated || len(patch) > maxPatch || len(patch) < maxPatch/2 || !strings.HasSuffix(patch, "\n") {
		t.Errorf("a large patch: truncated %v, %d bytes", res.Truncated, len(patch))
	}

	for _, file := range []string{"", "../a.txt", filepath.Join(repo, "a.txt")} {
		if _, perr := Diff(protocol.GitDiffParams{Path: repo, File: file}); perr == nil || perr.Code != protocol.ErrInvalidRequest {
			t.Errorf("diff of %q: %v", file, perr)
		}
	}
}

func TestDiscard(t *testing.T) {
	repo := newRepo(t, "app")
	for _, name := range []string{"changed.txt", "deleted.txt", "kept.txt", "[a].txt", "a.txt"} {
		put(t, repo, name, "committed\n")
	}
	put(t, repo, ".gitignore", "secret.txt\n")
	run(t, repo, "add", ".")
	run(t, repo, "commit", "-m", "second")

	put(t, repo, "changed.txt", "staged\n")
	run(t, repo, "add", "changed.txt")
	for _, name := range []string{"changed.txt", "kept.txt", "[a].txt", "a.txt", "new.txt", "other.txt", "dir/x.txt", "secret.txt"} {
		put(t, repo, name, "not staged\n")
	}
	if err := os.Remove(filepath.Join(repo, "deleted.txt")); err != nil {
		t.Fatal(err)
	}
	holds := func(want map[string]string) {
		t.Helper()
		for name, text := range want {
			data, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(name)))
			if got := strings.ReplaceAll(string(data), "\r\n", "\n"); got != text || (err == nil) != (text != "") {
				t.Errorf("%s holds %q (%v), want %q", name, got, err, text)
			}
		}
	}

	// A list with a mistake in it deletes nothing.
	for name, code := range map[string]protocol.ErrorCode{
		"missing.txt":  protocol.ErrGitFailed,
		"secret.txt":   protocol.ErrGitFailed,
		"dir":          protocol.ErrInvalidRequest,
		"../other.txt": protocol.ErrInvalidRequest,
	} {
		if perr := Discard(repo, []string{"new.txt", name}); perr == nil || perr.Code != code {
			t.Errorf("discarding %s: %v, want %s", name, perr, code)
		}
	}
	holds(map[string]string{"new.txt": "not staged\n", "secret.txt": "not staged\n", "dir/x.txt": "not staged\n"})

	if perr := Discard(repo, []string{"changed.txt", "deleted.txt", "[a].txt", "new.txt"}); perr != nil {
		t.Fatal(perr)
	}
	holds(map[string]string{
		"changed.txt": "staged\n", "deleted.txt": "committed\n", "[a].txt": "committed\n", "new.txt": "",
		// The brackets are part of a name, not a pattern that a.txt fits.
		"a.txt": "not staged\n", "kept.txt": "not staged\n", "other.txt": "not staged\n",
	})
	if perr := Discard(repo, nil); perr != nil {
		t.Errorf("discarding nothing: %v", perr)
	}
	holds(map[string]string{"kept.txt": "not staged\n"})
}

func TestBatches(t *testing.T) {
	var files []string
	for range 1000 {
		files = append(files, strings.Repeat("x", 100))
	}
	files = append(files, strings.Repeat("y", 40000), "last")
	var got []string
	n := 0
	for batch := range batches(files) {
		size := 0
		for _, name := range batch {
			size += len(name) + 3
		}
		if len(batch) == 0 || (size > 24<<10 && len(batch) > 1) {
			t.Errorf("a batch of %d names takes %d", len(batch), size)
		}
		got = append(got, batch...)
		n++
	}
	if !slices.Equal(got, files) || n < 5 {
		t.Errorf("%d names came out in %d batches, want %d names", len(got), n, len(files))
	}
	for batch := range batches(nil) {
		t.Errorf("no files gave the batch %v", batch)
	}
}

func TestBranches(t *testing.T) {
	origin := newRepo(t, "origin")
	run(t, origin, "branch", "topic")
	repo := filepath.Join(tempDir(t), "app")
	run(t, origin, "clone", origin, repo)
	run(t, repo, "branch", "old")
	run(t, repo, "checkout", "-b", "한글/작업")
	t.Setenv("GIT_COMMITTER_DATE", "2030-01-02T03:04:05Z")
	commit(t, repo, "b.txt", "newer")

	res, perr := Branches(repo)
	if perr != nil {
		t.Fatal(perr)
	}
	var names []string
	for _, b := range res.Branches {
		name := b.Name
		if b.Remote {
			name += " (remote)"
		}
		if b.Worktree != nil {
			name += " in " + filepath.Base(*b.Worktree)
			if *b.Worktree != repo {
				t.Errorf("%s is checked out at %q, want %q", b.Name, *b.Worktree, repo)
			}
		}
		names = append(names, name)
	}
	if len(names) == 0 || names[0] != "한글/작업 in app" || !strings.HasPrefix(res.Branches[0].CommittedAt, "2030-01-02T") {
		t.Errorf("the newest branch is not the first: %+v", res.Branches)
	}
	slices.Sort(names)
	want := []string{"main", "old", "origin/main (remote)", "origin/topic (remote)", "한글/작업 in app"}
	if !slices.Equal(names, want) || res.Truncated {
		t.Errorf("got %q\nwant %q", names, want)
	}

	if _, perr := Branches(tempDir(t)); perr == nil || perr.Code != protocol.ErrNotARepository {
		t.Errorf("outside a repository: %v", perr)
	}
}

func TestFetchPullPush(t *testing.T) {
	origin := newRepo(t, "origin")
	run(t, origin, "checkout", "-b", "elsewhere")
	repo := filepath.Join(tempDir(t), "app")
	run(t, origin, "clone", "-b", "main", origin, repo)
	commitOnMain := func(file string) {
		run(t, origin, "checkout", "main")
		commit(t, origin, file, file)
		run(t, origin, "checkout", "elsewhere")
	}
	state := func() protocol.GitStatusResult {
		t.Helper()
		st, perr := Status(repo)
		if perr != nil {
			t.Fatal(perr)
		}
		return st
	}

	commitOnMain("theirs.txt")
	if perr := Fetch(repo); perr != nil {
		t.Fatal(perr)
	}
	if st := state(); st.Behind != 1 {
		t.Errorf("after fetching, behind by %d, want 1", st.Behind)
	}
	if perr := Pull(repo); perr != nil {
		t.Fatal(perr)
	}
	if st := state(); st.Behind != 0 || st.Ahead != 0 {
		t.Errorf("after pulling: %+v", st)
	}

	commit(t, repo, "ours.txt", "ours")
	if perr := Push(repo); perr != nil {
		t.Fatal(perr)
	}
	if st := state(); st.Ahead != 0 || run(t, origin, "rev-parse", "main") != st.Head {
		t.Errorf("after pushing: %+v", st)
	}

	// A branch that follows none gets one of its own name.
	run(t, repo, "checkout", "--no-track", "-b", "fix")
	commit(t, repo, "fix.txt", "fix")
	if perr := Push(repo); perr != nil {
		t.Fatal(perr)
	}
	if st := state(); st.Upstream == nil || *st.Upstream != "origin/fix" || st.Ahead != 0 {
		t.Errorf("after pushing a new branch: %+v", st)
	}

	// Two lines of work are the user's to bring together.
	run(t, repo, "checkout", "main")
	commit(t, repo, "mine.txt", "mine")
	commitOnMain("yours.txt")
	head := state().Head
	if perr := Pull(repo); perr == nil || perr.Code != protocol.ErrGitFailed {
		t.Errorf("a pull that takes a merge: %v", perr)
	}
	if perr := Push(repo); perr == nil || perr.Code != protocol.ErrGitFailed {
		t.Errorf("a push that would lose commits: %v", perr)
	}
	if state().Head != head {
		t.Error("the failed pull moved the branch")
	}

	// A branch made from another one's upstream is not sent there.
	run(t, repo, "checkout", "-b", "work", "origin/main")
	commit(t, repo, "work.txt", "work")
	theirs := run(t, origin, "rev-parse", "main")
	if perr := Push(repo); perr == nil || perr.Code != protocol.ErrGitFailed || !strings.Contains(perr.Message, "another name") {
		t.Errorf("a push to a branch of another name: %v", perr)
	}
	// Only the branch that is checked out goes, whatever the user has set.
	run(t, repo, "config", "push.default", "matching")
	run(t, repo, "checkout", "fix")
	commit(t, repo, "fix2.txt", "fix2")
	run(t, repo, "branch", "-f", "main", "origin/main")
	run(t, repo, "checkout", "main")
	commit(t, repo, "local.txt", "not to be sent")
	run(t, repo, "checkout", "fix")
	if perr := Push(repo); perr != nil {
		t.Fatal(perr)
	}
	if run(t, origin, "rev-parse", "fix") != run(t, repo, "rev-parse", "fix") || run(t, origin, "rev-parse", "main") != theirs {
		t.Error("the push sent something else than the branch that is checked out")
	}
	run(t, repo, "checkout", "--detach")
	if perr := Push(repo); perr == nil || !strings.Contains(perr.Message, "no branch") {
		t.Errorf("a push without a branch: %v", perr)
	}

	alone := newRepo(t, "alone")
	if perr := Push(alone); perr == nil || perr.Code != protocol.ErrGitFailed || !strings.Contains(perr.Message, "no remote") {
		t.Errorf("a push without a remote: %v", perr)
	}
}

func TestFingerprint(t *testing.T) {
	repo := newRepo(t, "app")
	last := uint64(0)
	look := func(what string, changed bool) {
		t.Helper()
		got, perr := Fingerprint(repo)
		if perr != nil {
			t.Fatal(perr)
		}
		if (got != last) != changed {
			t.Errorf("%s: changed is %v, want %v", what, got != last, changed)
		}
		last = got
	}
	look("the first look", true)
	look("nothing happened", false)
	put(t, repo, "new.txt", "1")
	look("a new file", true)
	put(t, repo, "new.txt", "12")
	look("more in a file that had changed", true)
	run(t, repo, "add", "new.txt")
	look("staged", true)
	run(t, repo, "commit", "-m", "new")
	look("committed", true)
	look("nothing happened since", false)
}

func TestBranchesOfABareRepository(t *testing.T) {
	origin := newRepo(t, "origin")
	run(t, origin, "branch", "topic")
	bare := filepath.Join(tempDir(t), "app.git")
	run(t, origin, "clone", "--bare", origin, bare)
	wt := filepath.Join(tempDir(t), "topic")
	run(t, bare, "worktree", "add", wt, "topic")

	res, perr := Branches(bare)
	if perr != nil {
		t.Fatal(perr)
	}
	at := map[string]string{}
	for _, b := range res.Branches {
		at[b.Name] = "<none>"
		if b.Worktree != nil {
			at[b.Name] = *b.Worktree
		}
	}
	// Its HEAD names main, which is checked out nowhere.
	if len(at) != 2 || at["main"] != "<none>" || at["topic"] != wt {
		t.Errorf("branches are checked out at %v", at)
	}
}

// A hook can leave something running that holds on to git's output.
func TestSuccessDespiteWhatGitLeavesRunning(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("what the hook leaves running would keep the directory in use")
	}
	old := waitDelay
	waitDelay = 100 * time.Millisecond
	t.Cleanup(func() { waitDelay = old })

	origin := filepath.Join(tempDir(t), "origin.git")
	repo := newRepo(t, "app")
	run(t, repo, "clone", "--bare", repo, origin)
	run(t, repo, "remote", "add", "origin", origin)
	hook := filepath.Join(repo, ".git", "hooks", "pre-push")
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nsleep 2 &\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	commit(t, repo, "a.txt", "a")
	if perr := Push(repo); perr != nil {
		t.Errorf("the push went through and is reported as failed: %v", perr)
	}
	if run(t, origin, "rev-parse", "main") != run(t, repo, "rev-parse", "main") {
		t.Error("the push did not go through")
	}
}

func TestRemoteEnv(t *testing.T) {
	repo := newRepo(t, "app")
	command := func() string {
		for _, entry := range remoteEnv(repo) {
			if value, ok := strings.CutPrefix(entry, "GIT_SSH_COMMAND="); ok {
				return value
			}
		}
		return ""
	}
	expect := func(what, want string) {
		t.Helper()
		if got := command(); got != want {
			t.Errorf("%s: ssh is run as %q, want %q", what, got, want)
		}
	}
	t.Setenv("GIT_SSH", "")
	t.Setenv("GIT_SSH_COMMAND", "")
	expect("nothing set", "ssh -o BatchMode=yes")
	run(t, repo, "config", "core.sshCommand", "ssh -i ~/.ssh/work")
	expect("a command of the repository's", "ssh -i ~/.ssh/work -o BatchMode=yes")
	t.Setenv("GIT_SSH_COMMAND", "ssh -v")
	expect("one from the environment", "ssh -v -o BatchMode=yes")
	t.Setenv("GIT_SSH_COMMAND", `"C:/Program Files/PuTTY/plink.exe"`)
	expect("plink", "")
	t.Setenv("GIT_SSH_COMMAND", "")
	run(t, repo, "config", "--unset", "core.sshCommand")
	t.Setenv("GIT_SSH", "/opt/my-ssh")
	expect("a program of the user's", "")
}
