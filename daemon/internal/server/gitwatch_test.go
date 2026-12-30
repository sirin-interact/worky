package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/ptytest"
	"github.com/sirin-interact/worky/daemon/internal/termlog"
)

// treeEvents returns how often the client was told about a watched worktree.
func (c *client) treeEvents(watch uint32) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, ev := range c.events {
		var data protocol.GitWatchParams
		if ev.Event == protocol.EventGitChanged && json.Unmarshal(ev.Data, &data) == nil && data.Watch == watch {
			n++
		}
	}
	return n
}

func TestGitWatch(t *testing.T) {
	oldTick, oldIdle := treeTick, treeIdle
	treeTick, treeIdle = 50*time.Millisecond, time.Hour
	// Registered before the daemon's own cleanup, so it runs after it.
	t.Cleanup(func() { treeTick, treeIdle = oldTick, oldIdle })

	d := startDaemon(t)
	c := connect(t, d)
	repo := newRepo(t, d, "app")
	var added protocol.ProjectResult
	c.mustCall(protocol.MethodProjectAdd, protocol.ProjectAddParams{Path: repo}, &added)

	var tree protocol.GitWatchParams
	c.mustCall(protocol.MethodGitWatch, protocol.GitPathParams{Path: repo}, &tree)
	told := func(what string, do func()) {
		t.Helper()
		before := c.treeEvents(tree.Watch)
		do()
		poll(t, "word of "+what, func() (bool, string) { return c.treeEvents(tree.Watch) > before, "" })
	}

	told("a file a client wrote", func() {
		c.mustCall(protocol.MethodFsWrite, protocol.FsWriteParams{Path: filepath.Join(repo, "a.txt"), Data: []byte("1")}, nil)
	})
	told("staging", func() {
		c.mustCall(protocol.MethodGitStage, protocol.GitFilesParams{Path: repo, Files: []string{"a.txt"}}, nil)
	})
	// The least output of a session there makes the daemon look.
	wrote := func(what, dir string) {
		t.Helper()
		sess := c.createIn(dir)
		ch, _ := c.attach(sess.ID, nil, nil)
		c.waitText(ch, "ready")
		time.Sleep(5 * treeTick) // its start is over and done with
		told(what, func() {
			if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("1"), 0o644); err != nil {
				t.Fatal(err)
			}
			c.input(ch, "done\r")
		})
		c.mustCall(protocol.MethodSessionClose, protocol.SessionIDParams{SessionID: sess.ID}, nil)
	}
	wrote("what was written by a session", repo)

	c.mustCall(protocol.MethodGitUnwatch, tree, nil)
	project := tree
	other := newRepo(t, d, "other")
	c.mustCall(protocol.MethodGitWatch, protocol.GitPathParams{Path: other}, &tree)
	wrote("a session in a repository that is no project", other)
	c.mustCall(protocol.MethodGitUnwatch, tree, nil)

	tree = project
	before := c.treeEvents(tree.Watch)
	c.mustCall(protocol.MethodFsWrite, protocol.FsWriteParams{Path: filepath.Join(repo, "c.txt"), Data: []byte("1")}, nil)
	time.Sleep(5 * treeTick)
	if n := c.treeEvents(tree.Watch); n != before {
		t.Error("an event came after the watch ended")
	}
	wantError(t, "ending a watch twice", c.call(protocol.MethodGitUnwatch, tree, nil), protocol.ErrNotFound)
	wantError(t, "watching no repository", c.call(protocol.MethodGitWatch, protocol.GitPathParams{Path: filepath.Dir(repo)}, nil), protocol.ErrNotARepository)
}

func TestGitChanges(t *testing.T) {
	d := startDaemon(t)
	c := connect(t, d)
	repo := newRepo(t, d, "app")
	readme := filepath.Join(repo, "README.md")
	if err := os.WriteFile(readme, []byte("# 앱\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var diff protocol.GitDiffResult
	c.mustCall(protocol.MethodGitDiff, protocol.GitDiffParams{Path: repo, File: "README.md"}, &diff)
	if !strings.Contains(string(diff.Patch), "+# 앱") {
		t.Errorf("the patch: %s", diff.Patch)
	}
	c.mustCall(protocol.MethodGitDiscard, protocol.GitFilesParams{Path: repo, Files: []string{"README.md"}}, nil)
	if data, err := os.ReadFile(readme); err != nil || strings.TrimSpace(string(data)) != "# app" {
		t.Errorf("after discarding, README.md holds %q, %v", data, err)
	}
	var branches protocol.GitBranchesResult
	c.mustCall(protocol.MethodGitBranches, protocol.GitPathParams{Path: repo}, &branches)
	if len(branches.Branches) != 1 || branches.Branches[0].Name != "main" || branches.Branches[0].Worktree == nil {
		t.Errorf("branches: %+v", branches)
	}
	for _, method := range []string{protocol.MethodGitPull, protocol.MethodGitPush} {
		wantError(t, method+" without a remote", c.call(method, protocol.GitPathParams{Path: repo}, nil), protocol.ErrGitFailed)
	}
}

func TestRestartKeepsClientsAttached(t *testing.T) {
	d := startDaemon(t)
	c := connect(t, d)
	defer c.checkStreams()
	sess := c.createEcho(d)
	ch, _ := c.attach(sess.ID, nil, nil)
	c.waitText(ch, "ready")
	wantError(t, "restarting a running session", c.call(protocol.MethodSessionRestart, protocol.SessionRestartParams{SessionID: sess.ID}, nil), protocol.ErrInvalidRequest)
	c.input(ch, "hello\r")
	c.waitText(ch, `got:"hello"`)
	c.input(ch, "exit\r")
	c.waitSession(protocol.EventSessionUpdated, func(s protocol.Session) bool { return s.Status == protocol.StatusExited })

	var again protocol.SessionResult
	c.mustCall(protocol.MethodSessionRestart, protocol.SessionRestartParams{SessionID: sess.ID}, &again)
	if again.Session.ID != sess.ID || again.Session.Status != protocol.StatusRunning {
		t.Errorf("restarted: %+v", again.Session)
	}
	poll(t, "the stream to start over", func() (bool, string) {
		_, text, _, _, _ := c.snapshot(ch)
		return strings.Contains(text, "ready") && !strings.Contains(text, "hello"), text
	})
	c.input(ch, "again\r")
	c.waitText(ch, `got:"again"`)
}

func TestRepliesAfterRestart(t *testing.T) {
	log := termlog.New(termlog.Options{Cols: 80, Rows: 24})
	attached, _ := newChannel(1, nil, log, nil, nil)
	attached.active = true
	drain := func(ch *channel) (last uint64) {
		for {
			frame, ok := ch.next(nil)
			if !ok {
				return last
			}
			if f, err := protocol.ParseFrame(frame); err != nil {
				t.Fatal(err)
			} else if f.Type == protocol.FrameOutput {
				last = f.Offset + uint64(len(f.Payload))
			}
		}
	}
	log.Write([]byte("first run"))
	drain(attached)

	// A program that asks something right away gets its answer from the
	// client that was there all along, and not from one that comes later.
	log.Restart()
	log.Write([]byte("\x1b[6n"))
	if asked := drain(attached); !attached.acceptsReply(asked) {
		t.Error("the answer of an attached client was turned down")
	}
	late, _ := newChannel(2, nil, log, nil, nil)
	late.active = true
	if asked := drain(late); late.acceptsReply(asked) {
		t.Error("the answer of a client that replayed the question was taken")
	}
}

func TestReportEndpoint(t *testing.T) {
	opts := testOptions(t, termlog.Options{})
	dir := t.TempDir()
	t.Cleanup(opts.Sessions.Shutdown) // before the directory is removed
	srv := httptest.NewServer(New(opts))
	defer srv.Close()
	opts.Sessions.SetReporting(srv.URL+"/v1/report/", "workyd")

	post := func(url, body string) int {
		t.Helper()
		resp, err := http.Post(url, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	argv, env := ptytest.Command(ptytest.PrintReport)
	s, perr := opts.Sessions.Create(protocol.SessionCreateParams{Cwd: dir, Cols: 200, Rows: 24, Command: argv, Env: env})
	if perr != nil {
		t.Fatal(perr)
	}
	var url string
	poll(t, "the program to print where it reports", func() (bool, string) {
		cursor := s.Log.Open(nil, nil).Cursor
		item, ok := s.Log.Next(&cursor, nil, 1<<16)
		_, after, found := strings.Cut(string(item.Data), "report:<")
		url, _, found = strings.Cut(after, ">")
		return ok && found, string(item.Data)
	})

	if code := post(url, `{"state":"waiting","model":"o9"}`); code != http.StatusNoContent {
		t.Errorf("a report got %d", code)
	}
	if info := s.Info(); info.State == nil || *info.State != protocol.StateWaiting || info.Model != "o9" {
		t.Errorf("after the report: %+v", info)
	}
	for body, want := range map[string]int{
		`{"state":"bored"}`: http.StatusBadRequest,
		`{`:                 http.StatusBadRequest,
		`{"model":"` + strings.Repeat("x", maxReport) + `"}`: http.StatusBadRequest,
	} {
		if code := post(url, body); code != want {
			t.Errorf("%.30s got %d, want %d", body, code, want)
		}
	}
	if code := post(srv.URL+"/v1/report/wrong", `{"state":"done"}`); code != http.StatusNotFound {
		t.Errorf("a wrong key got %d", code)
	}
}

func TestTitleOutlivesTheSession(t *testing.T) {
	d := startDaemon(t)
	c := connect(t, d)
	repo := newRepo(t, d, "app")
	var added protocol.ProjectResult
	c.mustCall(protocol.MethodProjectAdd, protocol.ProjectAddParams{Path: repo}, &added)
	sess := c.createIn(repo)
	ch, _ := c.attach(sess.ID, nil, nil)
	c.waitText(ch, "ready")
	c.input(ch, ptytest.TitlePrefix+"* 로그인 고치기\r")
	c.waitProject(protocol.EventProjectUpdated, func(p protocol.Project) bool {
		return len(p.Worktrees) == 1 && p.Worktrees[0].Title == "로그인 고치기"
	})
	c.mustCall(protocol.MethodSessionClose, protocol.SessionIDParams{SessionID: sess.ID}, nil)
	if got := c.project(added.Project.ID).Worktrees[0].Title; got != "로그인 고치기" {
		t.Errorf("after the session was closed the title is %q", got)
	}

	c.mustCall(protocol.MethodWorktreeRename, protocol.WorktreeRenameParams{ProjectID: added.Project.ID, Path: repo, Title: "Login"}, nil)
	if got := c.project(added.Project.ID).Worktrees[0].Title; got != "Login" {
		t.Errorf("after renaming it the title is %q", got)
	}
}

// A worktree that another tool made is one of the user's from the first session
// in it, or from when a client says so.
func TestForeignWorktreeIsUsed(t *testing.T) {
	d := startDaemon(t)
	c := connect(t, d)
	repo := newRepo(t, d, "app")
	for _, name := range []string{"one", "two"} {
		cmd := exec.Command("git", "worktree", "add", "-b", name, filepath.Join(filepath.Dir(repo), "others", name))
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	var added protocol.ProjectResult
	c.mustCall(protocol.MethodProjectAdd, protocol.ProjectAddParams{Path: repo}, &added)
	foreign := func(p protocol.Project) (paths []string) {
		for _, wt := range p.Worktrees {
			if wt.Foreign {
				paths = append(paths, wt.Path)
			}
		}
		return paths
	}
	paths := foreign(added.Project)
	if len(paths) != 2 {
		t.Fatalf("project = %+v", added.Project)
	}
	sess := c.createIn(paths[0])
	c.waitProject(protocol.EventProjectUpdated, func(p protocol.Project) bool { return slices.Equal(foreign(p), paths[1:]) })
	c.mustCall(protocol.MethodSessionClose, protocol.SessionIDParams{SessionID: sess.ID}, nil)
	if got := foreign(c.project(added.Project.ID)); !slices.Equal(got, paths[1:]) {
		t.Errorf("after the session was closed %q are foreign", got)
	}
	c.mustCall(protocol.MethodWorktreeKeep, protocol.WorktreeKeepParams{ProjectID: added.Project.ID, Path: paths[1]}, nil)
	if got := foreign(c.project(added.Project.ID)); len(got) != 0 {
		t.Errorf("after both were used %q are foreign", got)
	}
}

// A program that takes its time to leave must not hold up the client's other
// sessions, nor lose its worktree under its feet.
func TestSlowClose(t *testing.T) {
	d := startDaemon(t)
	c, other := connect(t, d), connect(t, d)
	repo := newRepo(t, d, "app")
	var added protocol.ProjectResult
	c.mustCall(protocol.MethodProjectAdd, protocol.ProjectAddParams{Path: repo}, &added)
	var made protocol.WorktreeResult
	c.mustCall(protocol.MethodWorktreeCreate, protocol.WorktreeCreateParams{ProjectID: added.Project.ID, Branch: "fix"}, &made)

	echo := c.createEcho(d)
	ch, _ := c.attach(echo.ID, nil, nil)
	c.waitText(ch, "ready")
	argv, env := ptytest.Command(ptytest.Stubborn)
	var slow protocol.SessionResult
	c.mustCall(protocol.MethodSessionCreate, protocol.SessionCreateParams{
		Cwd: made.Worktree.Path, Cols: 80, Rows: 24, Command: argv, Env: env,
	}, &slow)
	slowCh, _ := c.attach(slow.Session.ID, nil, nil)
	c.waitText(slowCh, "ready")

	closed := make(chan *protocol.Error, 1)
	go func() {
		closed <- c.call(protocol.MethodSessionClose, protocol.SessionIDParams{SessionID: slow.Session.ID}, nil)
	}()
	poll(t, "the session to be unlisted", func() (bool, string) {
		var list protocol.SessionListResult
		other.mustCall(protocol.MethodSessionList, nil, &list)
		return len(list.Sessions) == 1, ""
	})
	c.input(ch, "typing\r")
	c.waitText(ch, `got:"typing"`)
	select {
	case <-closed:
		t.Skip("the program left sooner than this could look")
	default:
	}
	wantError(t, "removing a worktree a program is still in", other.call(protocol.MethodWorktreeRemove,
		protocol.WorktreeRemoveParams{ProjectID: added.Project.ID, Path: made.Worktree.Path}, nil), protocol.ErrInUse)

	if perr := <-closed; perr != nil {
		t.Fatal(perr)
	}
	other.mustCall(protocol.MethodWorktreeRemove, protocol.WorktreeRemoveParams{ProjectID: added.Project.ID, Path: made.Worktree.Path}, nil)
}

// A client that missed the start of a full-screen program gets its screen
// drawn again once it takes the size.
func TestRepaintAfterAPartialStream(t *testing.T) {
	d := startDaemon(t)
	first := connect(t, d)
	sess := first.createEcho(d)
	ch, _ := first.attach(sess.ID, nil, nil)
	first.waitText(ch, "ready")
	first.input(ch, ptytest.FloodLine+"\r")
	first.waitText(ch, ptytest.FloodDone)
	first.input(ch, ptytest.AltScreenLine+"\r")
	first.waitText(ch, ptytest.AltScreen)
	first.mustCall(protocol.MethodTerminalDetach, protocol.TerminalDetachParams{Channel: ch}, nil)

	late := connect(t, d)
	defer late.checkStreams()
	none := uint64(0)
	ch, _ = late.attach(sess.ID, nil, &none)
	count := func() int {
		kinds, _, _, _, _ := late.snapshot(ch)
		n := 0
		for _, kind := range kinds {
			if kind == "resize" {
				n++
			}
		}
		return n
	}
	poll(t, "the stream to begin", func() (bool, string) {
		kinds, _, _, _, _ := late.snapshot(ch)
		return len(kinds) > 0, ""
	})
	if n := count(); n != 0 {
		t.Fatalf("%d changes of size before the client took it", n)
	}
	late.mustCall(protocol.MethodTerminalResize, protocol.TerminalResizeParams{Channel: ch, Cols: 80, Rows: 24}, nil)
	poll(t, "the size to change for a moment", func() (bool, string) {
		_, _, _, cols, rows := late.snapshot(ch)
		return count() > 0 && cols == 80 && rows == 24, ""
	})
}

func TestLook(t *testing.T) {
	d := startDaemon(t)
	s := &server{}
	repo := newRepo(t, d, "app")
	tw := &treeWatch{root: repo, seen: 7}
	if got := s.look(tw); got == 0 || got == 7 {
		t.Errorf("a worktree looks like %d", got)
	}
	tw.root = filepath.Join(repo, "missing")
	if got := s.look(tw); got != 0 {
		t.Errorf("a worktree that is gone looks like %d", got)
	}
	// Whatever else is wrong with git says nothing about the worktree.
	t.Setenv("PATH", t.TempDir())
	tw.root = repo
	if got := s.look(tw); got != 7 {
		t.Errorf("a worktree git could not look at looks like %d", got)
	}
}
