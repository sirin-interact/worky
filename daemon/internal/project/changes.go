package project

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/fnv"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

const (
	// How long git may talk to a remote.
	remoteLimit = 10 * time.Minute

	maxPatch    = protocol.MaxFileChunk
	maxBranches = 1000
)

// local checks a file's name that is to be taken below a worktree's root.
func local(file string) *protocol.Error {
	if !filepath.IsLocal(filepath.FromSlash(file)) {
		return protocol.Errorf(protocol.ErrInvalidRequest, "%q is not a file in the worktree", file)
	}
	return nil
}

// newFiles returns which of files git does not track. Files it ignores are
// not among them.
func newFiles(root string, files []string) ([]string, error) {
	var found []string
	for batch := range batches(files) {
		args := []string{"--literal-pathspecs", "ls-files", "-z", "--others", "--exclude-standard", "--"}
		out, err := git(queryLimit, root, append(args, batch...)...)
		if err != nil {
			return nil, err
		}
		for name := range strings.SplitSeq(out, "\x00") {
			// A name that is a directory's stands for everything in it.
			if name != "" && slices.Contains(batch, name) {
				found = append(found, name)
			}
		}
	}
	return found, nil
}

// Diff returns the patch for one side of a changed file: what is staged, or
// what is not.
func Diff(p protocol.GitDiffParams) (protocol.GitDiffResult, *protocol.Error) {
	var res protocol.GitDiffResult
	names := []string{p.File}
	if p.OrigPath != "" {
		names = []string{p.OrigPath, p.File}
	}
	for _, name := range names {
		if perr := local(name); perr != nil {
			return res, perr
		}
	}
	root, perr := Root(p.Path)
	if perr != nil {
		return res, perr
	}

	// The patch is for a program to read, whatever the user has set up for
	// their own eyes.
	args := []string{
		"--literal-pathspecs", "-c", "core.quotePath=false", "-c", "diff.suppressBlankEmpty=false",
		"diff", "--no-color", "--no-ext-diff", "--no-textconv", "--submodule=short",
		"--src-prefix=a/", "--dst-prefix=b/", "--find-renames",
	}
	side := args
	if p.Staged {
		side = append(slices.Clone(args), "--cached")
	}
	run := gitRun{limit: queryLimit, max: maxPatch}
	out, cut, err := run.run(root, slices.Concat(side, []string{"--"}, names)...)
	if err != nil {
		return res, protocolError(err)
	}
	if out == "" && !p.Staged {
		// git compares no file it does not track, unless it is told to
		// compare two files, tracked or not.
		added, err := newFiles(root, []string{p.File})
		if err != nil {
			return res, protocolError(err)
		}
		if len(added) > 0 {
			out, cut, err = run.run(root, append(args, "--no-index", "--", os.DevNull, p.File)...)
			// It exits with 1 to say that they differ.
			var exit *exec.ExitError
			if err != nil && !(errors.As(err, &exit) && exit.ExitCode() == 1) {
				return res, protocolError(err)
			}
		}
	}

	res.Patch, res.Truncated = []byte(out), cut
	if end := bytes.LastIndexByte(res.Patch, '\n'); cut && end >= 0 {
		res.Patch = res.Patch[:end+1]
	}
	header, _, _ := bytes.Cut(res.Patch, []byte("\n@@ "))
	res.Binary = bytes.Contains(header, []byte("\nBinary files "))
	return res, nil
}

// Discard throws away what is not staged in files. A file git does not track
// is deleted.
func Discard(path string, files []string) *protocol.Error {
	root, perr := Root(path)
	if perr != nil {
		return perr
	}
	for _, file := range files {
		if perr := local(file); perr != nil {
			return perr
		}
		// One name must not throw away more than one file.
		if info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(file))); err == nil && info.IsDir() {
			return protocol.Errorf(protocol.ErrInvalidRequest, "%q is a directory", file)
		}
	}
	added, err := newFiles(root, files)
	if err != nil {
		return protocolError(err)
	}
	changed := slices.DeleteFunc(slices.Clone(files), func(file string) bool { return slices.Contains(added, file) })
	// git refuses names it does not know before it touches any file, so
	// nothing is deleted when the list is wrong.
	if perr := index(root, changed, "restore", "--worktree"); perr != nil {
		return perr
	}
	for _, file := range added {
		if err := os.Remove(filepath.Join(root, filepath.FromSlash(file))); err != nil && !errors.Is(err, os.ErrNotExist) {
			return protocol.Errorf(protocol.ErrIO, "%v", err)
		}
	}
	return nil
}

// Branches returns the branches of the repository that path is in, the one
// committed to last first.
func Branches(path string) (protocol.GitBranchesResult, *protocol.Error) {
	res := protocol.GitBranchesResult{Branches: []protocol.GitBranch{}}
	path, perr := absolute(path)
	if perr != nil {
		return res, perr
	}
	out, err := git(queryLimit, path, "for-each-ref", "--sort=-committerdate",
		"--format=%(refname)%00%(symref)%00%(committerdate:iso-strict)", "refs/heads", "refs/remotes")
	if err != nil {
		return res, protocolError(err)
	}
	// git can name the worktree of a branch itself, but counts a bare
	// repository as one.
	l, err := listWorktrees(path)
	if err != nil {
		return res, protocolError(err)
	}
	worktrees := make(map[string]*string)
	for _, wt := range l.worktrees {
		if wt.Branch != nil {
			worktrees[*wt.Branch] = &wt.Path
		}
	}

	for line := range strings.Lines(out) {
		fields := strings.Split(strings.TrimRight(line, "\r\n"), "\x00")
		// A symbolic one, such as origin/HEAD, is another name for a branch
		// that is listed itself.
		if len(fields) != 3 || fields[1] != "" {
			continue
		}
		if len(res.Branches) == maxBranches {
			res.Truncated = true
			break
		}
		b := protocol.GitBranch{CommittedAt: fields[2]}
		if name, ok := strings.CutPrefix(fields[0], "refs/remotes/"); ok {
			b.Name, b.Remote = name, true
		} else {
			b.Name = strings.TrimPrefix(fields[0], "refs/heads/")
			b.Worktree = worktrees[b.Name]
		}
		res.Branches = append(res.Branches, b)
	}
	return res, nil
}

// Fetch brings git's copies of the remote's branches up to date.
func Fetch(path string) *protocol.Error { return remote(path, "fetch") }

// Pull brings the branch forward to where its upstream is. It fails when that
// would take a merge.
func Pull(path string) *protocol.Error { return remote(path, "pull", "--ff-only") }

// Push sends the commits of the branch, and of no other, to its upstream. A
// branch without one gets one of the same name.
func Push(path string) *protocol.Error {
	path, perr := absolute(path)
	if perr != nil {
		return perr
	}
	head, err := git(queryLimit, path, "symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		if perr := protocolError(err); perr.Code == protocol.ErrNotARepository {
			return perr
		}
		return protocol.Errorf(protocol.ErrGitFailed, "no branch is checked out")
	}
	branch := strings.TrimSpace(head)
	upstream, err := git(queryLimit, path, "for-each-ref", "--format=%(upstream:remotename)%00%(upstream:remoteref)", branch)
	if err != nil {
		return protocolError(err)
	}
	to, ref, _ := strings.Cut(strings.TrimSpace(upstream), "\x00")
	args := []string{"push"}
	switch {
	case to == "":
		if to, perr = pushRemote(path); perr != nil {
			return perr
		}
		args = append(args, "--set-upstream")
	case ref != branch:
		// A branch made from origin/main can follow it, and its commits are
		// not meant to go straight there.
		return protocol.Errorf(protocol.ErrGitFailed, "the branch follows %q, which has another name; push it from a terminal",
			strings.TrimPrefix(ref, "refs/heads/"))
	}
	return remote(path, append(args, to, branch+":"+branch)...)
}

// pushRemote returns the remote a new branch goes to.
func pushRemote(path string) (string, *protocol.Error) {
	if name, err := git(queryLimit, path, "config", "--get", "remote.pushDefault"); err == nil {
		return strings.TrimSpace(name), nil
	}
	out, err := git(queryLimit, path, "remote")
	if err != nil {
		return "", protocolError(err)
	}
	remotes := strings.Fields(out)
	switch {
	case len(remotes) == 1:
		return remotes[0], nil
	case slices.Contains(remotes, "origin"):
		return "origin", nil
	case len(remotes) == 0:
		return "", protocol.Errorf(protocol.ErrGitFailed, "the repository has no remote")
	}
	return "", protocol.Errorf(protocol.ErrGitFailed, "the repository has several remotes and none is called origin")
}

func remote(path string, args ...string) *protocol.Error {
	path, perr := absolute(path)
	if perr != nil {
		return perr
	}
	if _, _, err := (gitRun{limit: remoteLimit, env: remoteEnv(path)}).run(path, args...); err != nil {
		return protocolError(err)
	}
	return nil
}

// remoteEnv keeps the programs git reaches a remote with from asking their
// user something. Nobody would see the question, and git would wait.
func remoteEnv(path string) []string {
	env := []string{"GCM_INTERACTIVE=never"}
	ssh := os.Getenv("GIT_SSH_COMMAND")
	if ssh == "" {
		set, _ := git(queryLimit, path, "config", "--get", "core.sshCommand")
		ssh = strings.TrimSpace(set)
	}
	if ssh == "" && os.Getenv("GIT_SSH") == "" {
		ssh = "ssh"
	}
	// PuTTY's plink does not know the option.
	if ssh == "" || strings.Contains(strings.ToLower(ssh), "plink") {
		return env
	}
	return append(env, "GIT_SSH_COMMAND="+ssh+" -o BatchMode=yes")
}

// Fingerprint returns a value that changes when what Status says about the
// worktree at root does, or a changed file is written to again. It takes one
// run of git, where Status takes up to three.
func Fingerprint(root string) (uint64, *protocol.Error) {
	out, err := git(queryLimit, root, statusArgs...)
	if err != nil {
		return 0, protocolError(err)
	}
	h := fnv.New64a()
	h.Write([]byte(out))
	var res protocol.GitStatusResult
	parseStatus(out, &res)
	for _, file := range res.Files {
		if info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(file.Path))); err == nil {
			_ = binary.Write(h, binary.LittleEndian, [2]int64{info.Size(), info.ModTime().UnixNano()})
		}
	}
	return h.Sum64(), nil
}
