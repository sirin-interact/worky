package project

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// ResolveCommit freezes the plan's base before any task is dispatched.
func ResolveCommit(ctx context.Context, repo, ref string) (string, error) {
	out, err := gitContext(ctx, queryLimit, repo, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	return strings.TrimSpace(out), err
}

// Checkout describes a single reserved checkout. Empty Branch means detached.
type Checkout struct {
	Repo, Path, Branch string
}

// CreateCheckout never switches to an existing branch or reuses a directory.
func (m *Manager) CreateCheckout(ctx context.Context, projectID string, c Checkout, sha string) error {
	p, perr := m.find(projectID)
	if perr != nil {
		return perr
	}
	if p.path != c.Repo || !filepath.IsAbs(c.Path) || sha == "" {
		return errors.New("invalid checkout target")
	}
	if _, err := os.Lstat(c.Path); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("checkout path unavailable: %s", c.Path)
	}
	if err := os.MkdirAll(filepath.Dir(c.Path), 0o755); err != nil {
		return err
	}
	args := []string{"worktree", "add", "--detach"}
	if c.Branch != "" {
		args = []string{"worktree", "add", "--no-track", "-b", c.Branch}
	}
	if _, err := gitContext(ctx, changeLimit, c.Repo, append(args, c.Path, sha)...); err != nil && !made(c.Repo, c.Path, c.Branch, err) {
		return err
	}
	m.refresh(p)
	_, err := c.Inspect(ctx, sha)
	return err
}

// Inspect checks Git directly. A cached worktree or a watch notification does
// not identify the checkout or guarantee its contents.
func (c Checkout) Inspect(ctx context.Context, expected string) (string, error) {
	out, err := gitContext(ctx, queryLimit, c.Path, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir")
	if err != nil {
		return "", err
	}
	root, common, ok := strings.Cut(strings.TrimRight(out, "\r\n"), "\n")
	if !ok || !sameFile(c.Path, strings.TrimSuffix(root, "\r")) {
		return "", errors.New("worktree root changed")
	}
	want, err := commonDir(c.Repo)
	if err != nil {
		return "", err
	}
	if !sameFile(want, common) {
		return "", errors.New("worktree belongs to a different repository")
	}
	out, err = gitContext(ctx, queryLimit, c.Path, "status", "--porcelain=v2", "--branch", "-z", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil {
		return "", err
	}
	var s protocol.GitStatusResult
	parseStatus(out, &s)
	branch := ""
	if s.Branch != nil {
		branch = *s.Branch
	}
	if s.Head == "" || expected != "" && s.Head != expected || c.Branch != branch {
		return "", fmt.Errorf("checkout changed: branch %q, HEAD %s", branch, s.Head)
	}
	if len(s.Files) > 0 {
		return "", fmt.Errorf("uncommitted changes in %s (first file: %s)", c.Path, s.Files[0].Path)
	}
	return s.Head, nil
}

var ErrMergeConflict = errors.New("merge conflict")

// Merge only writes commits to the attempt's new branch. Stop on conflicts
// so a user can finish the merge there and resubmit the exact result.
func (c Checkout) Merge(ctx context.Context, parents []string) error {
	for _, sha := range parents {
		_, err := gitContext(ctx, changeLimit, c.Path, "-c", "user.name=Worky", "-c", "user.email=worky@localhost", "-c", "commit.gpgsign=false",
			"merge", "--no-edit", "--no-ff", "--no-autostash", "-m", "Merge task result "+sha, sha)
		if err != nil {
			paths, _ := gitContext(ctx, queryLimit, c.Path, "diff", "--name-only", "--diff-filter=U")
			if paths != "" {
				return fmt.Errorf("%w at %s: %s", ErrMergeConflict, sha, strings.TrimSpace(paths))
			}
			return err
		}
	}
	return nil
}

// Collect verifies ancestry AND required committed artifacts. The caller
// still has to run its verifier in an independent checkout of head.
func (c Checkout) Collect(ctx context.Context, input, expected string, parents, outputs []string) (string, []string, error) {
	head, err := c.Inspect(ctx, expected)
	if err != nil {
		return "", nil, err
	}
	for i, base := range append([]string{input}, parents...) {
		if base == head || i > 0 && base == input {
			continue
		}
		if _, err := gitContext(ctx, queryLimit, c.Path, "merge-base", "--is-ancestor", base, head); err != nil {
			return "", nil, fmt.Errorf("result %s does not include %s: %w", head, base, err)
		}
	}
	if err := c.CheckOutputs(ctx, head, outputs); err != nil {
		return "", nil, err
	}
	if head == input {
		return head, nil, nil
	}
	diff, err := gitContext(ctx, queryLimit, c.Path, "diff", "--no-ext-diff", "--no-renames", "--name-only", "-z", input, head, "--")
	if err != nil {
		return "", nil, err
	}
	var changes []string
	if diff != "" {
		changes = strings.Split(strings.TrimSuffix(diff, "\x00"), "\x00")
	}
	return head, changes, nil
}

// CheckWhitespace reads two committed trees. No project program runs and
// no checkout, index or interactive terminal is needed for this comparison.
func CheckWhitespace(ctx context.Context, repo, input, output string, timeout time.Duration) (string, error) {
	// Lines that end with CRLF are what some repositories have, and no mistake.
	rules := "cr-at-eol"
	if own, err := gitContext(ctx, queryLimit, repo, "config", "--get", "core.whitespace"); err == nil && strings.TrimSpace(own) != "" {
		rules = strings.TrimSpace(own) + "," + rules
	}
	out, cut, err := (gitRun{limit: timeout, max: 4096}).runContext(ctx, repo, "-c", "core.whitespace="+rules,
		"diff", "--no-ext-diff", "--no-textconv", "--no-color", "--check", input, output, "--")
	if cut {
		return out, errors.New("whitespace check exceeded its diagnostic limit")
	}
	return out, err
}

// CheckOutputs checks the required files in an already inspected commit.
func (c Checkout) CheckOutputs(ctx context.Context, head string, outputs []string) error {
	for _, path := range outputs {
		kind, err := gitContext(ctx, queryLimit, c.Path, "cat-file", "-t", head+":"+path)
		if err != nil || strings.TrimSpace(kind) != "blob" {
			return fmt.Errorf("missing required file in commit: %s", path)
		}
	}
	return nil
}
