package server

import (
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/files"
	"github.com/sirin-interact/worky/daemon/internal/guard"
	"github.com/sirin-interact/worky/daemon/internal/project"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/search"
	"github.com/sirin-interact/worky/daemon/internal/session"
	"github.com/sirin-interact/worky/daemon/internal/watch"
)

// How long removing a worktree waits for a look into it to end.
const removeWait = 20 * time.Second

// work is a request that runs beside the read loop, because git or a disk
// can take its time. then, when set, runs in the writer after the response
// has been written.
type work func() (result any, then func(), perr *protocol.Error)

// start runs a request beside the read loop. The read loop itself never
// waits: it is also what takes keystrokes and the answers to pings.
func (c *conn) start(id uint64, method string, run work) {
	if c.waiting.Add(1) > maxWaiting {
		c.waiting.Add(-1)
		c.send(protocol.Response{ID: id, Error: protocol.Errorf(protocol.ErrBusy,
			"more than %d requests are waiting", maxWaiting)})
		return
	}
	// A session starts and ends while git or a disk is slow for everything else.
	slots := c.slots
	if strings.HasPrefix(method, "session.") {
		slots = c.sessionSlots
	}
	go func() {
		select {
		case slots <- struct{}{}:
		case <-c.ctx.Done():
			c.waiting.Add(-1)
			return
		}
		if c.ctx.Err() != nil {
			return // nobody waits for it, and who asked may not ask any more
		}
		result, then, perr := guarded(method, run)
		// The slot is kept until the response is on the wire, so a client
		// that does not read cannot make responses pile up.
		written := func() {
			<-slots
			c.waiting.Add(-1)
			if then != nil {
				then()
			}
		}
		if perr != nil {
			c.sendThen(protocol.Response{ID: id, Error: perr}, written)
			return
		}
		c.sendThen(protocol.Response{ID: id, Result: mustMarshal(result)}, written)
	}()
}

// guarded runs work, and answers with an error when it panics. A mistake in
// one request must not take every session on the machine with it.
func guarded(method string, run work) (result any, then func(), perr *protocol.Error) {
	if !guard.Do(method, func() { result, then, perr = run() }) {
		return nil, nil, protocol.Errorf(protocol.ErrInternal, "the daemon ran into a mistake of its own, and wrote it to its log")
	}
	return result, then, perr
}

// answer makes work of a function from params to a result.
func answer[P, R any](req protocol.Request, fn func(P) (R, *protocol.Error)) work {
	return func() (any, func(), *protocol.Error) {
		params, perr := decode[P](req)
		if perr != nil {
			return nil, nil, perr
		}
		result, perr := fn(params)
		if perr != nil {
			return nil, nil, perr
		}
		return result, nil, nil
	}
}

// do makes work of a function that returns nothing but an error.
func do[P any](req protocol.Request, fn func(P) *protocol.Error) work {
	return answer(req, func(params P) (empty, *protocol.Error) { return empty{}, fn(params) })
}

// background returns the work a request asks for, or nil when the request is
// one that dispatch answers in order.
func (c *conn) background(req protocol.Request) work {
	projects, sessions := c.srv.Projects, c.srv.Sessions
	if runs := c.srv.Runs; runs != nil {
		switch req.Method {
		case protocol.MethodRunGet, protocol.MethodRunList, protocol.MethodRunEvents, protocol.MethodCommandGet, protocol.MethodAttemptGet:
			return answer(req, func(q protocol.RunQuery) (any, *protocol.Error) { return runs.Query(req.Method, q) })
		case protocol.MethodRunCreate, protocol.MethodRunExtend, protocol.MethodRunStart, protocol.MethodRunCancel, protocol.MethodRunRelease,
			protocol.MethodTaskRetry, protocol.MethodDecisionResolve, protocol.MethodAttemptReport, protocol.MethodAttemptAsk, protocol.MethodAttemptResolveUnknown:
			return answer(req, func(p protocol.RunCommand) (protocol.RunReceipt, *protocol.Error) {
				return runs.Command(req.Method, c.clientID, p)
			})
		}
	}

	if work := c.startWork(req); work != nil {
		return work
	}
	if work := c.accountWork(req); work != nil {
		return work
	}
	if work := c.teamWork(req); work != nil {
		return work
	}
	if work := c.deviceWork(req); work != nil {
		return work
	}
	if work := c.folderWork(req); work != nil {
		return work
	}
	if work := c.agentWork(req); work != nil {
		return work
	}

	switch req.Method {
	case protocol.MethodDaemonStop:
		return func() (any, func(), *protocol.Error) {
			slog.Info("a client stops the daemon", "remote", c.remote)
			stop := c.srv.Stop
			if stop != nil {
				// The daemon stops once the answer is out. A client that is
				// gone before it has the answer asked all the same.
				go func() {
					<-c.ctx.Done()
					stop()
				}()
			}
			return empty{}, stop, nil
		}

	case protocol.MethodSessionClose:
		// The program gets a moment to finish. It counts as a change to the
		// worktree, for what it did last.
		return c.touches(do(req, func(p protocol.SessionIDParams) *protocol.Error { return sessions.Close(p.SessionID) }))

	case protocol.MethodHostInfo:
		return answer(req, func(empty) (protocol.HostInfo, *protocol.Error) { return sessions.HostInfo(), nil })
	case protocol.MethodUsageCodex:
		return answer(req, func(empty) (protocol.RateLimits, *protocol.Error) { return session.ReadCodex(c.ctx) })
	case protocol.MethodUsageAgy:
		return answer(req, func(empty) (protocol.RateLimits, *protocol.Error) { return session.ReadAgy(c.ctx) })
	case protocol.MethodGitRemote:
		return answer(req, project.Remote)
	case protocol.MethodGitRemoteAdd:
		return c.touches(do(req, project.AddRemote))
	case protocol.MethodGitSync:
		return c.touches(answer(req, func(p protocol.GitSyncParams) (protocol.GitSyncResult, *protocol.Error) {
			return project.Sync(c.ctx, p)
		}))
	case protocol.MethodProjectInspect:
		return answer(req, func(p protocol.ProjectAddParams) (protocol.Repository, *protocol.Error) {
			return project.Inspect(p.Path)
		})
	case protocol.MethodProjectInit:
		return answer(req, func(p protocol.ProjectInitParams) (protocol.ProjectResult, *protocol.Error) {
			item, perr := projects.Init(p)
			return protocol.ProjectResult{Project: item}, perr
		})
	case protocol.MethodProjectClone:
		return answer(req, func(p protocol.ProjectCloneParams) (protocol.ProjectResult, *protocol.Error) {
			item, perr := projects.Clone(c.ctx, p)
			return protocol.ProjectResult{Project: item}, perr
		})
	case protocol.MethodProjectList:
		return answer(req, func(empty) (protocol.ProjectListResult, *protocol.Error) {
			return protocol.ProjectListResult{Projects: projects.List()}, nil
		})
	case protocol.MethodProjectAdd:
		return answer(req, func(p protocol.ProjectAddParams) (protocol.ProjectResult, *protocol.Error) {
			project, perr := projects.Add(p.Path)
			return protocol.ProjectResult{Project: project}, perr
		})
	case protocol.MethodProjectRename:
		return do(req, func(p protocol.ProjectRenameParams) *protocol.Error {
			return projects.Rename(p.ProjectID, p.Name)
		})
	case protocol.MethodProjectRemove:
		return do(req, func(p protocol.ProjectIDParams) *protocol.Error {
			return c.guardRemoval(p.ProjectID, "", func() *protocol.Error { return projects.Remove(p.ProjectID) })
		})

	case protocol.MethodWorktreeCreate:
		return answer(req, func(p protocol.WorktreeCreateParams) (protocol.WorktreeResult, *protocol.Error) {
			worktree, perr := projects.CreateWorktree(p)
			return protocol.WorktreeResult{Worktree: worktree}, perr
		})
	case protocol.MethodWorktreeRename:
		return do(req, func(p protocol.WorktreeRenameParams) *protocol.Error {
			return projects.RenameWorktree(p.ProjectID, p.Path, p.Title)
		})
	case protocol.MethodWorktreeKeep:
		return do(req, func(p protocol.WorktreeKeepParams) *protocol.Error { return projects.KeepWorktree(p.ProjectID, p.Path) })
	case protocol.MethodWorktreeRemove:
		return do(req, func(p protocol.WorktreeRemoveParams) *protocol.Error {
			worktree, perr := projects.FindWorktree(p.ProjectID, p.Path)
			if perr != nil {
				return perr
			}
			c.srv.trees.remove(worktree.Path, removeWait)
			defer c.srv.trees.removeDone(worktree.Path)
			// After the wait, in which a session may have come. One that was
			// not matched to its worktree yet is looked up.
			if sessions.InWorktree(worktree.Path, func(cwd string) bool { return project.Within(worktree.Path, cwd) }) {
				return protocol.Errorf(protocol.ErrInUse, "close the sessions in %q first", worktree.Path)
			}
			return c.guardRemoval(p.ProjectID, worktree.Path, func() *protocol.Error { return projects.RemoveWorktree(p) })
		})

	case protocol.MethodFsRoots:
		return answer(req, func(empty) (protocol.FsRootsResult, *protocol.Error) {
			return files.Roots(), nil
		})
	case protocol.MethodFsList:
		return answer(req, func(p protocol.FsPathParams) (protocol.FsListResult, *protocol.Error) {
			return files.List(p.Path)
		})
	case protocol.MethodFsStat:
		return answer(req, func(p protocol.FsPathParams) (protocol.FsStatResult, *protocol.Error) {
			return files.Stat(p.Path)
		})
	case protocol.MethodFsRead:
		return answer(req, files.Read)
	case protocol.MethodFsSave:
		return c.touches(answer(req, c.uploads.Save))
	case protocol.MethodFsWrite:
		return c.touches(answer(req, files.Write))
	case protocol.MethodFsMkdir:
		return do(req, func(p protocol.FsPathParams) *protocol.Error { return files.Mkdir(p.Path) })
	case protocol.MethodFsRename:
		return c.touches(do(req, func(p protocol.FsRenameParams) *protocol.Error {
			return c.guardRemoval("", p.From, func() *protocol.Error { return files.Rename(p.From, p.To) })
		}))
	case protocol.MethodFsRemove:
		return c.touches(do(req, func(p protocol.FsRemoveParams) *protocol.Error {
			return c.guardRemoval("", p.Path, func() *protocol.Error { return files.Remove(p.Path, p.Recursive) })
		}))

	case protocol.MethodFsSearch:
		// A search ends with the connection that asked for it.
		return answer(req, func(p protocol.FsSearchParams) (protocol.FsSearchResult, *protocol.Error) {
			return search.Search(c.ctx, p)
		})

	case protocol.MethodGitStatus:
		return answer(req, func(p protocol.GitPathParams) (protocol.GitStatusResult, *protocol.Error) {
			return project.Status(p.Path)
		})
	case protocol.MethodGitStage:
		return c.touches(do(req, func(p protocol.GitFilesParams) *protocol.Error { return project.Stage(p.Path, p.Files) }))
	case protocol.MethodGitUnstage:
		return c.touches(do(req, func(p protocol.GitFilesParams) *protocol.Error { return project.Unstage(p.Path, p.Files) }))
	case protocol.MethodGitDiscard:
		return c.touches(do(req, func(p protocol.GitFilesParams) *protocol.Error { return project.Discard(p.Path, p.Files) }))
	case protocol.MethodGitCommit:
		return c.touches(answer(req, func(p protocol.GitCommitParams) (protocol.GitCommitResult, *protocol.Error) {
			head, perr := project.Commit(p.Path, p.Message)
			return protocol.GitCommitResult{Head: head}, perr
		}))
	case protocol.MethodGitDiff:
		return answer(req, project.Diff)
	case protocol.MethodGitBranches:
		return answer(req, func(p protocol.GitPathParams) (protocol.GitBranchesResult, *protocol.Error) {
			return project.Branches(p.Path)
		})
	case protocol.MethodGitFetch:
		return c.touches(do(req, func(p protocol.GitPathParams) *protocol.Error { return project.Fetch(p.Path) }))
	case protocol.MethodGitPull:
		return c.touches(do(req, func(p protocol.GitPathParams) *protocol.Error { return project.Pull(p.Path) }))
	case protocol.MethodGitPush:
		return c.touches(do(req, func(p protocol.GitPathParams) *protocol.Error { return project.Push(p.Path) }))

	case protocol.MethodGitWatch:
		return func() (any, func(), *protocol.Error) {
			params, perr := decode[protocol.GitPathParams](req)
			if perr != nil {
				return nil, nil, perr
			}
			tw, perr := c.watchTree(params.Path)
			if perr != nil {
				return nil, nil, perr
			}
			// Followed only from here on, so no event for the watch comes
			// before the response that names it.
			return protocol.GitWatchParams{Watch: tw.id}, func() { go c.followTree(tw) }, nil
		}
	case protocol.MethodGitUnwatch:
		return do(req, func(p protocol.GitWatchParams) *protocol.Error {
			c.mu.Lock()
			tw := c.trees[p.Watch]
			delete(c.trees, p.Watch)
			c.mu.Unlock()
			if tw == nil {
				return protocol.Errorf(protocol.ErrNotFound, "no such watch")
			}
			close(tw.stop)
			return nil
		})

	case protocol.MethodFsWatch:
		return func() (any, func(), *protocol.Error) {
			params, perr := decode[protocol.FsPathParams](req)
			if perr != nil {
				return nil, nil, perr
			}
			dw, perr := c.watchDir(params.Path)
			if perr != nil {
				return nil, nil, perr
			}
			// The client learns the watch's id from the response, so no
			// event for the watch may be sent before it.
			return protocol.FsWatchResult{Watch: dw.id}, func() { c.announce(dw) }, nil
		}
	case protocol.MethodFsUnwatch:
		return do(req, func(p protocol.FsUnwatchParams) *protocol.Error {
			c.mu.Lock()
			dw := c.watches[p.Watch]
			delete(c.watches, p.Watch)
			c.mu.Unlock()
			if dw == nil {
				return protocol.Errorf(protocol.ErrNotFound, "no such watch")
			}
			dw.watch.Stop()
			return nil
		})
	}
	return nil
}

// dirWatch is one directory a client watches. Its fields are guarded by the
// connection's mu.
type dirWatch struct {
	id    uint32
	watch *watch.Watch
	// announced is set once the client has been told the watch's id. Changes
	// seen before that are held.
	announced bool
	held      *watch.Change
}

func (c *conn) watchDir(path string) (*dirWatch, *protocol.Error) {
	path, perr := files.Clean(path)
	if perr != nil {
		return nil, perr
	}
	dw := &dirWatch{}
	// A directory in a worktree is watched through the worktree's own, which
	// is the one directory the daemon then keeps open.
	x, err := c.srv.Watcher.Add(path, c.srv.Projects.WorktreeOf(path), func(change watch.Change) { c.changed(dw, change) })
	if errors.Is(err, watch.ErrNotDir) {
		return nil, protocol.Errorf(protocol.ErrInvalidRequest, "%q is not a directory", path)
	}
	if err != nil {
		return nil, files.Error(err)
	}

	c.mu.Lock()
	over := c.watches == nil
	if !over {
		dw.id, dw.watch = c.nextWatch, x
		c.nextWatch++
		c.watches[dw.id] = dw
	}
	c.mu.Unlock()
	if over {
		x.Stop()
		return nil, protocol.Errorf(protocol.ErrInternal, "the connection is over")
	}
	return dw, nil
}

// changed passes a change in a watched directory on to the client.
func (c *conn) changed(dw *dirWatch, change watch.Change) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !dw.announced {
		dw.held = merge(dw.held, change)
		return
	}
	if c.watches[dw.id] == dw {
		c.sendChange(dw, change)
	}
}

// announce lets a watch's events through, starting with what was held back.
func (c *conn) announce(dw *dirWatch) {
	c.mu.Lock()
	defer c.mu.Unlock()
	dw.announced = true
	if dw.held != nil && c.watches[dw.id] == dw {
		c.sendChange(dw, *dw.held)
	}
	dw.held = nil
}

func (c *conn) sendChange(dw *dirWatch, change watch.Change) {
	c.send(protocol.Event{Event: protocol.EventFsChanged, Data: mustMarshal(protocol.FsChanged{
		Watch: dw.id, Names: change.Names, Ended: change.Ended,
	})})
}

// merge adds a change to the ones held so far.
func merge(held *watch.Change, change watch.Change) *watch.Change {
	if held == nil {
		return &change
	}
	held.Ended = held.Ended || change.Ended
	if held.Names == nil || change.Names == nil {
		held.Names = nil
		return held
	}
	for _, name := range change.Names {
		if !slices.Contains(held.Names, name) {
			held.Names = append(held.Names, name)
		}
	}
	slices.Sort(held.Names)
	return held
}

// unwatchAll ends every watch when the connection is over.
func (c *conn) unwatchAll() {
	c.mu.Lock()
	watches := c.watches
	// What follows a tree ends with c.ctx.
	c.watches, c.trees = nil, nil
	c.mu.Unlock()
	for _, dw := range watches {
		dw.watch.Stop()
	}
}
