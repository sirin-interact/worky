package project

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func there(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// link makes a link to a directory, the way package managers and people do.
func link(t *testing.T, path, to string) {
	t.Helper()
	if runtime.GOOS != "windows" {
		if err := os.Symlink(to, path); err != nil {
			t.Fatal(err)
		}
		return
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", path, to).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v\n%s", err, out)
	}
}

// What a worktree links to is not a part of it.
func TestRemoveLeavesWhatIsLinked(t *testing.T) {
	m, _ := open(t, false)
	repo := newRepo(t, "app")
	write(t, filepath.Join(repo, ".gitignore"), "node_modules\n.claude\n")
	run(t, repo, "add", ".")
	run(t, repo, "commit", "-qm", "ignore")
	kept := filepath.Join(repo, "node_modules", "dep", "index.js")
	write(t, kept, "x")
	p, perr := m.Add(repo)
	if perr != nil {
		t.Fatal(perr)
	}
	for _, force := range []bool{false, true} {
		wt, perr := m.CreateWorktree(protocol.WorktreeCreateParams{ProjectID: p.ID, Branch: "task"})
		if perr != nil {
			t.Fatal(perr)
		}
		link(t, filepath.Join(wt.Path, "node_modules"), filepath.Join(repo, "node_modules"))
		if perr := m.RemoveWorktree(protocol.WorktreeRemoveParams{ProjectID: p.ID, Path: wt.Path, Force: force}); perr != nil {
			t.Fatal(perr)
		}
		if there(wt.Path) {
			t.Error("the worktree is still there")
		}
		if !there(kept) {
			t.Fatalf("with force %v it took the files of the main worktree with it", force)
		}
		if out := run(t, repo, "worktree", "list"); strings.Contains(out, "task") {
			t.Errorf("git still lists it:\n%s", out)
		}
	}
}

func TestRemoveLosesNoWork(t *testing.T) {
	m, _ := open(t, false)
	repo := newRepo(t, "app")
	write(t, filepath.Join(repo, ".gitignore"), ".claude\n")
	run(t, repo, "add", ".")
	run(t, repo, "commit", "-qm", "ignore")
	p, perr := m.Add(repo)
	if perr != nil {
		t.Fatal(perr)
	}
	remove := func(path string, force bool) *protocol.Error {
		return m.RemoveWorktree(protocol.WorktreeRemoveParams{ProjectID: p.ID, Path: path, Force: force})
	}
	create := func(branch, path string) protocol.Worktree {
		t.Helper()
		wt, perr := m.CreateWorktree(protocol.WorktreeCreateParams{ProjectID: p.ID, Branch: branch, Path: path})
		if perr != nil {
			t.Fatal(perr)
		}
		return wt
	}

	// Another worktree in a folder that git does not look at.
	outer := create("outer", "")
	inner := create("inner", filepath.Join(outer.Path, ".claude", "worktrees", "inner"))
	write(t, filepath.Join(inner.Path, "work.txt"), "not committed")
	for _, force := range []bool{false, true} {
		if perr := remove(outer.Path, force); perr == nil || perr.Code != protocol.ErrInUse {
			t.Errorf("removing a worktree around another one, force %v: %v", force, perr)
		}
	}
	if !there(filepath.Join(inner.Path, "work.txt")) {
		t.Fatal("the work in the inner one is gone")
	}
	if perr := remove(inner.Path, true); perr != nil {
		t.Fatal(perr)
	}
	if perr := remove(outer.Path, false); perr != nil {
		t.Fatal(perr)
	}

	// Commits that no branch has.
	loose := create("loose", "")
	run(t, loose.Path, "checkout", "-q", "--detach")
	commit(t, loose.Path, "new.txt", "new")
	m.refresh(must(m.find(p.ID)))
	if perr := remove(loose.Path, false); perr == nil || !strings.Contains(perr.Message, "on no branch") {
		t.Errorf("commits on no branch: %v", perr)
	}
	run(t, loose.Path, "branch", "found")
	if perr := remove(loose.Path, false); perr != nil {
		t.Errorf("once a branch has them: %v", perr)
	}

	// One that is locked stays, and one that somebody has begun to delete goes
	// only when that is wanted.
	locked := create("locked", "")
	run(t, repo, "worktree", "lock", locked.Path)
	if perr := remove(locked.Path, true); perr == nil || !there(locked.Path) {
		t.Errorf("a locked worktree: %v", perr)
	}
	run(t, repo, "worktree", "unlock", locked.Path)
	if err := os.Remove(filepath.Join(locked.Path, ".git")); err != nil {
		t.Fatal(err)
	}
	if perr := remove(locked.Path, false); perr == nil || !there(filepath.Join(locked.Path, "README.md")) {
		t.Errorf("a worktree that is none any more: %v", perr)
	}
	if perr := remove(locked.Path, true); perr != nil || there(locked.Path) {
		t.Errorf("with force: %v", perr)
	}
}

func must(p *project, perr *protocol.Error) *project {
	if perr != nil {
		panic(perr)
	}
	return p
}

func TestRemoveWithSubmodule(t *testing.T) {
	m, _ := open(t, false)
	repo, lib := newRepo(t, "app"), newRepo(t, "lib")
	run(t, repo, "-c", "protocol.file.allow=always", "submodule", "add", "-q", lib, "lib")
	run(t, repo, "commit", "-qm", "with a submodule")
	p, perr := m.Add(repo)
	if perr != nil {
		t.Fatal(perr)
	}
	wt, perr := m.CreateWorktree(protocol.WorktreeCreateParams{ProjectID: p.ID, Branch: "task"})
	if perr != nil {
		t.Fatal(perr)
	}
	run(t, wt.Path, "-c", "protocol.file.allow=always", "submodule", "update", "-q", "--init")
	write(t, filepath.Join(wt.Path, "lib", "new.txt"), "x")
	remove := func() *protocol.Error {
		return m.RemoveWorktree(protocol.WorktreeRemoveParams{ProjectID: p.ID, Path: wt.Path})
	}
	if perr := remove(); perr == nil || !strings.Contains(perr.Message, "untracked") {
		t.Errorf("with a change in the submodule: %v", perr)
	}
	if err := os.Remove(filepath.Join(wt.Path, "lib", "new.txt")); err != nil {
		t.Fatal(err)
	}
	if perr := remove(); perr != nil || there(wt.Path) {
		t.Errorf("without one: %v", perr)
	}
}

// Fix and fix are one file to git where the system does not tell them apart.
func TestBranchInOtherCase(t *testing.T) {
	m, _ := open(t, false)
	repo := newRepo(t, "app")
	run(t, repo, "branch", "feat/fix")
	p, perr := m.Add(repo)
	if perr != nil {
		t.Fatal(perr)
	}
	_, perr = m.CreateWorktree(protocol.WorktreeCreateParams{ProjectID: p.ID, Branch: "feat/Fix"})
	if same := runtime.GOOS == "windows" || runtime.GOOS == "darwin"; same && (perr == nil || perr.Code != protocol.ErrAlreadyExists) || !same && perr != nil {
		t.Errorf("a branch in other letters: %v", perr)
	}
	if _, perr := m.CreateWorktree(protocol.WorktreeCreateParams{ProjectID: p.ID, Branch: "feat/fix"}); perr != nil {
		t.Errorf("the branch itself: %v", perr)
	}
}

// A hook that fails after everything is done has not kept git from doing it.
func TestHookFailsAfterCheckout(t *testing.T) {
	m, _ := open(t, false)
	repo := newRepo(t, "app")
	hook := filepath.Join(repo, ".git", "hooks", "post-checkout")
	write(t, hook, "#!/bin/sh\nexit 1\n")
	if err := os.Chmod(hook, 0o755); err != nil {
		t.Fatal(err)
	}
	p, perr := m.Add(repo)
	if perr != nil {
		t.Fatal(perr)
	}
	wt, perr := m.CreateWorktree(protocol.WorktreeCreateParams{ProjectID: p.ID, Branch: "task"})
	if perr != nil || branchOf(wt) != "task" || !there(filepath.Join(wt.Path, "README.md")) {
		t.Fatalf("the worktree is %+v, %v", wt, perr)
	}
	path := filepath.Join(tempDir(t), "run")
	head := run(t, repo, "rev-parse", "HEAD")
	if err := m.CreateCheckout(context.Background(), p.ID, Checkout{Repo: p.Path, Path: path, Branch: "run"}, head); err != nil {
		t.Errorf("a checkout for a run: %v", err)
	}
}

// Without an answer the worktrees are taken to be what they were.
func TestGitGivesNoAnswer(t *testing.T) {
	m, events := open(t, false)
	repo := newRepo(t, "app")
	p, perr := m.Add(repo)
	if perr != nil {
		t.Fatal(perr)
	}
	if _, perr := m.CreateWorktree(protocol.WorktreeCreateParams{ProjectID: p.ID, Branch: "beside"}); perr != nil {
		t.Fatal(perr)
	}
	of := must(m.find(p.ID))
	t.Run("away", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir()) // there is no git
		m.refresh(of)
	})
	if got := describe(events.project(p.ID).Worktrees); got != "app=main beside=beside" {
		t.Errorf("then the project has %q", got)
	}
	if of.readable {
		t.Error("it is not tried again")
	}
	m.refresh(of)
	if !of.readable {
		t.Error("it cannot be read afterwards")
	}
}

// The index of a worktree changes with every command there, and says nothing
// about which worktrees there are.
func TestBooksChanged(t *testing.T) {
	books := t.TempDir()
	if err := os.Mkdir(filepath.Join(books, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	var p project
	if !p.booksChanged(books, []string{"a"}) {
		t.Error("nothing is known, and it does not matter")
	}
	p.linked.Store(&map[string]bool{"a": true, "gone": true})
	for name, want := range map[string]bool{"a": false, "gone": true, "new": true} {
		if got := p.booksChanged(books, []string{name}); got != want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestWhitespaceAtLineEnds(t *testing.T) {
	repo := newRepo(t, "app")
	run(t, repo, "config", "core.autocrlf", "false")
	first := run(t, repo, "rev-parse", "HEAD")
	write(t, filepath.Join(repo, "windows.txt"), "one\r\ntwo\r\n")
	run(t, repo, "add", ".")
	run(t, repo, "commit", "-qm", "CRLF")
	good := run(t, repo, "rev-parse", "HEAD")
	if out, err := CheckWhitespace(context.Background(), repo, first, good, 10*time.Second); err != nil {
		t.Errorf("lines that end with CRLF: %v\n%s", err, out)
	}
	write(t, filepath.Join(repo, "bad.txt"), "one \n")
	run(t, repo, "add", ".")
	run(t, repo, "commit", "-qm", "a space")
	if _, err := CheckWhitespace(context.Background(), repo, good, run(t, repo, "rev-parse", "HEAD"), 10*time.Second); err == nil {
		t.Error("a space at the end of a line is not seen")
	}
}

// The list can be older than what is on the disk. What came to stand in the
// place of a worktree is not the worktree.
func TestRemoveOnlyWhatIsTheWorktree(t *testing.T) {
	m, _ := open(t, false)
	repo := newRepo(t, "app")
	p, perr := m.Add(repo)
	if perr != nil {
		t.Fatal(perr)
	}
	of := must(m.find(p.ID))
	remove := func(path string, force bool) *protocol.Error {
		return m.RemoveWorktree(protocol.WorktreeRemoveParams{ProjectID: p.ID, Path: path, Force: force})
	}
	create := func(branch string) string {
		t.Helper()
		wt, perr := m.CreateWorktree(protocol.WorktreeCreateParams{ProjectID: p.ID, Branch: branch})
		if perr != nil {
			t.Fatal(perr)
		}
		return wt.Path
	}

	// Another repository, with nothing that is not committed.
	replaced := create("replaced")
	if err := os.RemoveAll(replaced); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "clone", "-q", newRepo(t, "other"), replaced)
	// A worktree of another repository.
	theirs := create("theirs")
	if err := os.RemoveAll(theirs); err != nil {
		t.Fatal(err)
	}
	run(t, newRepo(t, "another"), "worktree", "add", "-q", "-b", "x", theirs)
	// A folder, after somebody removed the worktree with git.
	folder := create("folder")
	run(t, repo, "worktree", "remove", folder)
	write(t, filepath.Join(folder, "README.md"), "mine")
	for _, path := range []string{replaced, theirs, folder} {
		for _, force := range []bool{false, true} {
			if perr := remove(path, force); perr == nil {
				t.Errorf("%s was removed, force %v", filepath.Base(path), force)
			}
			if !there(filepath.Join(path, "README.md")) {
				t.Fatalf("the files in %s are gone", filepath.Base(path))
			}
			// As it was before git was asked.
			m.mu.Lock()
			of.worktrees = append(of.worktrees, protocol.Worktree{Path: folder})
			m.mu.Unlock()
		}
	}

	// Its branch was left after the last look at it.
	left := create("left")
	run(t, left, "checkout", "-q", "--detach")
	commit(t, left, "new.txt", "new")
	if perr := remove(left, false); perr == nil || !strings.Contains(perr.Message, "on no branch") {
		t.Errorf("commits on no branch: %v", perr)
	}

	// The project itself, and what another project has inside.
	if err := os.MkdirAll(filepath.Join(left, "build"), 0o755); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(left, "build", "tool")
	run(t, repo, "clone", "-q", newRepo(t, "tool"), inside)
	if _, perr := m.Add(inside); perr != nil {
		t.Fatal(perr)
	}
	if perr := remove(left, true); perr == nil || perr.Code != protocol.ErrInUse || !there(filepath.Join(inside, "README.md")) {
		t.Errorf("with another project inside: %v", perr)
	}
}

// What only git's books say is inside does not keep a worktree.
func TestRemoveAroundOneThatIsGone(t *testing.T) {
	m, _ := open(t, false)
	p, perr := m.Add(newRepo(t, "app"))
	if perr != nil {
		t.Fatal(perr)
	}
	outer, perr := m.CreateWorktree(protocol.WorktreeCreateParams{ProjectID: p.ID, Branch: "outer"})
	if perr != nil {
		t.Fatal(perr)
	}
	inner, perr := m.CreateWorktree(protocol.WorktreeCreateParams{ProjectID: p.ID, Branch: "inner", Path: filepath.Join(outer.Path, "inner")})
	if perr != nil {
		t.Fatal(perr)
	}
	if err := os.RemoveAll(inner.Path); err != nil {
		t.Fatal(err)
	}
	if perr := m.RemoveWorktree(protocol.WorktreeRemoveParams{ProjectID: p.ID, Path: outer.Path}); perr != nil || there(outer.Path) {
		t.Errorf("around one that was deleted by hand: %v", perr)
	}
}

// git that is stopped while it makes a worktree leaves it locked.
func TestRemoveOneThatWasNeverFinished(t *testing.T) {
	m, _ := open(t, false)
	repo := newRepo(t, "app")
	p, perr := m.Add(repo)
	if perr != nil {
		t.Fatal(perr)
	}
	wt, perr := m.CreateWorktree(protocol.WorktreeCreateParams{ProjectID: p.ID, Branch: "half"})
	if perr != nil {
		t.Fatal(perr)
	}
	write(t, filepath.Join(repo, ".git", "worktrees", "half", "locked"), "initializing")
	if err := os.Remove(filepath.Join(wt.Path, "README.md")); err != nil {
		t.Fatal(err)
	}
	remove := func(force bool) *protocol.Error {
		return m.RemoveWorktree(protocol.WorktreeRemoveParams{ProjectID: p.ID, Path: wt.Path, Force: force})
	}
	if perr := remove(false); perr == nil || !strings.Contains(perr.Message, "modified") {
		t.Errorf("without force: %v", perr)
	}
	if perr := remove(true); perr != nil || there(wt.Path) || strings.Contains(run(t, repo, "worktree", "list"), "half") {
		t.Errorf("with force: %v", perr)
	}

	// And one whose .git leads nowhere.
	if wt, perr = m.CreateWorktree(protocol.WorktreeCreateParams{ProjectID: p.ID, Branch: "half"}); perr != nil {
		t.Fatal(perr)
	}
	write(t, filepath.Join(wt.Path, ".git"), "gitdir: "+filepath.Join(repo, "nowhere"))
	if perr := remove(false); perr == nil || !strings.Contains(perr.Message, "modified") {
		t.Errorf("with a broken .git, without force: %v", perr)
	}
	if perr := remove(true); perr != nil || there(wt.Path) || strings.Contains(run(t, repo, "worktree", "list"), "half") {
		t.Errorf("with a broken .git, with force: %v", perr)
	}
}

// A file that may only be read goes as well, and a directory that a program is
// in stays, empty, and is no worktree any more.
func TestRemoveWhatHoldsOn(t *testing.T) {
	m, events := open(t, false)
	repo := newRepo(t, "app")
	write(t, filepath.Join(repo, ".gitignore"), "cache\n")
	run(t, repo, "add", ".")
	run(t, repo, "commit", "-qm", "ignore")
	p, perr := m.Add(repo)
	if perr != nil {
		t.Fatal(perr)
	}
	wt, perr := m.CreateWorktree(protocol.WorktreeCreateParams{ProjectID: p.ID, Branch: "task"})
	if perr != nil {
		t.Fatal(perr)
	}
	kept := filepath.Join(wt.Path, "cache", "a.txt")
	write(t, kept, "x")
	if err := os.Chmod(kept, 0o444); err != nil {
		t.Fatal(err)
	}
	// It waits for something to read.
	program := exec.Command("git", "cat-file", "--batch")
	program.Dir = wt.Path
	stdin, err := program.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := program.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { stdin.Close(); _ = program.Wait() }()
	if perr := m.RemoveWorktree(protocol.WorktreeRemoveParams{ProjectID: p.ID, Path: wt.Path}); perr != nil {
		t.Errorf("with a program in it: %v", perr)
	}
	if entries, err := os.ReadDir(wt.Path); err == nil && len(entries) > 0 {
		t.Errorf("%d entries are left", len(entries))
	}
	if out := run(t, repo, "worktree", "list"); strings.Contains(out, "task") {
		t.Errorf("git still lists it:\n%s", out)
	}
	if got := describe(events.project(p.ID).Worktrees); got != "app=main" {
		t.Errorf("the project has %q", got)
	}
}

// The commits of a submodule are kept with the worktree, and go with it.
func TestRemoveWithCommitsInASubmodule(t *testing.T) {
	m, _ := open(t, false)
	repo, lib := newRepo(t, "app"), newRepo(t, "lib")
	run(t, repo, "-c", "protocol.file.allow=always", "submodule", "add", "-q", lib, "lib")
	run(t, repo, "commit", "-qm", "with a submodule")
	p, perr := m.Add(repo)
	if perr != nil {
		t.Fatal(perr)
	}
	wt, perr := m.CreateWorktree(protocol.WorktreeCreateParams{ProjectID: p.ID, Branch: "task"})
	if perr != nil {
		t.Fatal(perr)
	}
	run(t, wt.Path, "-c", "protocol.file.allow=always", "submodule", "update", "-q", "--init")
	inner := filepath.Join(wt.Path, "lib")
	commit(t, inner, "new.txt", "new")
	run(t, wt.Path, "commit", "-qam", "use it")
	remove := func() *protocol.Error {
		return m.RemoveWorktree(protocol.WorktreeRemoveParams{ProjectID: p.ID, Path: wt.Path})
	}
	if perr := remove(); perr == nil || !strings.Contains(perr.Message, "not pushed") || !there(filepath.Join(inner, "new.txt")) {
		t.Errorf("with a commit that is nowhere else: %v", perr)
	}
	run(t, inner, "push", "-q", "origin", "HEAD:refs/heads/new")
	write(t, filepath.Join(inner, "new.txt"), "newer")
	run(t, inner, "stash")
	if perr := remove(); perr == nil || !strings.Contains(perr.Message, "not pushed") || !there(filepath.Join(inner, "new.txt")) {
		t.Errorf("with a stash: %v", perr)
	}
	// Its repository stays when it is taken out of the worktree.
	run(t, wt.Path, "submodule", "deinit", "-q", "--force", "lib")
	if perr := remove(); perr == nil || !strings.Contains(perr.Message, "not pushed") {
		t.Errorf("with a stash of one that is not there now: %v", perr)
	}
	run(t, wt.Path, "-c", "protocol.file.allow=always", "submodule", "update", "-q", "--init")
	run(t, inner, "stash", "drop", "-q")
	if perr := remove(); perr != nil || there(wt.Path) {
		t.Errorf("once it is pushed: %v", perr)
	}
}

// Where a clone has one branch only, git follows no other, and makes the
// worktree all the same.
func TestBranchThatCannotBeFollowed(t *testing.T) {
	m, _ := open(t, false)
	origin := newRepo(t, "origin")
	run(t, origin, "branch", "one")
	run(t, origin, "branch", "two")
	clone := filepath.Join(tempDir(t), "clone")
	run(t, origin, "clone", "-q", "--single-branch", origin, clone)
	run(t, clone, "fetch", "-q", "origin", "+refs/heads/*:refs/remotes/origin/*")
	p, perr := m.Add(clone)
	if perr != nil {
		t.Fatal(perr)
	}
	for branch, base := range map[string]string{"one": "", "two": "origin/two"} {
		if wt, perr := m.CreateWorktree(protocol.WorktreeCreateParams{ProjectID: p.ID, Branch: branch, Base: base}); perr != nil || branchOf(wt) != branch {
			t.Errorf("%s from %q: %+v, %v", branch, base, wt, perr)
		}
	}
}

// A worktree that somebody else made in the same place at the same moment is
// not the one that was asked for.
func TestMade(t *testing.T) {
	repo := newRepo(t, "app")
	other := filepath.Join(tempDir(t), "other")
	run(t, repo, "worktree", "add", "-q", "-b", "side", other)
	failed := errors.New("a hook failed")
	if !made(repo, other, "side", failed) {
		t.Error("the one that was asked for")
	}
	if made(repo, other, "a-b", failed) || made(repo, other, "", failed) {
		t.Error("one with another branch")
	}
	if made(repo, other, "side", context.DeadlineExceeded) {
		t.Error("one that git was stopped from finishing")
	}
}

// While git gives no answer, a worktree that is gone does not have it asked
// over and over.
func TestNoHurryWithoutAnAnswer(t *testing.T) {
	m, _ := open(t, false)
	p, perr := m.Add(newRepo(t, "app"))
	if perr != nil {
		t.Fatal(perr)
	}
	of := must(m.find(p.ID))
	of.took.Store(int64(time.Minute))
	before := of.refreshed.Load()
	for range 3 {
		m.check(of, []root{{path: filepath.Join(p.Path, "gone")}}, nil, false)
	}
	time.Sleep(2 * refreshGap)
	if of.refreshed.Load() != before {
		t.Error("it was read again at once")
	}
}

// Two folders of branches that differ in case are one folder on the disk.
func TestSameButForCase(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"fix", "Fix", true}, {"feat/one", "Feat/two", true}, {"feat/One", "feat/one", true}, {"a/b/c", "a/B/d", true},
		{"feat/one", "feat/two", false}, {"fix", "fix/one", false}, {"one/fix", "two/Fix", false}, {"수정/a", "수정/b", false},
	} {
		if got := sameButForCase(c.a, c.b); got != c.want || sameButForCase(c.b, c.a) != c.want {
			t.Errorf("%s and %s: %v", c.a, c.b, got)
		}
	}
}
