package folders

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// tree makes folders below a new one. A name that ends in .git is a repository
// on the branch main, and one with an @ has that branch.
func tree(t testing.TB, names ...string) string {
	t.Helper()
	root := canonical(t.TempDir())
	for _, name := range names {
		name, branch, _ := strings.Cut(name, "@")
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
		if branch != "" {
			write(t, filepath.Join(path, ".git", "HEAD"), "ref: refs/heads/"+branch+"\n")
		}
	}
	return root
}

func write(t testing.TB, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// short has the folders relative to root, with a star for a repository.
func short(root string, result protocol.FolderListResult) []string {
	out := []string{}
	for _, folder := range result.Folders {
		rel, err := filepath.Rel(root, folder.Path)
		if err != nil {
			rel = folder.Path
		}
		if rel = filepath.ToSlash(rel); folder.Repo {
			rel += "*" + folder.Branch
		}
		out = append(out, rel)
	}
	return out
}

func check(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func find(f *Finder, query string) protocol.FolderListResult {
	return f.Find(context.Background(), query, func([]protocol.Folder) {})
}

func TestFindByName(t *testing.T) {
	root := tree(t, "shop@main", "projects/shop-admin@develop", "projects/old/workshop", "projects/My Shop Theme@main",
		"projects/shop-admin/src/shop", "node_modules/shop", "go/pkg/mod/shop", "go/src/shop-go@main", ".cache/shop", ".shop", "deep/shop/inner/shop", "other/project")
	check(t, short(root, find(Below(root), "SHOP")), []string{"shop*main", "deep/shop", "deep/shop/inner/shop", "projects/shop-admin*develop", "go/src/shop-go*main", "projects/My Shop Theme*main", "projects/old/workshop"})
	check(t, short(root, find(Below(root), "theme shop")), []string{"projects/My Shop Theme*main"})
	check(t, short(root, find(Below(root), ".shop")), []string{".shop"})
	check(t, short(root, find(Below(root), "nothing like it")), []string{})
	check(t, short(root, find(Below(root), "  ")), []string{})
}

func TestKoreanNamesInBothSpellings(t *testing.T) {
	// 한글 작업, with each syllable put together from its letters.
	apart := "\u1112\u1161\u11ab\u1100\u1173\u11af \u110c\u1161\u11a8\u110b\u1165\u11b8"
	if fold(apart) != "한글 작업" {
		t.Fatalf("%q", fold(apart))
	}
	if odd := "\u1161\u11ab\u1112"; fold(odd) != odd {
		t.Fatal("letters that make no syllable have to stay")
	}
	root := tree(t, "a/"+apart, "b/한글 문서")
	check(t, short(root, find(Below(root), "작업")), []string{"a/" + apart})
	check(t, short(root, find(Below(root), "한글")), []string{"b/한글 문서", "a/" + apart})
}

// link makes a link to a folder, as anyone may on this system.
func link(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		if runtime.GOOS != "windows" {
			t.Fatal(err)
		}
		if out, err := junction(target, path); err != nil {
			t.Skipf("no links here: %v %s", err, out)
		}
	}
}

func TestLinksAreNotFollowed(t *testing.T) {
	outside := tree(t, "found/shop@main")
	root := tree(t, "in/shop@main", "work")
	link(t, outside, filepath.Join(root, "out"))
	link(t, root, filepath.Join(root, "work", "round"))
	link(t, filepath.Join(outside, "found"), filepath.Join(root, "work", "shop-link"))
	check(t, short(root, find(Below(root), "shop")), []string{"in/shop*main"})
	result, perr := Below(root).Scan(t.Context(), root)
	if perr != nil {
		t.Fatal(perr)
	}
	check(t, short(root, result), []string{"in/shop*main"})
	if got := Below(root).Recent(t.Context(), []string{filepath.Join(root, "out", "found", "shop")}, never); len(got.Folders) != 0 {
		t.Errorf("a folder behind a link: %+v", got.Folders)
	}
}

func never(string) bool { return false }

// A file in a download must not have this machine turn to another one, just by
// being found.
func TestNothingElsewhereIsAskedFor(t *testing.T) {
	far := []string{"//192.0.2.1/share/repo/.git", "//192.0.2.1/share/repo/.git/worktrees/x"}
	if runtime.GOOS == "windows" {
		// A drive that is not there stands for one that is somewhere else.
		for letter := 'Z'; letter > 'C'; letter-- {
			if drive := string(letter) + `:\`; !readDisks().has(drive) {
				far = append(far, drive+`repo\.git\worktrees\x`)
				break
			}
		}
	}
	root := tree(t, "a/shop-0", "a/shop-1", "a/shop-2", "a/shop-3", "real@main")
	link(t, filepath.Join(root, "real"), filepath.Join(root, "linked"))
	far = append(far, filepath.Join(root, "linked", ".git", "worktrees", "x"))
	for i, git := range far {
		write(t, filepath.Join(root, "a", fmt.Sprintf("shop-%d", i), ".git"), "gitdir: "+git+"\n")
	}
	f := Below(root)
	begun := time.Now()
	for _, folder := range find(f, "shop").Folders {
		if folder.Branch != "" {
			t.Errorf("%+v", folder)
		}
	}
	if _, perr := f.Scan(t.Context(), filepath.Join(root, "a")); perr != nil {
		t.Fatal(perr)
	}
	var noted []string
	for i := range far {
		noted = append(noted, filepath.Join(root, "a", fmt.Sprintf("shop-%d", i)))
	}
	if runtime.GOOS == "windows" {
		noted = append(noted, `\\192.0.2.1\share\repo`, `//192.0.2.1/share/repo`, `\\?\UNC\192.0.2.1\share\repo`)
	}
	f.Recent(t.Context(), noted, never)
	if spent := time.Since(begun); spent > 5*time.Second {
		t.Errorf("it took %v, as if something had been waited for", spent)
	}
	if runtime.GOOS == "windows" {
		if f.disks.has(`\\192.0.2.1\share`) || f.disks.has(`\\?\C:\x`) || f.disks.has(`\x`) || !f.disks.has(root) {
			t.Error("a path was taken for one of this machine, or the other way round")
		}
		if result, perr := f.Scan(t.Context(), `\\192.0.2.1\share\repo`); perr != nil || len(result.Folders) != 0 || !result.Truncated {
			t.Errorf("%+v %v", result, perr)
		}
	}
}

func TestScanForRepositories(t *testing.T) {
	root := tree(t, "work/storefront@main", "work/clients/theme@develop", "work/clients/theme/vendor/inner@main", "work/empty", "work/node_modules/x@main", "elsewhere/app@main")
	// Two of a repository's other folders: one beside it, and one whose repository is somewhere else.
	for name, main := range map[string]string{"work/storefront.worktrees/fix": "work/storefront", "work/app-fix": "elsewhere/app"} {
		trees := filepath.Join(root, filepath.FromSlash(main), ".git", "worktrees", "fix")
		write(t, filepath.Join(trees, "HEAD"), "ref: refs/heads/fix\n")
		write(t, filepath.Join(root, filepath.FromSlash(name), ".git"), "gitdir: "+filepath.ToSlash(trees)+"\n")
	}
	result, perr := Below(root).Scan(t.Context(), filepath.Join(root, "work"))
	if perr != nil {
		t.Fatal(perr)
	}
	check(t, short(root, result), []string{"elsewhere/app*main", "work/clients/theme*develop", "work/storefront*main"})
	// By its name a repository is found once, not with each of its folders.
	check(t, short(root, find(Below(root), "fix")), []string{})
	if _, perr := Below(root).Scan(t.Context(), "work"); perr == nil {
		t.Error("a path that is not absolute was taken")
	}
	if _, perr := Below(root).Scan(t.Context(), filepath.Join(root, "gone")); perr == nil || perr.Code != protocol.ErrNotFound {
		t.Error(perr)
	}
	f := Below(root)
	f.limits.found = 2
	if result, _ := f.Scan(t.Context(), root); len(result.Folders) != 2 || !result.Truncated {
		t.Errorf("%+v", result)
	}
}

func TestRecentFolders(t *testing.T) {
	root := tree(t, "one@main", "two/packages/app", "two@develop", "notes", "added@main", "tmp/try@main", ".claude/x", "node_modules/x", "three@main", "top/three-fix")
	trees := filepath.Join(root, "three", ".git", "worktrees", "fix")
	write(t, filepath.Join(trees, "HEAD"), "ref: refs/heads/fix\n")
	write(t, filepath.Join(root, "top", "three-fix", ".git"), "gitdir: "+trees+"\n")
	now := time.Now()
	for i, name := range []string{"one", "three", "two"} {
		old := now.Add(-time.Duration(i+1) * 24 * time.Hour)
		for _, file := range []string{"HEAD"} {
			if err := os.Chtimes(filepath.Join(root, name, ".git", file), old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	old := now.Add(-100 * time.Hour)
	if err := os.Chtimes(filepath.Join(root, "notes"), old, old); err != nil {
		t.Fatal(err)
	}
	f := Below(root)
	f.temp = []string{filepath.Join(root, "tmp")}
	noted := []string{root, filepath.VolumeName(root) + string(filepath.Separator), "relative", ""}
	for _, name := range []string{"notes", "two/packages/app", "one", "one", "gone", "added", "tmp/try", ".claude/x", "node_modules/x", "top/three-fix", "three"} {
		noted = append(noted, filepath.ToSlash(filepath.Join(root, name)))
	}
	result := f.Recent(t.Context(), noted, func(path string) bool { return filepath.Base(path) == "added" })
	check(t, short(root, result), []string{"one*main", "three*main", "two*develop", "notes"})
	for _, folder := range result.Folders {
		if _, err := time.Parse(time.RFC3339, folder.At); err != nil {
			t.Error(err)
		}
	}
	f.limits.found = 1
	if result = f.Recent(t.Context(), noted, never); len(result.Folders) != 1 || !result.Truncated {
		t.Errorf("%+v", result)
	}
}

func TestSearchesAreHeldBack(t *testing.T) {
	var names []string
	for i := range 30 {
		for j := range 10 {
			names = append(names, fmt.Sprintf("d%02d/e%02d/shop", i, j))
		}
	}
	root := tree(t, names...)
	for name, change := range map[string]func(*limits){
		"folders": func(l *limits) { l.folders = 20 },
		"entries": func(l *limits) { l.entries = 50 },
		"waiting": func(l *limits) { l.waiting = 10 },
		"found":   func(l *limits) { l.found = 5 },
		"time":    func(l *limits) { l.time = time.Nanosecond },
	} {
		f := Below(root)
		change(&f.limits)
		if result := find(f, "shop"); !result.Truncated || len(result.Folders) == 300 {
			t.Errorf("%s: %d found, truncated %v", name, len(result.Folders), result.Truncated)
		}
	}
	f := Below(root)
	f.limits.depth = 2
	if result := find(f, "shop"); len(result.Folders) != 0 {
		t.Errorf("below the depth: %d", len(result.Folders))
	}
	f = Below(root)
	f.limits.found = 1000
	if result := find(f, "shop"); result.Truncated || len(result.Folders) != 300 {
		t.Errorf("%d found, truncated %v", len(result.Folders), result.Truncated)
	}
	// One that nobody waits for any more ends, and gives its place to the next.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if result := f.Find(ctx, "shop", func([]protocol.Folder) {}); !result.Truncated {
		t.Error("it went on")
	}
	if len(slots) != 0 {
		t.Error("it keeps its place")
	}
}

func TestSkipped(t *testing.T) {
	f := Below(canonical(t.TempDir()))
	top := filepath.VolumeName(f.home) + string(filepath.Separator)
	names := map[string][]string{"windows": {"Windows", "Program Files", "Users", "$Recycle.Bin"}, "linux": {"proc", "sys", "usr"}, "darwin": {"System", "Library", "Applications"}}[runtime.GOOS]
	for _, name := range names {
		if !f.skipped(top, name) {
			t.Errorf("%s at the top is gone into", name)
		}
		if f.skipped(filepath.Join(top, "work"), name) {
			t.Errorf("work/%s is left out", name)
		}
	}
}
