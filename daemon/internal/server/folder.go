package server

import (
	"context"
	"slices"
	"sync/atomic"

	"github.com/sirin-interact/worky/daemon/internal/account"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// The most folders a client may bring along, as the ones it remembers.
const maxRemembered = 64

// looking is a client's search for folders. It has one at a time: the next one
// ends it, and does not begin before it is over.
type looking struct {
	cancel context.CancelFunc
	begun  atomic.Bool
	done   chan struct{}
}

// folderWork returns the work of a request that finds folders, or nil when it is
// about something else. It is called in the read loop, so that a search ends as
// soon as the client asks for another one, and not when there is a slot for that.
func (c *conn) folderWork(req protocol.Request) work {
	switch req.Method {
	case protocol.MethodFolderRecent:
		return answer(req, func(p protocol.FolderRecentParams) (protocol.FolderListResult, *protocol.Error) {
			if len(p.Also) > maxRemembered {
				return protocol.FolderListResult{}, protocol.Errorf(protocol.ErrInvalidRequest, "more than %d folders", maxRemembered)
			}
			known := func(path string) bool { return c.srv.Projects.ProjectOf(path) != "" }
			return c.srv.Folders().Recent(c.ctx, slices.Concat(p.Also, account.Folders()), known), nil
		})
	case protocol.MethodFolderFind:
		return c.look(func(ctx context.Context) work {
			return answer(req, func(p protocol.FolderFindParams) (protocol.FolderListResult, *protocol.Error) {
				return c.srv.Folders().Find(ctx, p.Query, func(found []protocol.Folder) {
					c.send(protocol.Event{Event: protocol.EventFolderFound, Data: mustMarshal(protocol.FolderFound{Find: p.Find, Folders: found})})
				}), nil
			})
		})
	case protocol.MethodFolderScan:
		return c.look(func(ctx context.Context) work {
			return answer(req, func(p protocol.FolderScanParams) (protocol.FolderListResult, *protocol.Error) {
				return c.srv.Folders().Scan(ctx, p.Path)
			})
		})
	case protocol.MethodFolderStop:
		c.stopLooking()
		return do(req, func(empty) *protocol.Error { return nil })
	}
	return nil
}

func (c *conn) stopLooking() *looking {
	last := c.lastLook
	if last != nil {
		last.cancel()
	}
	return last
}

// look makes work of a search, in place of the one before it.
func (c *conn) look(search func(ctx context.Context) work) work {
	before := c.stopLooking()
	ctx, cancel := context.WithCancel(c.ctx)
	this := &looking{cancel: cancel, done: make(chan struct{})}
	c.lastLook = this
	return func() (any, func(), *protocol.Error) {
		this.begun.Store(true)
		defer close(this.done)
		defer cancel()
		// One that has not begun yet finds out by itself that it is not wanted.
		if before != nil && before.begun.Load() {
			select {
			case <-before.done:
			case <-ctx.Done():
			}
		}
		return search(ctx)()
	}
}
