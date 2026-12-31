package project

import (
	"context"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// Inspect does not register a project or touch the index. A folder inside
// a linked worktree opens that worktree even when the main one is elsewhere.
func Inspect(path string) (protocol.Repository, *protocol.Error) {
	var result protocol.Repository
	dir, perr := absolute(path)
	if perr != nil {
		return result, perr
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return result, protocol.Errorf(protocol.ErrNotFound, "not a directory")
	}
	list, err := listWorktrees(dir)
	if err != nil {
		return result, protocolError(err)
	}
	if list.main == "" {
		return result, protocol.Errorf(protocol.ErrNotARepository, "not in a git repository")
	}
	result.Root = list.main
	result.Count = len(list.worktrees)
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	for _, tree := range list.worktrees {
		rel, err := filepath.Rel(tree.Path, dir)
		if err == nil && (rel == "." || filepath.IsLocal(rel)) && len(tree.Path) > len(result.Worktree) {
			result.Worktree, result.Branch = tree.Path, tree.Branch
		}
	}
	return result, nil
}

// Init only accepts a new child of an existing directory, or an existing
// folder the user explicitly picked. Never reinitialise a repository.
func (m *Manager) Init(p protocol.ProjectInitParams) (protocol.Project, *protocol.Error) {
	var empty protocol.Project
	dir, perr := absolute(p.Path)
	if perr != nil {
		return empty, perr
	}
	if filepath.Dir(dir) == dir {
		return empty, protocol.Errorf(protocol.ErrInvalidRequest, "choose a project folder")
	}
	if p.Branch == "" {
		p.Branch = "main"
	}
	bad := strings.HasPrefix(p.Branch, "-") || strings.HasPrefix(p.Branch, "@{")
	if !bad {
		_, err := git(queryLimit, filepath.Dir(dir), "check-ref-format", "--branch", p.Branch)
		if errors.Is(err, exec.ErrNotFound) {
			return empty, protocolError(err)
		}
		bad = err != nil
	}
	if bad {
		return empty, protocol.Errorf(protocol.ErrInvalidRequest, "invalid initial branch")
	}
	if p.Existing {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() {
			return empty, protocol.Errorf(protocol.ErrNotFound, "choose an existing directory")
		}
		if _, err := os.Lstat(filepath.Join(dir, ".git")); !errors.Is(err, os.ErrNotExist) {
			return empty, protocol.Errorf(protocol.ErrAlreadyExists, "the folder already contains a repository")
		}
		if _, err := Inspect(dir); err == nil {
			return empty, protocol.Errorf(protocol.ErrAlreadyExists, "the directory belongs to a repository")
		} else if err.Code != protocol.ErrNotARepository {
			return empty, err
		}
	} else if err := os.Mkdir(dir, 0o755); err != nil {
		return empty, folderError(err)
	}
	if _, err := git(queryLimit, dir, "init", "--initial-branch="+p.Branch, "."); err != nil {
		if !p.Existing {
			_ = os.Remove(dir)
		} // Only succeeds if still empty.
		return empty, protocolError(err)
	}
	return m.Add(dir)
}

func folderError(err error) *protocol.Error {
	switch {
	case errors.Is(err, os.ErrExist):
		return protocol.Errorf(protocol.ErrAlreadyExists, "the destination already exists")
	case errors.Is(err, os.ErrPermission):
		return protocol.Errorf(protocol.ErrPermissionDenied, "cannot create this folder")
	case errors.Is(err, os.ErrNotExist):
		return protocol.Errorf(protocol.ErrNotFound, "the parent directory does not exist")
	default:
		return protocol.Errorf(protocol.ErrIO, "%v", err)
	}
}

var scpRemote = regexp.MustCompile(`^([A-Za-z0-9_][A-Za-z0-9_.-]*@)?[A-Za-z0-9][A-Za-z0-9.-]*:[A-Za-z0-9_.~/][A-Za-z0-9_.~/-]*$`)

// Exclude remote helpers, flags, passwords and token-bearing URLs. Credentials
// are supplied only by the Git and SSH configuration on the selected host.
func validSource(source string) bool {
	if source == "" || strings.HasPrefix(source, "-") || strings.ContainsAny(source, "\x00\r\n") {
		return false
	}
	if filepath.IsAbs(source) {
		return true
	}
	if !strings.Contains(source, "://") && scpRemote.MatchString(source) {
		return true
	}
	u, err := url.Parse(source)
	if err != nil || u.Hostname() == "" || strings.HasPrefix(u.Hostname(), "-") || u.Path == "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	if u.User != nil {
		if _, ok := u.User.Password(); ok || u.Scheme != "ssh" || strings.HasPrefix(u.User.Username(), "-") {
			return false
		}
	}
	return u.Scheme == "https" || u.Scheme == "ssh"
}

func (m *Manager) Clone(ctx context.Context, p protocol.ProjectCloneParams) (protocol.Project, *protocol.Error) {
	var empty protocol.Project
	dest, perr := absolute(p.Path)
	if perr != nil {
		return empty, perr
	}
	source := strings.TrimSpace(p.Source)
	if !validSource(source) {
		return empty, protocol.Errorf(protocol.ErrInvalidRequest, "use an HTTPS or SSH URL without a password, or an absolute path")
	}
	if filepath.IsAbs(source) {
		if info, err := os.Stat(source); err != nil || !info.IsDir() {
			return empty, protocol.Errorf(protocol.ErrNotFound, "source directory not found")
		}
	}
	// Claim the destination before running git. Neither an existing empty
	// directory nor another checkout racing this one is ever overwritten.
	if err := os.Mkdir(dest, 0o755); err != nil {
		return empty, folderError(err)
	}
	ctx, cancel := context.WithTimeout(ctx, remoteLimit)
	defer cancel()
	cmd := gitCommand(ctx, filepath.Dir(dest), "-c", "protocol.allow=never", "-c", "protocol.https.allow=always", "-c", "protocol.ssh.allow=always", "-c", "protocol.file.allow=always", "clone", "--no-local", "--", source, dest)
	cmd.Env = append(cmd.Env, remoteEnv(filepath.Dir(dest))...)
	if err := runGit(cmd); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			_ = os.Remove(dest)
			return empty, protocolError(err)
		}
		_ = os.Remove(dest) // Git may have left files. Never erase those recursively.
		if ctx.Err() != nil {
			return empty, protocol.Errorf(protocol.ErrGitFailed, "clone interrupted or timed out")
		}
		// Do not propagate credential-helper output or URLs from redirects.
		return empty, protocol.Errorf(protocol.ErrGitFailed, "could not clone repository; check the repository address, network and Git credentials on this host")
	}
	return m.Add(dest)
}
