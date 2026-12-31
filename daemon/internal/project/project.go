// Package project keeps the git repositories the daemon has been told about,
// and their worktrees.
package project

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/guard"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/statefile"
	"github.com/sirin-interact/worky/daemon/internal/watch"
)

// How often each worktree's directory is checked to still be there. Deleting
// one by hand changes nothing git keeps, so nothing else would say. Tests
// lower it.
var checkInterval = 5 * time.Second

const (
	// A repository that could not be read is tried again every so many
	// checks.
	retryEvery = 6

	// The least time between two readings of a repository's worktrees that
	// changes on disk set off.
	refreshGap = 500 * time.Millisecond
	// The longest it is stretched to when readings take long.
	longestGap = 30 * time.Second
)

// begun is what times are counted from that must not jump when someone sets
// the clock.
var begun = time.Now()

// Manager owns the daemon's projects.
type Manager struct {
	file    string
	watcher *watch.Watcher

	// addMu is held while a project is added, so one repository is not added
	// twice.
	addMu sync.Mutex

	// emitMu is held while an event is sent, so subscribers get events in the
	// order things happened.
	emitMu sync.Mutex

	mu          sync.Mutex
	projects    []*project
	subs        map[uint64]func(event string, data any)
	nextSub     uint64
	onWorktrees func()

	stop     chan struct{}
	stopOnce sync.Once
}

type project struct {
	id   string
	path string

	// Guarded by Manager.mu.
	name      string
	titles    map[string]title // by the path of the worktree
	worktrees []protocol.Worktree
	roots     []root
	placed    []root // the roots when the repository could last be read
	// The worktrees git lists whose directory was not there at the last
	// reading.
	missing []string

	// refreshMu is held while the worktrees are read again.
	refreshMu sync.Mutex
	queued    atomic.Bool
	refreshed atomic.Int64 // when the last reading began, as the time since begun
	took      atomic.Int64 // how long that reading took
	checking  atomic.Bool  // its directories are being looked at
	// linked has the names of the worktrees that git keeps books on and that
	// are watched each on its own.
	linked atomic.Pointer[map[string]bool]
	// The rest is guarded by refreshMu.
	readable bool
	read     bool   // it was, or it was found not to be a repository
	common   string // the repository's own directory, once known
	watches  map[string]*watch.Watch
	removed  bool
}

// title says what a worktree is used for.
type title struct {
	// Given is what a user called it. Noted is what the last program in it
	// said it was working on, and counts while Given is empty.
	Given string `json:"given,omitempty"`
	Noted string `json:"noted,omitempty"`
	// Used says that somebody has worked in it here, whoever made it.
	Used bool `json:"used,omitempty"`
}

func (t title) String() string {
	if t.Given != "" {
		return t.Given
	}
	return t.Noted
}

// root is a worktree's directory, and what tells it from any other.
type root struct {
	path string
	info os.FileInfo
}

// stored is the part of a project that is kept between runs.
type stored struct {
	ID     string           `json:"id"`
	Name   string           `json:"name"`
	Path   string           `json:"path"`
	Titles map[string]title `json:"titles,omitempty"`
}

type storedFile struct {
	Projects []stored `json:"projects"`
}

// How long Open waits for the repositories to be read. Tests lower it.
var openWait = 3 * time.Second

// Open returns a Manager holding the projects saved in file. watcher lets it
// notice what git commands run elsewhere change. It may be nil.
func Open(file string, watcher *watch.Watcher) (*Manager, error) {
	m := &Manager{
		file:    file,
		watcher: watcher,
		subs:    make(map[uint64]func(string, any)),
		stop:    make(chan struct{}),
	}

	saved, err := statefile.Load[storedFile](file)
	if err != nil {
		return nil, err
	}

	for _, s := range saved.Projects {
		m.projects = append(m.projects, &project{id: s.ID, name: s.Name, path: s.Path, titles: s.Titles})
	}
	// Only once all are listed, because a refresh can save the list.
	projects, read := slices.Clone(m.projects), make(chan struct{})
	go func() {
		defer close(read)
		var wg sync.WaitGroup
		for _, p := range projects {
			wg.Go(func() { guard.Do("reading worktrees", func() { m.refresh(p) }) })
		}
		wg.Wait()
	}()
	// A repository on a drive that does not answer must not keep the others
	// waiting. Clients hear of its worktrees when they are read.
	select {
	case <-read:
	case <-time.After(openWait):
		slog.Warn("some repositories take long to read; going on without them")
	}

	go m.checkLoop(checkInterval)
	return m, nil
}

// Close stops the Manager's background work.
func (m *Manager) Close() {
	m.stopOnce.Do(func() { close(m.stop) })
	m.mu.Lock()
	projects := slices.Clone(m.projects)
	m.mu.Unlock()
	for deadline := time.Now().Add(2 * time.Second); len(projects) > 0; {
		p := projects[0]
		if !p.refreshMu.TryLock() {
			// One that is being read from a drive that does not answer is
			// left to end with the process.
			if time.Now().After(deadline) {
				projects = projects[1:]
			}
			time.Sleep(10 * time.Millisecond)
			continue
		}
		p.removed = true
		m.syncWatches(p, nil)
		p.refreshMu.Unlock()
		projects = projects[1:]
	}
}

// OnWorktrees sets a function to call whenever the set of worktrees may have
// changed. fn must not call back into the Manager's changing methods.
func (m *Manager) OnWorktrees(fn func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onWorktrees = fn
}

func (m *Manager) worktreesChanged() {
	m.mu.Lock()
	fn := m.onWorktrees
	m.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// Subscribe calls fn for every project event until the returned function is
// called. fn must not block.
func (m *Manager) Subscribe(fn func(event string, data any)) (unsubscribe func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.nextSub
	m.nextSub++
	m.subs[id] = fn
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.subs, id)
	}
}

// deliver sends an event to every subscriber. The caller holds emitMu.
func (m *Manager) deliver(event string, data any) {
	m.mu.Lock()
	subs := make([]func(string, any), 0, len(m.subs))
	for _, fn := range m.subs {
		subs = append(subs, fn)
	}
	m.mu.Unlock()
	for _, fn := range subs {
		fn(event, data)
	}
}

// emitUpdated tells subscribers what p looks like now, unless it is no
// longer listed.
func (m *Manager) emitUpdated(p *project) {
	m.emitMu.Lock()
	defer m.emitMu.Unlock()

	m.mu.Lock()
	listed := slices.Contains(m.projects, p)
	info := m.infoLocked(p)
	m.mu.Unlock()
	if listed {
		m.deliver(protocol.EventProjectUpdated, protocol.ProjectResult{Project: info})
	}
}

// foreign tells a worktree that was made without Worky and that nobody has
// worked in here. A repository can have dozens, made by other tools. The caller
// holds m.mu.
func (p *project) foreign(wt protocol.Worktree) bool {
	return !wt.Main && p.titles[wt.Path] == (title{}) && filepath.Dir(wt.Path) != p.ownDir()
}

// ownDir is where Worky puts the worktrees it makes.
func (p *project) ownDir() string { return p.path + ".worktrees" }

// infoLocked returns a snapshot of p. The caller holds m.mu.
func (m *Manager) infoLocked(p *project) protocol.Project {
	worktrees := slices.Clone(p.worktrees)
	if worktrees == nil {
		worktrees = []protocol.Worktree{}
	}
	for i := range worktrees {
		worktrees[i].Title = p.titles[worktrees[i].Path].String()
		worktrees[i].Foreign = p.foreign(worktrees[i])
	}
	return protocol.Project{ID: p.id, Name: p.name, Path: p.path, Worktrees: worktrees}
}

// List returns every project, in the order they were added.
func (m *Manager) List() []protocol.Project {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]protocol.Project, len(m.projects))
	for i, p := range m.projects {
		out[i] = m.infoLocked(p)
	}
	return out
}

func (m *Manager) find(id string) (*project, *protocol.Error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.projects {
		if p.id == id {
			return p, nil
		}
	}
	return nil, protocol.Errorf(protocol.ErrNotFound, "no project %q", id)
}

// save writes the list of projects to disk. The caller holds m.mu.
func (m *Manager) saveLocked() *protocol.Error {
	var out storedFile
	for _, p := range m.projects {
		out.Projects = append(out.Projects, stored{ID: p.id, Name: p.name, Path: p.path, Titles: p.titles})
	}
	if err := statefile.Write(m.file, out); err != nil {
		slog.Error("saving projects", "err", err)
		return protocol.Errorf(protocol.ErrIO, "could not persist the project list: %v", err)
	}
	return nil
}

// soon returns what fn does, or false when that takes longer than a drive
// that answers would.
func soon(fn func() bool) bool {
	result := make(chan bool, 1)
	go func() { result <- fn() }()
	select {
	case ok := <-result:
		return ok
	case <-time.After(2 * time.Second):
		return false
	}
}

func sameFile(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	return err == nil && os.SameFile(ai, bi)
}

func absolute(path string) (string, *protocol.Error) {
	if !filepath.IsAbs(path) {
		return "", protocol.Errorf(protocol.ErrInvalidRequest, "path %q is not absolute", path)
	}
	return filepath.Clean(path), nil
}

// Add registers the repository that path is in.
func (m *Manager) Add(path string) (protocol.Project, *protocol.Error) {
	path, perr := absolute(path)
	if perr != nil {
		return protocol.Project{}, perr
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		return protocol.Project{}, protocol.Errorf(protocol.ErrNotFound, "%q is not a directory", path)
	}
	l, err := listWorktrees(path)
	if err != nil {
		return protocol.Project{}, protocolError(err)
	}
	if l.main == "" {
		return protocol.Project{}, protocol.Errorf(protocol.ErrGitFailed, "git listed no worktrees")
	}

	m.addMu.Lock()
	defer m.addMu.Unlock()

	m.mu.Lock()
	projects := slices.Clone(m.projects)
	m.mu.Unlock()
	var known *project
	for _, p := range projects {
		if p.path == l.main || soon(func() bool { return sameFile(p.path, l.main) }) {
			known = p
		}
	}
	if known != nil {
		m.refresh(known)
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.infoLocked(known), nil
	}

	p := &project{
		id:   newID(),
		name: strings.TrimSuffix(filepath.Base(l.main), ".git"),
		path: l.main,
	}
	if p.name == "" || p.name == string(filepath.Separator) {
		p.name = l.main
	}
	// Read before it is listed, so the added event already has the
	// worktrees.
	m.refresh(p)

	m.emitMu.Lock()
	m.mu.Lock()
	m.projects = append(m.projects, p)
	if failure := m.saveLocked(); failure != nil {
		m.projects = m.projects[:len(m.projects)-1]
		m.mu.Unlock()
		m.emitMu.Unlock()
		p.refreshMu.Lock()
		p.removed = true
		m.syncWatches(p, nil)
		p.refreshMu.Unlock()
		return protocol.Project{}, failure
	}
	info := m.infoLocked(p)
	m.mu.Unlock()
	m.deliver(protocol.EventProjectAdded, protocol.ProjectResult{Project: info})
	m.emitMu.Unlock()

	m.worktreesChanged()
	return info, nil
}

// Rename changes a project's name.
func (m *Manager) Rename(id, name string) *protocol.Error {
	if strings.TrimSpace(name) == "" {
		return protocol.Errorf(protocol.ErrInvalidRequest, "a project needs a name")
	}
	p, perr := m.find(id)
	if perr != nil {
		return perr
	}
	m.mu.Lock()
	changed := p.name != name
	if changed {
		previous := p.name
		p.name = name
		if failure := m.saveLocked(); failure != nil {
			p.name = previous
			m.mu.Unlock()
			return failure
		}
	}
	m.mu.Unlock()
	if changed {
		m.emitUpdated(p)
	}
	return nil
}

// RenameWorktree sets what a worktree is called. With an empty title, it goes
// by what the programs in it say they work on.
func (m *Manager) RenameWorktree(projectID, path, name string) *protocol.Error {
	p, perr := m.find(projectID)
	if perr != nil {
		return perr
	}
	wt, perr := m.FindWorktree(projectID, path)
	if perr != nil {
		return perr
	}
	m.setTitle(p, wt.Path, func(t *title) { t.Given, t.Used = strings.TrimSpace(name), true })
	return nil
}

// KeepWorktree has a worktree count as one that is worked in here.
func (m *Manager) KeepWorktree(projectID, path string) *protocol.Error {
	wt, perr := m.FindWorktree(projectID, path)
	if perr != nil {
		return perr
	}
	m.NoteUse(wt.Path)
	return nil
}

// NoteUse remembers that somebody works in the worktree at path, spelled as the
// worktree's entry has it.
func (m *Manager) NoteUse(path string) {
	if in := m.projectWith(path, (*project).foreign); in != nil {
		m.setTitle(in, path, func(t *title) { t.Used = true })
	}
}

// NoteTitle remembers what a program in the worktree at path, spelled as the
// worktree's entry has it, says it is working on.
func (m *Manager) NoteTitle(path, what string) {
	if in := m.projectWith(path, nil); in != nil {
		m.setTitle(in, path, func(t *title) { t.Noted = what })
	}
}

// projectWith returns the project whose worktree is at path, if that is one that
// counts.
func (m *Manager) projectWith(path string, counts func(*project, protocol.Worktree) bool) *project {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.projects {
		if slices.ContainsFunc(p.worktrees, func(wt protocol.Worktree) bool { return wt.Path == path && (counts == nil || counts(p, wt)) }) {
			return p
		}
	}
	return nil
}

func (m *Manager) setTitle(p *project, path string, change func(*title)) {
	m.mu.Lock()
	old := p.titles[path]
	next := old
	change(&next)
	if next != old {
		if p.titles == nil {
			p.titles = make(map[string]title)
		}
		p.titles[path] = next
		if next == (title{}) {
			delete(p.titles, path)
		}
		m.saveLocked()
	}
	m.mu.Unlock()
	if next.String() != old.String() || next.Used != old.Used {
		m.emitUpdated(p)
	}
}

// dropTitles forgets the titles of worktrees git no longer knows. One whose
// directory is missing may be on a drive that is not there at the moment. It
// reports whether there were any.
func dropTitles(titles map[string]title, known []string) bool {
	before := len(titles)
	maps.DeleteFunc(titles, func(path string, _ title) bool { return !slices.Contains(known, path) })
	return len(titles) != before
}

// Remove forgets a project. Nothing on disk changes.
func (m *Manager) Remove(id string) *protocol.Error {
	m.mu.Lock()
	var p *project
	for i, other := range m.projects {
		if other.id == id {
			p = other
			m.projects = slices.Delete(m.projects, i, i+1)
			if failure := m.saveLocked(); failure != nil {
				m.projects = slices.Insert(m.projects, i, p)
				m.mu.Unlock()
				return failure
			}
			break
		}
	}
	m.mu.Unlock()
	if p == nil {
		return protocol.Errorf(protocol.ErrNotFound, "no project %q", id)
	}

	forget := func() {
		p.removed = true
		m.syncWatches(p, nil)
		p.refreshMu.Unlock()
	}
	if p.refreshMu.TryLock() {
		forget()
	} else {
		// It is being read, perhaps from a drive that does not answer, which
		// can be why it is removed.
		go func() {
			p.refreshMu.Lock()
			forget()
		}()
	}

	m.emitMu.Lock()
	m.deliver(protocol.EventProjectRemoved, protocol.ProjectIDParams{ProjectID: id})
	m.emitMu.Unlock()

	m.worktreesChanged()
	return nil
}

// refresh reads p's worktrees again and tells subscribers if they changed.
func (m *Manager) refresh(p *project) {
	p.refreshMu.Lock()
	defer p.refreshMu.Unlock()
	// What changes from here on is for the next reading.
	p.queued.Store(false)
	if p.removed {
		return
	}

	started := time.Since(begun)
	p.refreshed.Store(int64(started))
	defer func() { p.took.Store(int64(time.Since(begun) - started)) }()

	var l listing
	var err error
	for attempt := 0; ; attempt++ {
		if l, err = listWorktrees(p.path); err != nil {
			slog.Warn("reading worktrees", "project", p.path, "err", err)
			break
		}
		if p.common == "" {
			p.common, _ = commonDir(p.path)
		}
		// What changed in a directory before it was watched was not
		// reported, so a listing only counts once everything it shows was
		// being watched when it was made.
		if added := m.syncWatches(p, gitDirs(p.common)); !added || attempt == 2 {
			break
		}
	}
	p.readable = err == nil
	if err != nil && !isGone(err) && p.read {
		return // git gave no answer, which says nothing about the worktrees
	}
	p.read = true
	roots := make([]root, 0, len(l.worktrees))
	for _, wt := range l.worktrees {
		if info, err := os.Stat(wt.Path); err == nil {
			roots = append(roots, root{path: wt.Path, info: info})
		}
	}
	var missing []string
	for _, path := range l.known {
		if !slices.ContainsFunc(l.worktrees, func(wt protocol.Worktree) bool { return wt.Path == path }) {
			missing = append(missing, path)
		}
	}

	m.mu.Lock()
	changed := !slices.EqualFunc(p.worktrees, l.worktrees, func(a, b protocol.Worktree) bool {
		return a.Path == b.Path && a.Main == b.Main &&
			(a.Branch == nil) == (b.Branch == nil) && (a.Branch == nil || *a.Branch == *b.Branch)
	})
	p.worktrees, p.roots = l.worktrees, roots
	if p.readable {
		p.placed, p.missing = roots, missing
	}
	if p.readable && dropTitles(p.titles, l.known) {
		m.saveLocked()
	}
	m.mu.Unlock()

	if changed {
		m.emitUpdated(p)
		m.worktreesChanged()
	}
}

// refreshSoon reads p's worktrees again in the background. Calls that come
// while one is waiting to start are folded into it. It waits out refreshGap, or
// longer after a reading that took long, so a burst of changes does not run git
// over and over.
func (m *Manager) refreshSoon(p *project) {
	if p.queued.CompareAndSwap(false, true) {
		go func() {
			took := time.Duration(p.took.Load())
			rest := min(max(refreshGap, 5*took), longestGap)
			if wait := time.Duration(p.refreshed.Load()) + rest - time.Since(begun); wait > 0 {
				time.Sleep(wait)
			}
			guard.Do("reading worktrees", func() { m.refresh(p) })
		}()
	}
}

// checkLoop reads a repository again when the directory of one of its
// worktrees is gone, and now and then when it could not be read at all, as
// with one on a drive that was not there yet when the daemon started.
func (m *Manager) checkLoop(every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for tick := 1; ; tick++ {
		select {
		case <-m.stop:
			return
		case <-ticker.C:
		}
		m.mu.Lock()
		projects := slices.Clone(m.projects)
		roots := make([][]root, len(projects))
		missing := make([][]string, len(projects))
		for i, p := range projects {
			roots[i], missing[i] = p.roots, p.missing
		}
		m.mu.Unlock()

		for i, p := range projects {
			// Each on its own, so that one on a drive that does not answer
			// holds up no other.
			if p.checking.CompareAndSwap(false, true) {
				go func() {
					defer p.checking.Store(false)
					guard.Do("reading worktrees", func() { m.check(p, roots[i], missing[i], tick%retryEvery == 0) })
				}()
			}
		}
	}
}

// check has a repository read again if one of roots, its worktrees, is gone, if
// one of missing is back, as with a drive that was put in again, or if it
// could not be read and retry is set. That waits its turn: while git gives no
// answer, a worktree that is gone stays in the list and is found gone each time.
func (m *Manager) check(p *project, roots []root, missing []string, retry bool) {
	p.refreshMu.Lock()
	stale := !p.readable && retry
	p.refreshMu.Unlock()
	for _, r := range roots {
		if info, err := os.Stat(r.path); err != nil || !os.SameFile(info, r.info) {
			stale = true
		}
	}
	for _, path := range missing {
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			stale = true
		}
	}
	if stale {
		m.refreshSoon(p)
	}
}

// gitDirs returns the directories whose entries say which worktrees a
// repository has and what each has checked out, with the entries that matter
// in each. A nil list of entries means all of them. common is the
// repository's own directory.
func gitDirs(common string) map[string][]string {
	if common == "" {
		return nil
	}
	dirs := map[string][]string{common: {"HEAD", "worktrees"}}
	linked := filepath.Join(common, "worktrees")
	entries, err := os.ReadDir(linked)
	if err != nil {
		return dirs
	}
	dirs[linked] = nil
	for _, entry := range entries {
		if entry.IsDir() {
			dirs[filepath.Join(linked, entry.Name())] = []string{"HEAD", "gitdir"}
		}
	}
	return dirs
}

// syncWatches makes the directories watched for p exactly dirs, and reports
// whether it began to watch any. The caller holds p.refreshMu.
func (m *Manager) syncWatches(p *project, dirs map[string][]string) (added bool) {
	if m.watcher == nil {
		return false
	}
	for dir, x := range p.watches {
		if _, ok := dirs[dir]; !ok {
			x.Stop()
			delete(p.watches, dir)
		}
	}
	// On Windows an open directory keeps every directory above it from
	// being renamed. Watching through the main worktree leaves that one
	// free to be renamed, where opening .git inside it would not.
	root := p.path
	if rel, err := filepath.Rel(p.path, p.common); err != nil || strings.HasPrefix(rel, "..") {
		root = p.common
	}
	books := filepath.Join(p.common, "worktrees")
	for dir, names := range dirs {
		if _, ok := p.watches[dir]; ok {
			continue
		}
		var x *watch.Watch
		x, err := m.watcher.Add(dir, root, func(c watch.Change) {
			matters := c.Names == nil || names == nil
			for _, name := range c.Names {
				matters = matters || slices.Contains(names, name)
			}
			if dir == books && len(c.Names) > 0 && !c.Ended {
				matters = p.booksChanged(books, c.Names)
			}
			// A watch that ended is replaced by the refresh.
			if c.Ended {
				p.refreshMu.Lock()
				if p.watches[dir] == x {
					delete(p.watches, dir)
				}
				p.refreshMu.Unlock()
				matters = true
			}
			if matters {
				m.refreshSoon(p)
			}
		})
		if err != nil {
			continue
		}
		if p.watches == nil {
			p.watches = make(map[string]*watch.Watch)
		}
		p.watches[dir] = x
		added = true
	}
	// Only those that are watched: for another one the books are all there is.
	linked := make(map[string]bool)
	for dir := range p.watches {
		if filepath.Dir(dir) == books {
			linked[filepath.Base(dir)] = true
		}
	}
	p.linked.Store(&linked)
	return added
}

// booksChanged reports whether any of these entries of git's books on the
// worktrees is new or gone. Windows also reports one when something in it has
// changed, such as the index, which every command of git's in that worktree can
// do. What matters of that is watched by itself.
func (p *project) booksChanged(books string, names []string) bool {
	linked := p.linked.Load()
	for _, name := range names {
		if linked == nil || !(*linked)[name] {
			return true
		}
		if _, err := os.Lstat(filepath.Join(books, name)); err != nil {
			return true
		}
	}
	return false
}

// WorktreeOf returns the path of the worktree that path is in, spelled as the
// worktree's entry has it, or "" when it is in none. The innermost one wins
// when worktrees are nested.
func (m *Manager) WorktreeOf(path string) string {
	m.mu.Lock()
	var roots []root
	for _, p := range m.projects {
		roots = append(roots, p.roots...)
	}
	m.mu.Unlock()
	if i := innermost(roots, path); i >= 0 {
		return roots[i].path
	}
	return ""
}

// ProjectOf returns the ID of the project with the worktree that path is in, or
// "" when it is in none. While a repository cannot be read, its worktrees are
// taken to be where they were.
func (m *Manager) ProjectOf(path string) string {
	m.mu.Lock()
	var roots []root
	var ids []string
	unread := make(map[string]string)
	for _, p := range m.projects {
		if p.placed == nil {
			unread[p.path] = p.id
		}
		for _, r := range p.placed {
			roots, ids = append(roots, r), append(ids, p.id)
		}
	}
	m.mu.Unlock()
	if i := innermost(roots, path); i >= 0 {
		return ids[i]
	}
	// These are told by their names alone: one may be on a drive that does not
	// answer.
	for dir := filepath.Clean(path); len(unread) > 0; dir = filepath.Dir(dir) {
		if id, ok := unread[dir]; ok {
			return id
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	return ""
}

// Has reports whether there is a project with an ID.
func (m *Manager) Has(id string) bool {
	_, perr := m.find(id)
	return perr == nil
}

// innermost returns which of the roots path is in, or -1.
func innermost(roots []root, path string) int {
	if len(roots) == 0 {
		return -1
	}
	// Compared as files rather than as text: case, links and short names
	// give one directory many spellings.
	for dir := filepath.Clean(path); ; {
		if info, err := os.Stat(dir); err == nil {
			for i, r := range roots {
				if os.SameFile(info, r.info) {
					return i
				}
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return -1
		}
		dir = parent
	}
}

// Within reports whether path is dir or something below it.
func Within(dir, path string) bool {
	want, err := os.Stat(dir)
	if err != nil {
		return false
	}
	for path = filepath.Clean(path); ; path = filepath.Dir(path) {
		if info, err := os.Stat(path); err == nil && os.SameFile(info, want) {
			return true
		}
		if path == filepath.Dir(path) {
			return false
		}
	}
}

// CreateWorktree adds a worktree with a branch checked out.
func (m *Manager) CreateWorktree(params protocol.WorktreeCreateParams) (protocol.Worktree, *protocol.Error) {
	fail := func(perr *protocol.Error) (protocol.Worktree, *protocol.Error) {
		return protocol.Worktree{}, perr
	}
	p, perr := m.find(params.ProjectID)
	if perr != nil {
		return fail(perr)
	}
	branch, base := params.Branch, params.Base
	// A leading dash would be read as an option.
	if branch == "" || strings.HasPrefix(branch, "-") || !succeeds(p.path, "check-ref-format", "--branch", branch) {
		return fail(protocol.Errorf(protocol.ErrInvalidRequest, "%q is not a valid branch name", branch))
	}
	if strings.HasPrefix(base, "-") {
		return fail(protocol.Errorf(protocol.ErrInvalidRequest, "%q does not name a commit", base))
	}

	if other := inOtherCase(p.path, branch); other != "" {
		return fail(protocol.Errorf(protocol.ErrAlreadyExists, "there is a branch %q, and this system does not tell upper from lower case", other))
	}

	var target string
	if params.Path != "" {
		if target, perr = absolute(params.Path); perr != nil {
			return fail(perr)
		}
		if !free(target) {
			return fail(protocol.Errorf(protocol.ErrAlreadyExists, "%q is taken", target))
		}
	} else {
		// Two branches can come out as the same directory name, a/b and a-b
		// for one. The later one gets a number.
		name := dirName(branch)
		target = filepath.Join(p.ownDir(), name)
		for n := 2; !free(target); n++ {
			if n > 100 {
				return fail(protocol.Errorf(protocol.ErrAlreadyExists, "%q is taken", target))
			}
			target = filepath.Join(p.ownDir(), name+"-"+strconv.Itoa(n))
		}
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o777); err != nil {
		return fail(protocol.Errorf(protocol.ErrIO, "%v", err))
	}
	// A worktree whose directory was deleted by hand is still on git's
	// books, and git will not put the branch or the directory to use again
	// until it is struck off. Only the one in the way goes: another that is
	// missing may be on a drive that is not there at the moment. Without
	// --force, so that one which is back by now keeps its changes.
	for _, gone := range registeredButGone(p.path, target, branch) {
		if _, err := git(queryLimit, p.path, "worktree", "remove", "--", gone); err != nil {
			slog.Warn("striking a worktree off", "project", p.path, "worktree", gone, "err", err)
		}
	}

	args := []string{"worktree", "add"}
	switch {
	case succeeds(p.path, "show-ref", "--verify", "--quiet", "refs/heads/"+branch):
		args = append(args, target, branch)
	case base != "":
		// A new branch does not follow the one it starts from, unless that is
		// itself on a remote.
		track := "--no-track"
		if remote, name, ok := strings.Cut(base, "/"); ok && name == branch && remote != "" && succeeds(p.path, "show-ref", "--verify", "--quiet", "refs/remotes/"+base) {
			track = "--track"
		}
		args = append(args, track, "-b", branch, target, base)
	default:
		if remote := remoteBranch(p.path, branch); remote != "" {
			args = append(args, "--track", "-b", branch, target, remote)
		} else {
			args = append(args, "-b", branch, target)
		}
	}
	_, err := git(changeLimit, p.path, args...)
	if i := slices.Index(args, "--track"); err != nil && i > 0 && strings.Contains(err.Error(), "cannot set up tracking information") {
		// A clone of one branch cannot follow another one. git has said so before
		// it made anything.
		args[i] = "--no-track"
		_, err = git(changeLimit, p.path, args...)
	}
	if err != nil && !made(p.path, target, branch, err) {
		if params.Path == "" {
			_ = os.Remove(filepath.Dir(target)) // only goes if it is empty
		}
		return fail(protocolError(err))
	}

	m.refresh(p)
	if wt, ok := m.worktreeAt(p, target); ok {
		// Left over from one whose directory was deleted by hand.
		m.setTitle(p, wt.Path, func(t *title) { *t = title{Used: params.Path != ""} })
		return wt, nil
	}
	return protocol.Worktree{Path: target, Branch: &branch}, nil
}

// worktreeAt returns p's worktree at path.
func (m *Manager) worktreeAt(p *project, path string) (protocol.Worktree, bool) {
	m.mu.Lock()
	worktrees := slices.Clone(p.worktrees)
	m.mu.Unlock()
	for _, wt := range worktrees {
		if wt.Path == path || sameFile(wt.Path, path) {
			return wt, true
		}
	}
	return protocol.Worktree{}, false
}

// free reports whether a worktree can be put at path: nothing is there, or
// an empty directory.
func free(path string) bool {
	info, err := os.Lstat(path)
	if err != nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	if !info.IsDir() {
		return false
	}
	entries, err := os.ReadDir(path)
	return err == nil && len(entries) == 0
}

// registeredButGone returns the worktrees git still lists at target, or with
// branch checked out, whose directory no longer exists.
func registeredButGone(repo, target, branch string) (gone []string) {
	out, err := git(queryLimit, repo, "worktree", "list", "--porcelain")
	if err != nil {
		return nil
	}
	all := parseWorktrees(out, func(string) bool { return true })
	for _, wt := range all.worktrees {
		if _, err := os.Stat(wt.Path); !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		same := wt.Path == target || (runtime.GOOS == "windows" && strings.EqualFold(wt.Path, target))
		if same || (wt.Branch != nil && *wt.Branch == branch) {
			gone = append(gone, wt.Path)
		}
	}
	return gone
}

// inOtherCase returns a branch whose name, or a folder in its name, differs from
// another only in upper and lower case, or "". Where the system does not tell
// names of files apart by that, both would be the same file to git, and one take
// the commits of the other. Of two in one folder, such as feat/a and Feat/b, one
// loses its commits when git packs its branches.
func inOtherCase(repo, branch string) string {
	if runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		return ""
	}
	out, err := git(queryLimit, repo, "for-each-ref", "--format=%(refname)", "refs/heads")
	if err != nil {
		return ""
	}
	other := ""
	for ref := range strings.Lines(out) {
		name := strings.TrimPrefix(strings.TrimSpace(ref), "refs/heads/")
		if name == branch {
			return ""
		}
		if other == "" && sameButForCase(name, branch) {
			other = name
		}
	}
	return other
}

// sameButForCase reports whether the first part that differs in two names of
// branches differs in case alone.
func sameButForCase(a, b string) bool {
	left, right := strings.Split(a, "/"), strings.Split(b, "/")
	for i := range min(len(left), len(right)) {
		if left[i] != right[i] {
			return strings.EqualFold(left[i], right[i])
		}
	}
	return false
}

// remoteBranch returns the one remote branch called branch, such as
// origin/fix, or "" when there is none or more than one.
func remoteBranch(repo, branch string) string {
	out, err := git(queryLimit, repo, "for-each-ref", "--format=%(refname)", "refs/remotes/*/"+branch)
	if err != nil {
		return ""
	}
	refs := strings.Fields(out)
	if len(refs) != 1 {
		return ""
	}
	return strings.TrimPrefix(refs[0], "refs/remotes/")
}

// FindWorktree returns the entry of a project's worktree at path.
func (m *Manager) FindWorktree(projectID, path string) (protocol.Worktree, *protocol.Error) {
	p, perr := m.find(projectID)
	if perr != nil {
		return protocol.Worktree{}, perr
	}
	path, perr = absolute(path)
	if perr != nil {
		return protocol.Worktree{}, perr
	}
	if wt, ok := m.worktreeAt(p, path); ok {
		return wt, nil
	}
	return protocol.Worktree{}, protocol.Errorf(protocol.ErrNotFound, "project has no worktree at %q", path)
}

func newID() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err) // the system's random source is broken
	}
	return "p_" + hex.EncodeToString(b[:])
}
