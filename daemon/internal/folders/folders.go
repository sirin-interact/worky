// Package folders finds folders on this machine: by a part of their name, the
// repositories in one of them, and those that somebody has worked in.
//
// It goes over the disks of the user, so it is held back in every way. It has
// little time, goes only so deep, opens and keeps only so many folders, and ends
// with its context. It leaves out what the system or a package manager looks
// after. It reads names and what Git notes about a checkout, runs no program,
// and never leaves the machine: not over a link, not to a drive of another
// computer, and not where a file in a folder points to.
package folders

import (
	"cmp"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/files"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// limits is how much a search may do.
type limits struct {
	time    time.Duration
	depth   int // below the folder it starts in
	folders int // that are opened
	entries int // that are read
	waiting int // that are kept in memory for later
	found   int // that are kept as the result
}

var (
	findLimits   = limits{time: 10 * time.Second, depth: 10, folders: 400_000, entries: 4_000_000, waiting: 100_000, found: 60}
	scanLimits   = limits{time: 5 * time.Second, depth: 5, folders: 50_000, entries: 1_000_000, waiting: 20_000, found: 200}
	recentLimits = limits{time: 3 * time.Second, found: 24}
)

const (
	// The most paths that are looked at for the folders worked in.
	maxNoted = 400
	// How often a client hears what a search has found so far.
	tellEvery = 150 * time.Millisecond
)

// At most this many searches go on at once, whoever asked for them.
var slots = make(chan struct{}, 2)

// Finder knows where to look on this machine.
type Finder struct {
	home   string
	starts []string // besides home
	temp   []string
	disks  disks
	limits limits // what is set here counts instead of a search's own
}

// New looks up which disks there are. They come and go, so each search has a
// Finder of its own.
func New() *Finder {
	home, _ := os.UserHomeDir()
	f := &Finder{home: canonical(home), disks: readDisks(), temp: []string{canonical(os.TempDir())}}
	if runtime.GOOS != "windows" {
		f.temp = append(f.temp, "/tmp", "/var/tmp", "/private/tmp", "/private/var/tmp", "/var/folders", "/private/var/folders")
	}
	f.starts = f.disks.roots()
	return f
}

// AtHome is New for a search that is to stay in the user's home.
func AtHome() *Finder {
	f := New()
	f.starts = nil
	return f
}

// Below returns a Finder that knows of one folder only, and takes nothing in it
// for temporary.
func Below(home string) *Finder { return &Finder{home: canonical(home), disks: readDisks()} }

// canonical spells a path as the disk has it.
func canonical(path string) string {
	if path == "" {
		return ""
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return filepath.Clean(path)
}

func (f *Finder) bounds(l limits) limits {
	return limits{
		time: cmp.Or(f.limits.time, l.time), depth: cmp.Or(f.limits.depth, l.depth), folders: cmp.Or(f.limits.folders, l.folders),
		entries: cmp.Or(f.limits.entries, l.entries), waiting: cmp.Or(f.limits.waiting, l.waiting), found: cmp.Or(f.limits.found, l.found),
	}
}

// Find looks for folders whose name has every word of query in it, first at
// home. tell gets the best ones so far, now and then.
func (f *Finder) Find(ctx context.Context, query string, tell func([]protocol.Folder)) protocol.FolderListResult {
	words := strings.Fields(fold(query))
	limits := f.bounds(findLimits)
	best := &best{max: limits.found}
	if len(words) == 0 {
		return best.result(false)
	}
	hidden := strings.HasPrefix(words[0], ".")
	w := &walk{limits: limits, skip: f.skipped, disks: f.disks}
	w.seen = func(path string, depth int) {
		name := fold(filepath.Base(path))
		if strings.HasPrefix(name, ".") && !hidden {
			return
		}
		score, ok := match(name, words)
		if !ok || !best.wants(score, depth, path) {
			return
		}
		at := f.checkout(path)
		if at.main != "" {
			return // the repository it belongs to has a folder of its own
		}
		best.add(hit{folder: at.folder(path), score: score, depth: depth})
	}

	ctx, cancel := context.WithTimeout(ctx, limits.time)
	defer cancel()
	stop := make(chan struct{})
	var telling sync.WaitGroup
	telling.Go(func() {
		ticker := time.NewTicker(tellEvery)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				if news := best.news(); news != nil {
					tell(news)
				}
			}
		}
	})
	cut := w.run(ctx, append([]string{f.home}, f.starts...))
	close(stop)
	telling.Wait()
	return best.result(cut)
}

// Scan returns the repositories below a folder, by their paths.
func (f *Finder) Scan(ctx context.Context, dir string) (protocol.FolderListResult, *protocol.Error) {
	dir, perr := files.Clean(dir)
	if perr != nil {
		return protocol.FolderListResult{}, perr
	}
	none := protocol.FolderListResult{Folders: []protocol.Folder{}}
	// Another computer is only asked for what the user names, never for what
	// may be below it.
	if !f.disks.has(dir) {
		none.Truncated = true
		return none, nil
	}
	info, err := os.Stat(dir)
	if err != nil {
		return none, files.Error(err)
	}
	if !info.IsDir() {
		return none, protocol.Errorf(protocol.ErrInvalidRequest, "%q is not a directory", dir)
	}
	limits := f.bounds(scanLimits)
	var mu sync.Mutex
	found := make(map[string]protocol.Folder)
	full := false
	w := &walk{limits: limits, skip: f.skipped, disks: f.disks}
	w.repo = func(path string) {
		at := f.checkout(path)
		if at.main != "" {
			// One of the folders a repository has besides its own.
			path = at.main
			if at = f.checkout(path); !at.repo || at.main != "" {
				return
			}
		}
		if !at.repo {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if _, ok := found[path]; !ok && len(found) >= limits.found {
			full = true
			return
		}
		found[path] = at.folder(path)
	}
	ctx, cancel := context.WithTimeout(ctx, limits.time)
	defer cancel()
	cut := w.run(ctx, []string{dir})
	for _, folder := range found {
		none.Folders = append(none.Folders, folder)
	}
	slices.SortFunc(none.Folders, func(a, b protocol.Folder) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Path), strings.ToLower(b.Path)), strings.Compare(a.Path, b.Path))
	})
	none.Truncated = cut || full
	return none, nil
}

// Recent returns the folders worked in, the latest first. noted are the paths
// that agents and clients remember. Those that are gone, temporary or in a
// project that is known are left out, and the folders of one repository are one.
func (f *Finder) Recent(ctx context.Context, noted []string, known func(path string) bool) protocol.FolderListResult {
	limits := f.bounds(recentLimits)
	ctx, cancel := context.WithTimeout(ctx, limits.time)
	defer cancel()
	result := protocol.FolderListResult{Folders: []protocol.Folder{}}
	seen := make(map[string]bool)
	for i, path := range noted {
		if ctx.Err() != nil || i == maxNoted {
			result.Truncated = true
			break
		}
		path, at, ok := f.worked(path)
		if !ok || seen[path] {
			continue
		}
		seen[path] = true
		if known(path) {
			continue
		}
		folder := at.folder(path)
		folder.At = lastUse(path, at).UTC().Format(time.RFC3339)
		result.Folders = append(result.Folders, folder)
	}
	slices.SortStableFunc(result.Folders, func(a, b protocol.Folder) int { return strings.Compare(b.At, a.At) })
	if len(result.Folders) > limits.found {
		result.Folders, result.Truncated = result.Folders[:limits.found], true
	}
	return result
}

// worked returns what to offer for a path somebody has worked at: the main
// folder of the repository it is in, or the folder itself.
func (f *Finder) worked(path string) (string, checkout, bool) {
	none := checkout{}
	path = filepath.Clean(filepath.FromSlash(plain(path)))
	if !filepath.IsAbs(path) || !f.disks.has(path) || !f.straight(path) || f.temporary(path) {
		return "", none, false
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		return "", none, false
	}
	path = canonical(path)
	for dir := path; !f.top(dir); dir = filepath.Dir(dir) {
		at := f.checkout(dir)
		if at.main != "" {
			dir = at.main
			if at = f.checkout(dir); at.main != "" || f.temporary(dir) {
				return "", none, false
			}
		}
		if at.repo {
			return dir, at, true
		}
	}
	return path, none, !f.top(path)
}

// top tells the folders that hold everything, which nobody means to add.
func (f *Finder) top(dir string) bool {
	return filepath.Dir(dir) == dir || same(dir, f.home)
}

// temporary tells what is gone soon. Where the home itself is in such a place, as
// in a test, that says nothing of what is in it.
func (f *Finder) temporary(path string) bool {
	return slices.ContainsFunc(f.temp, func(temp string) bool { return within(path, temp) && !(within(f.home, temp) && within(path, f.home)) })
}

// straight reports whether a path leads to a folder without a link in it, and
// without one that searches leave out. How the user's home is reached is their
// own business.
func (f *Finder) straight(path string) bool {
	from := filepath.VolumeName(path) + string(filepath.Separator)
	if f.home != "" && within(path, f.home) {
		from = f.home
	}
	rest, err := filepath.Rel(from, path)
	if err != nil {
		return false
	}
	if rest == "." {
		return true
	}
	dir := from
	for name := range strings.SplitSeq(rest, string(filepath.Separator)) {
		// The home of the user is among what is skipped on its disk.
		if f.skipped(dir, name) && !within(f.home, filepath.Join(dir, name)) || strings.HasPrefix(name, ".") {
			return false
		}
		dir = filepath.Join(dir, name)
		if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
			return false
		}
	}
	return true
}

// checkout is what a folder is to Git.
type checkout struct {
	repo   bool
	branch string
	git    string // where Git keeps what it notes, unless that is somewhere else
	main   string // for a linked worktree, the folder of its repository
}

func (c checkout) folder(path string) protocol.Folder {
	return protocol.Folder{Path: path, Repo: c.repo, Branch: c.branch}
}

func (f *Finder) checkout(dir string) checkout {
	named, refused := false, false
	git, branch, repo := files.Checkout(dir, func(git string) bool {
		named, refused = true, !f.disks.has(git) || !f.unlinked(git)
		return !refused
	})
	if refused {
		// Nothing else is to be looked for there either.
		return checkout{repo: repo}
	}
	c := checkout{repo: repo, branch: branch, git: git}
	// A linked worktree has its notes in worktrees/ of the repository's own.
	if trees := filepath.Dir(git); repo && named && filepath.Base(trees) == "worktrees" {
		if own := filepath.Dir(trees); filepath.Base(own) == ".git" {
			c.main = filepath.Dir(own)
		}
	}
	return c
}

// unlinked reports whether no link is on the way to a path. It is asked before
// anything there is opened, for a link can lead to another computer.
func (f *Finder) unlinked(path string) bool {
	from := filepath.VolumeName(path) + string(filepath.Separator)
	if f.home != "" && within(path, f.home) {
		from = f.home
	}
	rest, err := filepath.Rel(from, path)
	if err != nil {
		return false
	}
	dir := from
	for name := range strings.SplitSeq(rest, string(filepath.Separator)) {
		dir = filepath.Join(dir, name)
		if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
			return false
		}
	}
	return true
}

// lastUse returns about when something last happened in a folder.
func lastUse(path string, at checkout) time.Time {
	var last time.Time
	look := func(path string) {
		if info, err := os.Lstat(path); err == nil && info.ModTime().After(last) {
			last = info.ModTime()
		}
	}
	if at.git == "" {
		look(path)
		return last
	}
	for _, name := range []string{"index", "HEAD", filepath.Join("logs", "HEAD")} {
		look(filepath.Join(at.git, name))
	}
	return last
}

func same(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// within reports whether path is dir or below it, by its text alone.
func within(path, dir string) bool {
	if dir == "" {
		return false
	}
	if same(path, dir) {
		return true
	}
	dir = strings.TrimSuffix(dir, string(filepath.Separator)) + string(filepath.Separator)
	return len(path) > len(dir) && same(path[:len(dir)], dir)
}

// The entries of a folder are read in pieces, because it can have a million.
const piece = 512

// readFolder calls fn with the entries of a folder, a piece at a time, until it
// returns false.
func readFolder(path string, fn func([]fs.DirEntry) bool) {
	dir, err := os.Open(path)
	if err != nil {
		return
	}
	defer dir.Close()
	for {
		entries, err := dir.ReadDir(piece)
		if len(entries) > 0 && !fn(entries) || err != nil || len(entries) == 0 {
			return
		}
	}
}
