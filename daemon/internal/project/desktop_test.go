package project

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

func TestProjectSetup(t *testing.T) {
	m, _ := open(t, false)
	parent := tempDir(t)
	folder := filepath.Join(parent, "새 프로젝트")
	p, err := m.Init(protocol.ProjectInitParams{Path: folder, Branch: "trunk"})
	if err != nil || len(p.Worktrees) != 1 || branchOf(p.Worktrees[0]) != "trunk" {
		t.Fatalf("init: %#v %v", p, err)
	}
	if _, err := m.Init(protocol.ProjectInitParams{Path: folder, Existing: true}); err == nil || err.Code != protocol.ErrAlreadyExists {
		t.Fatalf("reinit: %v", err)
	}
	commit(t, folder, "test.md", "first")
	tree, err := m.CreateWorktree(protocol.WorktreeCreateParams{ProjectID: p.ID, Branch: "feature/docs"})
	if err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(tree.Path, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	check, err := Inspect(sub)
	if err != nil || !sameFile(check.Root, folder) || !sameFile(check.Worktree, tree.Path) || check.Count != 2 || check.Branch == nil || *check.Branch != "feature/docs" {
		t.Fatalf("inspect %#v %v", check, err)
	}
	if _, err := m.Init(protocol.ProjectInitParams{Path: sub, Existing: true}); err == nil {
		t.Fatal("reinitialised a directory in a worktree")
	}
	b, err := Branches(folder)
	named := func(name string) bool {
		return slices.ContainsFunc(b.Branches, func(b protocol.GitBranch) bool { return b.Name == name && !b.Remote })
	}
	if err != nil || !named("feature/docs") || !named("trunk") {
		t.Fatalf("branches %#v %v", b, err)
	}
	copyDir := filepath.Join(parent, "copy")
	cp, err := m.Clone(t.Context(), protocol.ProjectCloneParams{Source: folder, Path: copyDir})
	if err != nil || !sameFile(copyDir, cp.Path) || len(cp.Worktrees) != 1 {
		t.Fatalf("clone: %#v %v", cp, err)
	}
	if _, err := m.Clone(t.Context(), protocol.ProjectCloneParams{Source: folder, Path: copyDir}); err == nil || err.Code != protocol.ErrAlreadyExists {
		t.Fatalf("clone collision: %v", err)
	}
	existing := tempDir(t)
	if err := os.WriteFile(filepath.Join(existing, "preserve.txt"), []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Init(protocol.ProjectInitParams{Path: existing}); err == nil {
		t.Fatal("created over an existing folder")
	}
	if _, err := m.Init(protocol.ProjectInitParams{Path: existing, Existing: true}); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(existing, "preserve.txt")); err != nil || string(b) != "hi" {
		t.Fatal("changed existing file")
	}
}

func TestCloneSource(t *testing.T) {
	for _, invalid := range []string{"", "-x", "ext::anything", "https://token@host/test", "https://user:pass@host/test", "https://host/repo?q=secret", "ssh://-option/p", "ssh://user:pass@host/repo", "file:///abc", "http://host/repo", "../repo"} {
		if validSource(invalid) {
			t.Errorf("accepted %q", invalid)
		}
	}
	for _, valid := range []string{"https://example.org/repo.git", "git@example.org:org/repo.git", "ssh://git@host:2222/repo", tempDir(t)} {
		if !validSource(valid) {
			t.Errorf("rejected %q", valid)
		}
	}
}

func TestProjectSaveFailure(t *testing.T) {
	m, r := open(t, false)
	repo := newRepo(t, "kept")
	p, err := m.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	// Block the atomic file replacement without depending on filesystem permissions.
	if err := os.Mkdir(m.file+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := m.Rename(p.ID, "bad"); err == nil || m.List()[0].Name != "kept" {
		t.Fatal("rename succeeded without persisting")
	}
	if err := m.Remove(p.ID); err == nil || len(m.List()) != 1 || r.count(protocol.EventProjectRemoved) != 0 {
		t.Fatal("remove succeeded without persisting")
	}
	if _, err := m.Add(newRepo(t, "new")); err == nil || len(m.List()) != 1 {
		t.Fatal("add succeeded without persisting")
	}
}
