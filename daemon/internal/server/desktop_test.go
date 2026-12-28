package server

import (
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"path/filepath"
	"testing"
)

func TestDesktopMethods(t *testing.T) {
	d := startDaemon(t)
	c := connect(t, d)
	var tools protocol.HostInfo
	c.mustCall(protocol.MethodHostInfo, nil, &tools)
	if tools.Shell == "" || tools.Programs["git"] == "" {
		t.Fatalf("host info: %+v", tools)
	}
	repo := newRepo(t, d, "work")
	var info protocol.Repository
	c.mustCall(protocol.MethodProjectInspect, protocol.ProjectAddParams{Path: repo}, &info)
	if !sameDir(repo, info.Root) || info.Count != 1 {
		t.Fatalf("inspection: %+v", info)
	}
	var created, cloned protocol.ProjectResult
	c.mustCall(protocol.MethodProjectInit, protocol.ProjectInitParams{Path: filepath.Join(d.workDir, "created")}, &created)
	c.mustCall(protocol.MethodProjectClone, protocol.ProjectCloneParams{Path: filepath.Join(d.workDir, "cloned"), Source: repo}, &cloned)
	var refs protocol.GitBranchesResult
	c.mustCall(protocol.MethodGitBranches, protocol.GitPathParams{Path: cloned.Project.Path}, &refs)
	if len(refs.Branches) == 0 || refs.Branches[0].Name != "main" {
		t.Fatal(refs)
	}
	var remote protocol.GitRemote
	c.mustCall(protocol.MethodGitRemote, protocol.GitRemoteParams{Path: cloned.Project.Path}, &remote)
	if !remote.Known || remote.Remote != "origin" || remote.Branch != "main" || remote.Ahead != 0 || remote.Behind != 0 {
		t.Fatal(remote)
	}
	c.mustCall(protocol.MethodGitSync, protocol.GitSyncParams{Path: cloned.Project.Path, Remote: remote.Remote, Action: "fetch", Address: remote.FetchURL, Branch: remote.Branch, Target: remote.Target, Head: remote.Head}, &protocol.GitSyncResult{})
	c.mustCall(protocol.MethodGitRemoteAdd, protocol.GitRemoteAddParams{Path: created.Project.Path, Remote: "origin", Address: repo}, &struct{}{})
	var diff protocol.GitDiffResult
	c.mustCall(protocol.MethodGitDiff, protocol.GitDiffParams{Path: repo, File: "README.md"}, &diff)
	if len(diff.Patch) != 0 {
		t.Fatal("expected clean repository")
	}
}
