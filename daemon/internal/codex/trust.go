package codex

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/session"
)

// In a folder that its user trusts, Codex takes settings, hooks and rules from
// the folder's own .codex, which can have it run programs. The terminal asks
// about a folder it has no decision for, but not when it shows a server: then it
// starts and leaves the .codex out. So the question is asked here, before the
// terminal starts.

// The answers, in the order of the gate's.
const (
	trustIt = iota
	startOnly
	leaveIt
)

var trustChoices = []protocol.AgentChoice{
	trustIt:   {ID: "trust", Decision: protocol.Allow, Scope: protocol.ScopeUser}, // its Rule is the folder
	startOnly: {ID: "start", Decision: protocol.Allow},
	leaveIt:   {ID: "leave", Decision: protocol.Deny},
}

// trust asks Codex whether its user has decided about the folder, and makes the
// gate when they have not.
func (s *server) trust(ctx context.Context) error {
	var is struct {
		Config struct {
			Projects map[string]struct {
				Level string `json:"trust_level"`
			} `json:"projects"`
		} `json:"config"`
	}
	if err := s.conn.ask(ctx, "config/read", object{"cwd": s.start.Cwd, "includeLayers": false}, &is); err != nil {
		return err
	}
	top, root := repository(s.start.Cwd)
	var known []string
	for path, project := range is.Config.Projects {
		if project.Level != "" {
			known = append(known, path)
		}
	}
	if among(known, s.start.Cwd, top, root) {
		return nil
	}
	if err := s.sandboxed(ctx); err != nil {
		return err
	}
	// A decision about a repository is one about all of its worktrees.
	s.folder = cmp.Or(root, top, s.start.Cwd)
	s.gate = session.NewGate("Codex has not worked in this folder yet:\r\n\r\n  "+printable(s.folder)+"\r\n\r\n"+
		"The folder can bring settings of its own that have Codex run programs. Do you trust it?\r\n\r\n"+
		"  1  Yes. Codex keeps that in its settings\r\n"+
		"  2  Start, and leave the settings of the folder out\r\n"+
		"  3  Do not start\r\n\r\nType a number and press Enter.\r\n> ", "1", "2", "3")
	return nil
}

// sandboxed makes sure that Codex has nothing else to ask. On Windows its own
// question about a new folder goes on with setting up its sandbox, unless that
// is done, and it does not offer that when it shows a server. Without a sandbox
// it would ask about every command.
func (s *server) sandboxed(ctx context.Context) error {
	if runtime.GOOS != "windows" {
		return nil
	}
	var is struct {
		Status string `json:"status"`
	}
	if err := s.conn.ask(ctx, "windowsSandbox/readiness", nil, &is); err != nil && !refused(err) {
		return err
	}
	if is.Status == "notConfigured" {
		return errors.New("Codex has its sandbox to set up first")
	}
	return nil
}

func printable(text string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' || r >= 0x7f && r <= 0x9f {
			return -1
		}
		return r
	}, text)
}

// Enter carries out the answer. Codex writes the decision itself, where it
// writes the one from its own question.
func (s *server) Enter(choice int) bool {
	if choice != trustIt {
		return choice == startOnly
	}
	ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
	defer cancel()
	key := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s.folder)
	err := error(errGone)
	if c := s.connection(); c != nil {
		err = c.call(ctx, "config/value/write", object{
			"keyPath": `projects."` + key + `".trust_level`, "value": "trusted", "mergeStrategy": "upsert",
		}, nil)
	}
	if err != nil {
		// It starts all the same, and leaves the folder's settings out.
		slog.Warn("Codex did not keep that a folder is trusted", "err", err)
	}
	return true
}

// repository returns the top of the worktree that a directory is in, and the
// directory of the repository that the worktree is one of. Both are "" when it
// is in none.
func repository(dir string) (top, root string) {
	for ; ; dir = filepath.Dir(dir) {
		git := filepath.Join(dir, ".git")
		info, err := os.Stat(git)
		switch {
		case err == nil && info.IsDir():
			return dir, dir
		case err == nil:
			data, _ := os.ReadFile(git)
			to, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir:")
			if !ok {
				return dir, dir
			}
			to = filepath.FromSlash(strings.TrimSpace(to))
			if !filepath.IsAbs(to) {
				to = filepath.Join(dir, to)
			}
			// That is .git/worktrees/NAME in the repository.
			if worktrees := filepath.Dir(to); filepath.Base(worktrees) == "worktrees" && filepath.Base(filepath.Dir(worktrees)) == ".git" {
				return dir, filepath.Dir(filepath.Dir(worktrees))
			}
			return dir, dir
		case filepath.Dir(dir) == dir:
			return "", ""
		}
	}
}

// resolve follows the links in a path. It takes as long as the drive that the
// path is on, and cannot be ended. Tests change it and its limit.
var (
	resolve      = filepath.EvalSymlinks
	resolveLimit = time.Second
)

// among reports whether one of some folders is among the paths that Codex knows.
// It compares them the way Codex writes and reads them. The folders are where
// the session works, but the paths can be anywhere, also on a share that is
// away. They are not waited for: at worst the user is asked once more.
func among(known []string, folders ...string) bool {
	var at []string
	for _, folder := range folders {
		if folder != "" {
			at = append(at, plainPath(folder), plainPath(where(resolve, folder)))
		}
	}
	is := func(path string) bool { return slices.Contains(at, plainPath(path)) }
	if slices.ContainsFunc(known, is) {
		return true // Codex writes down where the links lead
	}
	// One that was written by hand can go through a link. Each of these ends when
	// the system has an answer, and nobody has to take it.
	found, resolve := make(chan bool, len(known)), resolve
	for _, path := range known {
		go func() { found <- is(where(resolve, path)) }()
	}
	limit := time.After(resolveLimit)
	for range known {
		select {
		case yes := <-found:
			if yes {
				return true
			}
		case <-limit:
			return false
		}
	}
	return false
}

func where(resolve func(string) (string, error), path string) string {
	if real, err := resolve(path); err == nil {
		return real
	}
	return path
}

func plainPath(path string) string {
	path = strings.TrimPrefix(filepath.Clean(path), `\\?\`)
	if runtime.GOOS == "windows" {
		return strings.ToLower(path)
	}
	return path
}
