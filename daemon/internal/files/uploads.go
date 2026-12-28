package files

import (
	"sync"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

const maxDocument = 8 << 20

// Uploads is owned by one client connection. An interrupted transfer has
// no effect on the original file, even if the client never reconnects.
type Uploads struct {
	mu      sync.Mutex
	pending map[string]*upload
}

type upload struct {
	exclusive bool
	path      string
	expect    *string
	data      []byte
	last      time.Time
}

func sameVersion(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// Save accepts one part at a time. The final reply is the only one with
// a file version. Cap reserved bytes and entries per connection.
func (u *Uploads) Save(p protocol.FsSaveParams) (protocol.FsWriteResult, *protocol.Error) {
	var result protocol.FsWriteResult
	path, perr := Clean(p.Path)
	if perr != nil {
		return result, perr
	}
	if p.Upload == "" || len(p.Upload) > 64 || p.Size <= 0 || p.Size > maxDocument || len(p.Data) == 0 || len(p.Data) > protocol.MaxFileChunk || p.Offset < 0 || p.Offset > p.Size-len(p.Data) {
		return result, protocol.Errorf(protocol.ErrInvalidRequest, "invalid editor upload")
	}
	u.mu.Lock()
	now := time.Now()
	if u.pending == nil {
		u.pending = map[string]*upload{}
	}
	var used int
	for key, entry := range u.pending {
		if now.Sub(entry.last) > 2*time.Minute {
			delete(u.pending, key)
		} else {
			used += cap(entry.data)
		}
	}
	item := u.pending[p.Upload]
	if p.Offset == 0 && item == nil {
		if len(u.pending) >= 8 || used+p.Size > 2*maxDocument {
			u.mu.Unlock()
			return result, protocol.Errorf(protocol.ErrBusy, "too many pending editor uploads")
		}
		item = &upload{exclusive: p.Exclusive, path: path, expect: p.Expect, data: make([]byte, 0, p.Size)}
		u.pending[p.Upload] = item
	}
	if item == nil || item.exclusive != p.Exclusive || item.path != path || p.Size != cap(item.data) || len(item.data) != p.Offset || !sameVersion(item.expect, p.Expect) {
		u.mu.Unlock()
		return result, protocol.Errorf(protocol.ErrConflict, "the editor transfer changed or expired")
	}
	item.data = append(item.data, p.Data...)
	item.last = now
	result.Size = int64(len(item.data))
	done := len(item.data) == p.Size
	if done {
		delete(u.pending, p.Upload)
	}
	u.mu.Unlock()
	if !done {
		return result, nil
	}
	return write(path, protocol.FsWriteParams{Path: path, Data: item.data, Expect: item.expect, Exclusive: item.exclusive})
}
