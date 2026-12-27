package server

import (
	"slices"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/guard"
	"github.com/sirin-interact/worky/daemon/internal/project"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// Nothing tells the daemon that a file somewhere in a worktree has changed:
// watching all of its directories takes too much on some systems. But most
// changes come from a session in the worktree or from a client, and the
// daemon knows about those. It looks after each of them, and now and then
// besides. Tests lower both.
var (
	treeTick = 3 * time.Second
	treeIdle = 15 * time.Second
)

// treeWatch is one worktree whose git status a client follows.
type treeWatch struct {
	id   uint32
	root string
	seen uint64 // the fingerprint the client knows about
	stop chan struct{}
}

// touches makes work also note that git may have something new to say.
func (c *conn) touches(run work) work {
	return func() (any, func(), *protocol.Error) {
		// Also when it failed, because it may have got half way.
		defer c.srv.touched.Add(1)
		return run()
	}
}

func (c *conn) watchTree(path string) (*treeWatch, *protocol.Error) {
	root, perr := project.Root(path)
	if perr != nil {
		return nil, perr
	}
	seen, perr := project.Fingerprint(root)
	if perr != nil {
		return nil, perr
	}
	tw := &treeWatch{root: root, seen: seen, stop: make(chan struct{})}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.trees == nil {
		return nil, protocol.Errorf(protocol.ErrInternal, "the connection is over")
	}
	tw.id = c.nextWatch
	c.nextWatch++
	c.trees[tw.id] = tw
	return tw, nil
}

// wroteIn reports whether a session in the worktree at root has put out
// something after t.
func (s *server) wroteIn(root string, t time.Time) bool {
	sessions := s.Sessions.WroteSince(t)
	if len(sessions) == 0 {
		return false
	}
	worktree := s.Projects.WorktreeOf(root)
	return slices.ContainsFunc(sessions, func(info protocol.Session) bool {
		if worktree == "" {
			// The repository is no project.
			return project.Within(root, info.Cwd)
		}
		return info.Worktree != nil && *info.Worktree == worktree
	})
}

// How many times as long as a look took nobody looks again.
const restAfter = 5

// look returns the fingerprint of a worktree. One that is gone has one too,
// so the client hears of that and of its return. When git only took too long
// this time, nothing is known to have changed.
func (s *server) look(tw *treeWatch) uint64 {
	seen, perr := project.Fingerprint(tw.root)
	switch {
	case perr == nil:
		return seen
	case perr.Code == protocol.ErrNotFound || perr.Code == protocol.ErrNotARepository:
		return 0
	}
	return tw.seen
}

// followTree tells the client when a worktree's status has changed, until the
// watch or the connection ends.
func (c *conn) followTree(tw *treeWatch) {
	ticker := time.NewTicker(treeTick)
	defer ticker.Stop()

	// The first tick looks in any case: something may have happened since
	// the watch began.
	last, touched := time.Time{}, c.srv.touched.Load()
	var rest time.Duration // how long to leave a large repository alone
	for {
		select {
		case <-tw.stop:
			return
		case <-c.ctx.Done():
			return
		case <-ticker.C:
		}
		if time.Since(last) < rest {
			continue
		}
		now := c.srv.touched.Load()
		// What a session does can reach the disk after it wrote about it, so
		// its output is good for two looks.
		if now == touched && time.Since(last) < treeIdle && !c.srv.wroteIn(tw.root, last.Add(-treeTick)) {
			continue
		}
		// A worktree that is being removed is left alone. On Windows a git
		// that runs in it would keep its directory.
		tree := c.srv.Projects.WorktreeOf(tw.root)
		if !c.srv.trees.look(tree) {
			continue
		}
		touched, last = now, time.Now()
		seen := tw.seen
		guard.Do("looking at a worktree", func() { seen = c.srv.look(tw) })
		c.srv.trees.lookDone(tree)
		rest = restAfter * time.Since(last)
		if seen == tw.seen {
			continue
		}
		tw.seen = seen
		c.mu.Lock()
		if c.trees[tw.id] == tw {
			c.send(protocol.Event{Event: protocol.EventGitChanged, Data: mustMarshal(protocol.GitWatchParams{Watch: tw.id})})
		}
		c.mu.Unlock()
	}
}
