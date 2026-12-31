package project

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// Remote names become both a config key and a component of a remote ref.
var remoteName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,99}$`)

func validRemote(name string) bool {
	return remoteName.MatchString(name) && !strings.Contains(name, "..") &&
		!strings.HasSuffix(name, ".") && !strings.HasSuffix(name, ".lock")
}

// A single click must never send a commit to several destinations. Resolve
// Git's URL rewriting first and never expose unsupported URLs in the UI.
func remoteAddress(dir, name string, push bool) string {
	args := []string{"remote", "get-url", "--all"}
	if push {
		args = append(args, "--push")
	}
	value, err := git(queryLimit, dir, append(args, "--", name)...)
	address := strings.TrimSuffix(strings.TrimSuffix(value, "\n"), "\r")
	if err != nil || !validSource(address) {
		return ""
	}
	return address
}

func AddRemote(p protocol.GitRemoteAddParams) *protocol.Error {
	dir, perr := absolute(p.Path)
	if perr != nil {
		return perr
	}
	if !validRemote(p.Remote) || !validSource(p.Address) {
		return protocol.Errorf(protocol.ErrInvalidRequest, "invalid Git remote name or address")
	}
	if _, err := git(queryLimit, dir, "remote", "add", "--", p.Remote, p.Address); err != nil {
		return protocol.Errorf(protocol.ErrGitFailed, "could not add Git remote")
	}
	return nil
}

func Remote(p protocol.GitRemoteParams) (protocol.GitRemote, *protocol.Error) {
	return remoteInfo(p, true)
}

// Reading the panel never contacts an external host. The same checks run
// again immediately before a user-initiated network request.
func remoteInfo(p protocol.GitRemoteParams, preview bool) (protocol.GitRemote, *protocol.Error) {
	info := protocol.GitRemote{Remotes: []string{}, Outgoing: []string{}, Incoming: []string{}}
	dir, perr := absolute(p.Path)
	if perr != nil {
		return info, perr
	}
	raw, err := git(queryLimit, dir, "status", "--porcelain=v2", "--branch", "-z", "--untracked-files=normal", "--ignore-submodules=none")
	if err != nil {
		return info, protocolError(err)
	}
	var status protocol.GitStatusResult
	parseStatus(raw, &status)
	info.Head, info.Dirty = status.Head, len(status.Files) > 0
	if status.Branch != nil {
		info.Branch = *status.Branch
	}
	if status.Upstream != nil {
		info.Tracking = *status.Upstream
	}
	out, err := git(queryLimit, dir, "remote")
	if err != nil {
		return info, protocolError(err)
	}
	for line := range strings.Lines(out) {
		name := strings.TrimRight(line, "\r\n")
		if validRemote(name) {
			info.Remotes = append(info.Remotes, name)
		}
	}
	if p.Remote != "" && !slices.Contains(info.Remotes, p.Remote) {
		return info, protocol.Errorf(protocol.ErrInvalidRequest, "Git remote changed")
	}
	if len(info.Remotes) == 0 {
		return info, nil
	}
	preferred, branch, _ := strings.Cut(info.Tracking, "/")
	info.Remote = p.Remote
	if info.Remote == "" {
		switch {
		case slices.Contains(info.Remotes, preferred):
			info.Remote = preferred
		case slices.Contains(info.Remotes, "origin"):
			info.Remote = "origin"
		default:
			info.Remote = info.Remotes[0]
		}
	}
	info.Target = info.Branch
	if info.Remote == preferred && branch != "" {
		info.Target = branch
	}
	info.FetchURL = remoteAddress(dir, info.Remote, false)
	info.PushURL = remoteAddress(dir, info.Remote, true)
	if !preview || info.Branch == "" || info.Head == "" {
		return info, nil
	}
	tracking := "refs/remotes/" + info.Remote + "/" + info.Target
	counts, err := git(queryLimit, dir, "rev-list", "--left-right", "--count", info.Head+"..."+tracking, "--")
	outgoing := ""
	if parts := strings.Fields(counts); err == nil && len(parts) == 2 {
		info.Known = true
		info.Ahead, _ = strconv.Atoi(parts[0])
		info.Behind, _ = strconv.Atoi(parts[1])
		outgoing = tracking + ".." + info.Head
		if info.Behind > 0 {
			info.Incoming = commitSubjects(dir, info.Head+".."+tracking)
		}
	}
	if !info.Known {
		// The branch would be new there, but most of its commits need not be.
		elsewhere := []string{info.Head, "--not", "--remotes=" + info.Remote}
		if count, err := git(queryLimit, dir, append([]string{"rev-list", "--count"}, elsewhere...)...); err == nil {
			info.Ahead, _ = strconv.Atoi(strings.TrimSpace(count))
		}
		if info.Ahead > 0 {
			info.Outgoing = commitSubjects(dir, elsewhere...)
		}
	} else if info.Ahead > 0 {
		info.Outgoing = commitSubjects(dir, outgoing)
	}
	return info, nil
}

func commitSubjects(dir string, revisions ...string) []string {
	lines := []string{}
	args := append([]string{"log", "-4", "--no-show-signature", "--no-decorate", "--format=%h %s"}, revisions...)
	out, err := git(queryLimit, dir, append(args, "--")...)
	if err == nil {
		for row := range strings.Lines(out) {
			text := []rune(strings.TrimSpace(row))
			if len(text) > 180 {
				text = append(text[:179], '…')
			}
			lines = append(lines, string(text))
		}
	}
	return lines
}

func syncFailure(message string) *protocol.Error {
	return protocol.Errorf(protocol.ErrGitFailed, "%s", message)
}

func confirmRemote(p protocol.GitSyncParams) (protocol.GitRemote, *protocol.Error) {
	info, perr := remoteInfo(protocol.GitRemoteParams{Path: p.Path, Remote: p.Remote}, false)
	if perr != nil {
		return info, perr
	}
	address := info.FetchURL
	if p.Action == protocol.SyncPush {
		address = info.PushURL
	}
	if p.Remote == "" || p.Address == "" || p.Address != address ||
		p.Head != info.Head || p.Target != info.Target || p.Branch != info.Branch {
		return info, syncFailure("Git remote changed")
	}
	if p.Action != protocol.SyncFetch && (info.Head == "" || info.Branch == "" || info.Target == "") {
		return info, syncFailure("Git sync needs a branch with a commit")
	}
	if p.Action == protocol.SyncPull && info.Dirty {
		return info, syncFailure("Git pull needs a clean worktree")
	}
	return info, nil
}

// Sync is explicit, limited to the chosen remote, and never retries. Do not
// forward stderr, which can contain credentials, redirects or hook output.
func Sync(ctx context.Context, p protocol.GitSyncParams) (protocol.GitSyncResult, *protocol.Error) {
	var result protocol.GitSyncResult
	if p.Action != protocol.SyncFetch && p.Action != protocol.SyncPull && p.Action != protocol.SyncPush {
		return result, protocol.Errorf(protocol.ErrInvalidRequest, "unknown Git sync action")
	}
	info, perr := confirmRemote(p)
	if perr != nil {
		return result, perr
	}
	ctx, cancel := context.WithTimeout(ctx, remoteLimit)
	defer cancel()
	execute := func(args ...string) error {
		cmd := gitCommand(ctx, p.Path, append([]string{"-c", "protocol.allow=never", "-c", "protocol.https.allow=always",
			"-c", "protocol.ssh.allow=always", "-c", "protocol.file.allow=always"}, args...)...)
		cmd.Env = append(cmd.Env, remoteEnv(p.Path)...)
		return runGit(cmd)
	}
	prefix := "refs/remotes/" + p.Remote + "/"
	if p.Action == protocol.SyncPush {
		// Push the reviewed commit, not a potentially different HEAD. Never
		// publish to a different branch name or to a mirror.
		if p.Branch != p.Target {
			return result, syncFailure("Git push needs matching branch names")
		}
		err := execute("-c", "remote."+p.Remote+".mirror=false", "push", "--no-force", "--no-follow-tags",
			"--recurse-submodules=no", "--", p.Remote, p.Head+":refs/heads/"+p.Target)
		if err != nil {
			return result, syncFailure("Git push failed")
		}
		if info.Tracking == "" {
			_, err = git(queryLimit, p.Path, "branch", "--set-upstream-to="+prefix+p.Target, "--", p.Branch)
			result.TrackingFailed = err != nil
		}
		return result, nil
	}
	// The plus is what a remote has by default: a branch that was rewritten
	// there is followed. Without it one rewrite would fail every later fetch.
	// Only what says where the remote is moves, never a branch of the user's.
	refspec := "+refs/heads/*:" + prefix + "*"
	if p.Action == protocol.SyncPull {
		refspec = "+refs/heads/" + p.Target + ":" + prefix + p.Target
	}
	if execute("fetch", "--no-recurse-submodules", "--no-prune", "--no-tags", "--refmap=", "--", p.Remote, refspec) != nil {
		return result, syncFailure("Git fetch failed")
	}
	if p.Action == protocol.SyncFetch {
		return result, nil
	}
	// Re-check after the network round trip. Merge never stashes edits,
	// overwrites ignored files, creates merge commits or starts a rebase.
	if _, err := confirmRemote(p); err != nil {
		return result, err
	}
	if ctx.Err() != nil {
		return result, syncFailure("Git fast-forward failed")
	}
	// This changes the files of the user. Once it has begun it is not stopped half
	// way because the client went.
	ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), changeLimit)
	defer cancel()
	target, err := git(queryLimit, p.Path, "rev-parse", "--verify", prefix+p.Target+"^{commit}")
	if err != nil || execute("merge", "--ff-only", "--no-autostash", "--no-overwrite-ignore", "--no-edit", strings.TrimSpace(target)) != nil {
		return result, syncFailure("Git fast-forward failed")
	}
	current, err := git(queryLimit, p.Path, "rev-parse", "HEAD")
	result.Changed = err == nil && strings.TrimSpace(current) != p.Head
	return result, nil
}
