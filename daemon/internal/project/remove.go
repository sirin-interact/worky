package project

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// How long git may take to say whether a worktree has changes. It looks at
// every file.
const statusLimit = time.Minute

// RemoveWorktree deletes a worktree's directory and git's record of it. The
// branch stays.
//
// The directory is not left to git, which on Windows goes through junctions and
// empties what they lead to: a node_modules that was linked to the one of the
// main worktree. It also deletes worktrees that are inside, without a word.
func (m *Manager) RemoveWorktree(params protocol.WorktreeRemoveParams) *protocol.Error {
	p, perr := m.find(params.ProjectID)
	if perr != nil {
		return perr
	}
	wt, perr := m.FindWorktree(params.ProjectID, params.Path)
	if perr != nil {
		return perr
	}
	if wt.Main {
		return protocol.Errorf(protocol.ErrInvalidRequest, "the main worktree cannot be removed")
	}
	if perr := m.removable(p, wt.Path, params.Force); perr != nil {
		if perr.Code == protocol.ErrNotFound {
			m.refresh(p) // somebody else was first
		}
		return perr
	}

	err := deleteTree(wt.Path)
	if err == nil {
		err = strikeOff(p.path, wt.Path)
	}
	m.refresh(p)
	if err != nil {
		return protocolError(err)
	}
	if parent := filepath.Dir(wt.Path); parent == p.path+".worktrees" {
		_ = os.Remove(parent) // only goes if that was the last one in it
	}
	return nil
}

// removable looks for what would be lost with the worktree at path. With force
// it only has to be one that can go at all. It goes by what git says now: the
// list this has can be older.
func (m *Manager) removable(p *project, path string, force bool) *protocol.Error {
	l, err := listWorktrees(p.path)
	if err != nil {
		return protocolError(err)
	}
	if !slices.Contains(l.known, path) {
		return protocol.Errorf(protocol.ErrNotFound, "git has no worktree at %q any more", path)
	}
	// One that git was stopped from making is locked as well. Nobody else is
	// going to unlock it.
	if why, locked := l.locked[path]; locked && why != "initializing" {
		return protocol.Errorf(protocol.ErrGitFailed, "the worktree is locked: see git worktree unlock")
	}
	if other := m.inside(p, path, append(l.known, l.main)); other != "" {
		return protocol.Errorf(protocol.ErrInUse, "another worktree is inside this one: %s", other)
	}
	const changed = "the worktree contains modified or untracked files"
	dotGit, err := os.Lstat(filepath.Join(path, ".git"))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// Removing it was begun before, or somebody else did. git would take a
		// repository around it for the one that is meant.
		if entries, err := os.ReadDir(path); err == nil && len(entries) > 0 && !force {
			return protocol.Errorf(protocol.ErrGitFailed, changed)
		}
		return nil
	case err != nil:
		return protocol.Errorf(protocol.ErrIO, "%v", err)
	}
	// Where a worktree was deleted by hand, another repository can have come to
	// stand. That one is not to be deleted, whatever is in it.
	common, err := commonDir(path)
	if err != nil && !force {
		if isGone(err) {
			// Its .git leads nowhere, and nobody can say what has changed.
			return protocol.Errorf(protocol.ErrGitFailed, changed)
		}
		return protocolError(err)
	}
	if own, ownErr := commonDir(p.path); ownErr != nil {
		return protocolError(ownErr)
	} else if dotGit.IsDir() || err == nil && !sameFile(common, own) {
		return protocol.Errorf(protocol.ErrGitFailed, "another repository is in the place of the worktree")
	}
	if force {
		return nil
	}
	out, err := git(changeLimit, path, "status", "--porcelain", "--untracked-files=normal", "--ignore-submodules=none")
	if err != nil {
		return protocolError(err)
	}
	if strings.TrimSpace(out) != "" {
		return protocol.Errorf(protocol.ErrGitFailed, changed)
	}
	if only, err := submoduleHasMore(path); err != nil {
		return protocolError(err)
	} else if only {
		return protocol.Errorf(protocol.ErrGitFailed, "a submodule in the worktree has commits that were not pushed")
	}
	if slices.ContainsFunc(l.worktrees, func(wt protocol.Worktree) bool { return wt.Path == path && wt.Branch != nil }) {
		return nil
	}
	head, err := git(queryLimit, path, "rev-parse", "--verify", "--quiet", "HEAD")
	if isInterrupted(err) {
		return protocolError(err)
	}
	if err != nil {
		return nil // there is no commit
	}
	refs, err := git(statusLimit, p.path, "for-each-ref", "--count=1", "--format=%(refname)", "--contains", strings.TrimSpace(head))
	if err != nil {
		return protocolError(err)
	}
	if strings.TrimSpace(refs) == "" {
		return protocol.Errorf(protocol.ErrGitFailed, "the worktree has commits that are on no branch")
	}
	return nil
}

// inside returns a worktree below dir, of p or of another project, or "". known
// are those of p.
func (m *Manager) inside(p *project, dir string, known []string) string {
	m.mu.Lock()
	for _, q := range m.projects {
		if q == p {
			continue
		}
		for _, r := range q.placed {
			// By their names first: one may be on a drive that does not answer.
			if rel, err := filepath.Rel(dir, r.path); err == nil && filepath.IsLocal(rel) {
				known = append(known, r.path)
			}
		}
	}
	m.mu.Unlock()
	for _, other := range known {
		if other == dir || !Within(dir, other) {
			continue
		}
		// Some may be there by the books alone.
		if _, err := os.Lstat(other); !errors.Is(err, fs.ErrNotExist) {
			return other
		}
	}
	return ""
}

// submoduleHasMore reports whether a submodule in a worktree has commits that no
// remote of it is known to have. git keeps the repository of a submodule with the
// worktree, so they would go with it.
func submoduleHasMore(worktree string) (bool, error) {
	modules, err := git(queryLimit, worktree, "rev-parse", "--path-format=absolute", "--git-path", "modules")
	if err != nil {
		return false, err
	}
	dir := strings.TrimSpace(modules)
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	// All that are there, as one that was taken out of the worktree again still
	// has its own. What is only stashed counts, and what a tag leads to came with it.
	more := false
	err = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || more || !entry.IsDir() {
			return err
		}
		if _, err := os.Stat(filepath.Join(path, "HEAD")); err != nil {
			return nil
		}
		if _, err := os.Stat(filepath.Join(path, "objects")); err != nil {
			return nil
		}
		out, err := git(statusLimit, path, "--git-dir=.", "rev-list", "--max-count=1", "--exclude=refs/tags/*", "--all", "--not", "--remotes")
		if err != nil {
			return err
		}
		more = strings.TrimSpace(out) != ""
		return nil
	})
	return more, err
}

// deleteTree deletes what is in a worktree's directory, all but .git. So a
// worktree of which not all could be deleted is one still, and can be removed
// again. A link in it goes, and what it leads to stays.
func deleteTree(dir string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() == ".git" {
			continue
		}
		if err := deleteAll(filepath.Join(dir, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

// strikeOff deletes what is left of a worktree and takes it off git's books.
func strikeOff(repo, dir string) error {
	forget := func() error {
		// Twice, for one that is locked because git was stopped while it made it.
		_, err := git(statusLimit, repo, "worktree", "remove", "--force", "--force", "--", dir)
		return err
	}
	if forget() == nil {
		return nil
	}
	// git leaves one alone whose .git is gone or broken. And on Windows a
	// directory stays while a program is in it. That is empty by now, and git has
	// struck it off all the same.
	left := deleteAll(dir)
	l, err := listWorktrees(repo)
	switch {
	case err != nil:
		return err
	case !slices.Contains(l.known, dir):
		if left != nil {
			slog.Warn("a worktree is gone, and its directory stays", "err", left)
		}
		return nil
	case left != nil:
		return left
	}
	return forget()
}

// deleteAll is os.RemoveAll for files that a program may have open for a moment.
func deleteAll(path string) (err error) {
	for wait := 20 * time.Millisecond; ; wait *= 2 {
		if err = os.RemoveAll(path); err == nil || wait > time.Second {
			return err
		}
		time.Sleep(wait)
	}
}

// made reports whether git has made a worktree although it says that it failed.
// It does so when a hook fails that runs after everything is done. When it fails
// before that, it takes the worktree back itself. branch is the one that was asked
// for, or "": another one at the same time can have been given the same place.
func made(repo, target, branch string, err error) bool {
	if isInterrupted(err) {
		return false
	}
	l, listing := listWorktrees(repo)
	if listing != nil {
		return false
	}
	for _, wt := range l.worktrees {
		if at := wt.Branch; (at == nil && branch == "" || at != nil && *at == branch) && sameFile(wt.Path, target) {
			slog.Warn("a hook failed after a worktree was made", "worktree", target, "err", err)
			return true
		}
	}
	return false
}
