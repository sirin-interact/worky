package project

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

const (
	// How long git may take to answer a question.
	queryLimit = 15 * time.Second
	// How long git may take to change something: the index, a branch or a
	// worktree. Large files take their time, and so do hooks. Stopping git
	// half way is a last resort.
	changeLimit = 15 * time.Minute
)

// How long to wait, after git is done, for what it started. Tests lower it.
var waitDelay = 5 * time.Second

// Variables that would point git at another repository than the one asked
// about.
var gitLocation = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_PREFIX"}

// gitError is a failed git command.
type gitError struct {
	stderr string
	err    error
}

func (e *gitError) Error() string {
	if e.stderr != "" {
		return e.stderr
	}
	return e.err.Error()
}

func (e *gitError) Unwrap() error { return e.err }

// protocolError turns a git failure into what a client is told.
func protocolError(err error) *protocol.Error {
	var ge *gitError
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return protocol.Errorf(protocol.ErrGitFailed, "git is not installed on this machine")
	case errors.Is(err, fs.ErrNotExist): // the directory to run it in
		return protocol.Errorf(protocol.ErrNotFound, "%v", err)
	case errors.As(err, &ge) && (strings.Contains(ge.stderr, "not a git repository") || strings.Contains(ge.stderr, "gitfile does not point to a valid repository")):
		return protocol.Errorf(protocol.ErrNotARepository, "not in a git repository")
	}
	return protocol.Errorf(protocol.ErrGitFailed, "%v", err)
}

// isGone reports whether an error says that there is no repository, rather than
// that git gave no answer.
func isGone(err error) bool {
	perr := protocolError(err)
	return perr.Code == protocol.ErrNotFound || perr.Code == protocol.ErrNotARepository
}

// isInterrupted reports whether git was stopped half way.
func isInterrupted(err error) bool {
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)
}

func gitEnv() []string {
	env := make([]string, 0, len(os.Environ())+3)
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		skip := false
		for _, location := range gitLocation {
			skip = skip || strings.EqualFold(name, location)
		}
		if !skip {
			env = append(env, entry)
		}
	}
	// No prompts, no background index refresh, and messages this package can
	// recognise.
	return append(env, "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C")
}

// capped keeps the first max bytes written to it, and calls full when there
// are more.
type capped struct {
	// Not embedded: its ReadFrom would be used in place of Write.
	buf  bytes.Buffer
	max  int
	over bool
	full func()
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - c.buf.Len(); c.max > 0 && len(p) > room {
		c.buf.Write(p[:room])
		c.over = true
		c.full()
		return len(p), nil
	}
	return c.buf.Write(p)
}

// git runs git in dir and returns what it printed.
func git(limit time.Duration, dir string, args ...string) (string, error) {
	return gitContext(context.Background(), limit, dir, args...)
}

func gitContext(parent context.Context, limit time.Duration, dir string, args ...string) (string, error) {
	out, _, err := gitRun{limit: limit}.runContext(parent, dir, args...)
	return out, err
}

// gitRun says how to run git.
type gitRun struct {
	limit time.Duration
	// max is how much of the output is wanted, in bytes. 0 is all of it.
	max int
	// env is added to git's environment.
	env []string
}

// run runs git in dir and returns what it printed. git is stopped when that
// is more than r.max, and cut is then true.
func (r gitRun) run(dir string, args ...string) (out string, cut bool, err error) {
	return r.runContext(context.Background(), dir, args...)
}

func (r gitRun) runContext(parent context.Context, dir string, args ...string) (out string, cut bool, err error) {
	ctx, cancel := context.WithTimeout(parent, r.limit)
	defer cancel()

	cmd := gitCommand(ctx, dir, args...)
	cmd.Env = append(cmd.Env, r.env...)
	stdout := capped{max: r.max, full: cancel}
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = runGit(cmd)
	if stdout.over {
		return stdout.buf.String(), true, nil
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		// git itself succeeded, and only what it left running did not end.
		err = nil
	}
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		} else if _, missing := os.Stat(dir); errors.Is(missing, fs.ErrNotExist) {
			err = missing // each system words the failure differently
		}
		// Some commands print and then fail, a comparison that found a
		// difference among them.
		return stdout.buf.String(), false, &gitError{stderr: strings.TrimSpace(stderr.String()), err: err}
	}
	return stdout.buf.String(), false, nil
}

// gitCommand returns a git command that runs in dir and ends with ctx.
func gitCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	// git goes to the directory itself. When the drive it is on does not
	// answer, that is git's to wait for, and the limit ends it. With cmd.Dir
	// it would be this process, and on Linux nothing else would run meanwhile.
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = gitEnv()
	cmd.SysProcAttr = sysProcAttr()
	// Without this, the wait goes on for as long as anything git started
	// keeps the output open: a hook's background process, or the real git
	// behind a launcher that was killed in its place.
	cmd.WaitDelay = waitDelay
	letFinish(cmd)
	return cmd
}

// succeeds reports whether a git command exits with status 0.
func succeeds(dir string, args ...string) bool {
	_, err := git(queryLimit, dir, args...)
	return err == nil
}

// listing is what git says about a repository's worktrees.
type listing struct {
	// main is the main worktree, or the repository itself when it is bare.
	main      string
	worktrees []protocol.Worktree
	// known has the paths of all worktrees, also of those whose directory
	// is missing.
	known []string
	// locked has those that git keeps from being removed, with the reason.
	locked map[string]string
}

// listWorktrees asks git for the worktrees of the repository dir is in.
// Worktrees whose directory is missing are left out.
func listWorktrees(dir string) (listing, error) {
	out, err := git(queryLimit, dir, "worktree", "list", "--porcelain")
	if err != nil {
		return listing{}, err
	}
	l := parseWorktrees(out, func(path string) bool {
		info, err := os.Stat(path)
		return err == nil && info.IsDir()
	})
	if len(l.worktrees) > 0 && l.worktrees[0].Main {
		if actual := mainWorktree(dir, l.main); actual != "" {
			l.main, l.worktrees[0].Path = actual, actual
			if len(l.known) > 0 {
				l.known[0] = actual
			}
		}
	}
	return l, nil
}

// mainWorktree returns where the main worktree is when it is not at listed,
// and "" when it is there. git takes it to be what the repository's own
// directory is in. A submodule keeps that directory in the repository it
// belongs to, and one made with --separate-git-dir keeps it anywhere, and
// then git lists the directory itself. dir is where git was asked.
func mainWorktree(dir, listed string) string {
	if _, err := os.Lstat(filepath.Join(listed, ".git")); !errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	if info, err := os.Stat(filepath.Join(listed, "HEAD")); err != nil || info.IsDir() {
		return "" // not there at the moment, which is something else
	}
	actual := ""
	if out, err := git(queryLimit, listed, "config", "--get", "core.worktree"); err == nil && strings.TrimSpace(out) != "" {
		// A submodule says where it is checked out.
		if actual = filepath.FromSlash(strings.TrimSpace(out)); !filepath.IsAbs(actual) {
			actual = filepath.Join(listed, actual)
		}
	} else if out, err := git(queryLimit, dir, "rev-parse", "--path-format=absolute", "--git-dir", "--git-common-dir", "--show-toplevel"); err == nil {
		// Otherwise only the worktree knows, and dir may be in a linked one.
		if lines := strings.Split(strings.ReplaceAll(strings.TrimSpace(out), "\r\n", "\n"), "\n"); len(lines) == 3 && lines[0] == lines[1] {
			actual = filepath.FromSlash(lines[2])
		}
	}
	if actual == "" {
		return ""
	}
	actual = filepath.Clean(actual)
	if _, err := os.Lstat(filepath.Join(actual, ".git")); err != nil {
		return ""
	}
	return actual
}

// parseWorktrees reads the output of git worktree list --porcelain: one
// block of lines per worktree, the main one first, with a blank line between
// blocks.
func parseWorktrees(out string, exists func(path string) bool) listing {
	l := listing{locked: make(map[string]string)}
	first := true
	for block := range strings.SplitSeq(strings.ReplaceAll(out, "\r\n", "\n"), "\n\n") {
		var wt protocol.Worktree
		bare := false
		for line := range strings.SplitSeq(block, "\n") {
			name, value, _ := strings.Cut(line, " ")
			switch name {
			case "worktree":
				wt.Path = filepath.Clean(filepath.FromSlash(value))
			case "branch":
				branch := strings.TrimPrefix(value, "refs/heads/")
				wt.Branch = &branch
			case "bare":
				bare = true
			case "locked":
				l.locked[wt.Path] = value
			}
		}
		if wt.Path == "" {
			continue
		}
		if first {
			l.main, wt.Main = wt.Path, !bare
			first = false
		}
		if !bare {
			l.known = append(l.known, wt.Path)
		}
		if !bare && exists(wt.Path) {
			l.worktrees = append(l.worktrees, wt)
		}
	}
	return l
}

// commonDir returns the directory that holds a repository's own files, which
// is .git in the main worktree unless the repository is bare.
func commonDir(repo string) (string, error) {
	out, err := git(queryLimit, repo, "rev-parse", "--git-common-dir")
	if err != nil {
		return "", err
	}
	dir := filepath.FromSlash(strings.TrimSpace(out))
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(repo, dir)
	}
	return filepath.Clean(dir), nil
}

// dirName turns a branch name into a name for a directory.
func dirName(branch string) string {
	var b strings.Builder
	for _, r := range branch {
		if r <= ' ' || strings.ContainsRune(`/\:*?"<>|`, r) {
			b.WriteByte('-')
		} else {
			b.WriteRune(r)
		}
	}
	if name := strings.Trim(b.String(), "-."); name != "" {
		return name
	}
	return "worktree"
}
