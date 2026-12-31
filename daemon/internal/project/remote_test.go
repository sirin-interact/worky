package project

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

func syncPlan(t *testing.T, dir string, action protocol.SyncAction) (protocol.GitRemote, protocol.GitSyncParams) {
	t.Helper()
	state, err := Remote(protocol.GitRemoteParams{Path: dir})
	if err != nil {
		t.Fatal(err)
	}
	address := state.FetchURL
	if action == "push" {
		address = state.PushURL
	}
	return state, protocol.GitSyncParams{Path: dir, Remote: state.Remote, Action: action, Address: address, Branch: state.Branch, Target: state.Target, Head: state.Head}
}

func TestSyncRoundTrip(t *testing.T) {
	repo := newRepo(t, "검증 프로젝트")
	bare := tempDir(t)
	run(t, bare, "init", "--bare")
	if empty, _ := syncPlan(t, repo, "fetch"); len(empty.Remotes) != 0 || empty.Branch != "main" {
		t.Fatal(empty)
	}
	create := protocol.GitRemoteAddParams{Path: repo, Remote: "origin", Address: bare}
	if err := AddRemote(create); err != nil {
		t.Fatal(err)
	}
	if err := AddRemote(create); err == nil {
		t.Fatal("overwrote remote")
	}
	state, publish := syncPlan(t, repo, "push")
	if state.Known || state.Ahead != 1 || len(state.Outgoing) != 1 || state.PushURL == "" || state.Remote != "origin" {
		t.Fatal(state)
	}
	if result, err := Sync(t.Context(), publish); err != nil || result.TrackingFailed {
		t.Fatalf("publish: %+v %v", result, err)
	}
	if run(t, bare, "rev-parse", "main") != publish.Head {
		t.Fatal("wrong commit published")
	}
	state, _ = syncPlan(t, repo, "fetch")
	if !state.Known || state.Tracking != "origin/main" || state.Ahead != 0 || state.Behind != 0 {
		t.Fatal(state)
	}
	// Of a branch that is not there yet, only what the remote lacks counts.
	run(t, repo, "switch", "-q", "-c", "feature")
	if state, _ = syncPlan(t, repo, "push"); state.Known || state.Ahead != 0 || len(state.Outgoing) != 0 {
		t.Fatal(state)
	}
	commit(t, repo, "feature", "only here")
	if state, _ = syncPlan(t, repo, "push"); state.Ahead != 1 || len(state.Outgoing) != 1 || !strings.Contains(state.Outgoing[0], "only here") {
		t.Fatal(state)
	}
	run(t, repo, "switch", "-q", "main")
	peer := tempDir(t)
	run(t, peer, "clone", "--no-local", bare, ".")
	commit(t, peer, "워크트리.md", "peer changes")
	run(t, peer, "push", "origin", "main")
	state, fetch := syncPlan(t, repo, "fetch")
	if state.Behind != 0 {
		t.Fatal("preview contacted the remote")
	}
	if _, err := Sync(t.Context(), fetch); err != nil {
		t.Fatal(err)
	}
	state, pull := syncPlan(t, repo, "pull")
	if state.Behind != 1 || state.Ahead != 0 || len(state.Incoming) != 1 || !strings.Contains(state.Incoming[0], "peer changes") {
		t.Fatal(state)
	}
	if _, err := os.Stat(filepath.Join(repo, "워크트리.md")); !os.IsNotExist(err) {
		t.Fatal("fetch modified working files")
	}
	local := filepath.Join(repo, "local.txt")
	if err := os.WriteFile(local, []byte("pending"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Sync(t.Context(), pull); err == nil || !strings.Contains(err.Message, "clean") {
		t.Fatalf("dirty pull: %v", err)
	}
	if err := os.Remove(local); err != nil {
		t.Fatal(err)
	}
	result, err := Sync(t.Context(), pull)
	if err != nil || !result.Changed || run(t, repo, "rev-parse", "HEAD") != run(t, peer, "rev-parse", "HEAD") {
		t.Fatalf("pull %+v %v", result, err)
	}
	if _, err = Sync(t.Context(), publish); err == nil {
		t.Fatal("stale confirmation accepted")
	}

	// A local commit and a competing commit in the other checkout must
	// leave both histories and both worktrees intact.
	commit(t, repo, "mine", "outgoing subject")
	commit(t, peer, "theirs", "incoming subject")
	run(t, peer, "push", "origin", "main")
	localHead := run(t, repo, "rev-parse", "HEAD")
	remoteHead := run(t, bare, "rev-parse", "main")
	state, push := syncPlan(t, repo, "push")
	if state.Ahead != 1 || len(state.Outgoing) != 1 {
		t.Fatal(state)
	}
	if _, err := Sync(t.Context(), push); err == nil {
		t.Fatal("non-fast-forward push succeeded")
	}
	_, pull = syncPlan(t, repo, "pull")
	if _, err := Sync(t.Context(), pull); err == nil || !strings.Contains(err.Message, "fast-forward") {
		t.Fatalf("unexpected divergent pull: %v", err)
	}
	state, _ = syncPlan(t, repo, "fetch")
	if state.Behind != 1 || state.Ahead != 1 || state.Dirty || run(t, repo, "rev-parse", "HEAD") != localHead || run(t, bare, "rev-parse", "main") != remoteHead {
		t.Fatal(state)
	}
}

func TestRemoteTargetChecks(t *testing.T) {
	repo := newRepo(t, "target")
	bare := tempDir(t)
	run(t, bare, "init", "--bare")
	for _, name := range []string{"-bad", "unsafe\nname", "a..b", "end.", "a.lock"} {
		if err := AddRemote(protocol.GitRemoteAddParams{Path: repo, Remote: name, Address: bare}); err == nil {
			t.Fatal(name)
		}
	}
	if err := AddRemote(protocol.GitRemoteAddParams{Path: repo, Remote: "origin", Address: "https://private@example.invalid/repo"}); err == nil {
		t.Fatal("accepted URL with credentials")
	}
	run(t, repo, "remote", "add", "origin", bare)
	_, p := syncPlan(t, repo, "push")
	p.Address = tempDir(t)
	if _, err := Sync(t.Context(), p); err == nil {
		t.Fatal("wrong address accepted")
	}
	run(t, repo, "remote", "set-url", "origin", "https://private@example.invalid/repo")
	info, _ := syncPlan(t, repo, "fetch")
	if info.FetchURL != "" || info.PushURL != "" {
		t.Fatal("leaked a credential on inspection")
	}
	run(t, repo, "remote", "set-url", "origin", bare)
	run(t, repo, "remote", "set-url", "--push", "origin", bare)
	run(t, repo, "remote", "set-url", "--add", "--push", "origin", tempDir(t))
	info, multi := syncPlan(t, repo, "push")
	if info.PushURL != "" || info.FetchURL == "" {
		t.Fatal("multiple push destinations not detected")
	}
	if _, err := Sync(t.Context(), multi); err == nil {
		t.Fatal("published to multiple destinations")
	}
	run(t, repo, "config", "--unset-all", "remote.origin.pushurl")
	run(t, repo, "checkout", "--detach")
	info, detached := syncPlan(t, repo, "push")
	if info.Branch != "" {
		t.Fatal(info)
	}
	if _, err := Sync(t.Context(), detached); err == nil {
		t.Fatal("pushed a detached HEAD")
	}
	run(t, repo, "checkout", "-b", "feat/tracking")
	run(t, repo, "push", "origin", "main")
	run(t, repo, "branch", "--set-upstream-to=origin/main")
	info, other := syncPlan(t, repo, "push")
	if info.Target != "main" || info.Branch != "feat/tracking" {
		t.Fatal(info)
	}
	if _, err := Sync(t.Context(), other); err == nil {
		t.Fatal("pushed to differently named branch")
	}
	if _, err := Remote(protocol.GitRemoteParams{Path: repo, Remote: "missing"}); err == nil {
		t.Fatal("unknown remote")
	}
}

// A branch that was rewritten on the remote is followed, as git does by
// itself, and does not fail every fetch from then on.
func TestFetchAfterTheRemoteWasRewritten(t *testing.T) {
	repo := newRepo(t, "app")
	bare := tempDir(t)
	run(t, bare, "init", "--bare")
	if err := AddRemote(protocol.GitRemoteAddParams{Path: repo, Remote: "origin", Address: bare}); err != nil {
		t.Fatal(err)
	}
	_, publish := syncPlan(t, repo, "push")
	if _, err := Sync(t.Context(), publish); err != nil {
		t.Fatal(err)
	}
	peer := tempDir(t)
	run(t, peer, "clone", "--no-local", bare, ".")
	commit(t, peer, "a", "first try")
	run(t, peer, "push", "origin", "main")
	_, fetch := syncPlan(t, repo, "fetch")
	if _, err := Sync(t.Context(), fetch); err != nil {
		t.Fatal(err)
	}

	run(t, peer, "commit", "--amend", "-m", "second try")
	run(t, peer, "push", "--force", "origin", "main")
	_, fetch = syncPlan(t, repo, "fetch")
	if _, err := Sync(t.Context(), fetch); err != nil {
		t.Fatalf("fetch after a rewrite: %v", err)
	}
	if run(t, repo, "rev-parse", "origin/main") != run(t, peer, "rev-parse", "HEAD") {
		t.Error("the rewritten branch was not followed")
	}
}

// A client that goes while a pull writes the files does not leave half of them.
func TestPullOutlivesItsClient(t *testing.T) {
	repo := newRepo(t, "app")
	bare := tempDir(t)
	run(t, bare, "init", "--bare")
	run(t, repo, "remote", "add", "origin", bare)
	run(t, repo, "push", "-q", "-u", "origin", "main")
	peer := tempDir(t)
	run(t, peer, "clone", "-q", bare, ".")
	commit(t, peer, ".gitattributes", "slow.txt filter=slow\n")
	commit(t, peer, "slow.txt", "slow")
	run(t, peer, "push", "-q", "origin", "main")
	begun := filepath.ToSlash(filepath.Join(tempDir(t), "begun"))
	run(t, repo, "config", "filter.slow.smudge", "touch '"+begun+"'; sleep 1; cat")
	_, pull := syncPlan(t, repo, "pull")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		for !there(begun) && ctx.Err() == nil {
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
	}()
	if result, err := Sync(ctx, pull); err != nil || !result.Changed {
		t.Errorf("the pull: %+v %v", result, err)
	}
	if out := run(t, repo, "status", "--porcelain"); out != "" || !there(filepath.Join(repo, "slow.txt")) {
		t.Errorf("it left %q", out)
	}
	// Before that, it is stopped.
	if _, err := Sync(ctx, pull); err == nil {
		t.Error("a pull that nobody waits for")
	}
}
