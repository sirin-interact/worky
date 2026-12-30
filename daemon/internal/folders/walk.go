package folders

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

const readers = 4

// place is a folder that is still to be opened. Those of one folder share the
// path to it, because there can be many.
type place struct {
	dir, name string
	depth     int
}

func (p place) path() string {
	if p.name == "" {
		return p.dir
	}
	return filepath.Join(p.dir, p.name)
}

// walk goes through folders, everything on one level before the next. What is
// looked for is seldom deep down, and a name is seen when the folder above it is
// read. The functions are called by several goroutines.
type walk struct {
	limits limits
	disks  disks
	// skip tells the folders that are neither looked at nor opened.
	skip func(dir, name string) bool
	// seen, if set, is called for every other folder.
	seen func(path string, depth int)
	// repo, if set, is called for every checkout that is come across. None is
	// gone into: what is in there belongs to it.
	repo func(path string)

	mu      sync.Mutex
	more    *sync.Cond
	waiting []place // the first to come is the next
	busy    int
	folders int
	entries int
	cut     bool
}

// run goes through what is below the folders in starts, one after the other. It
// reports whether it had to leave something out. A folder is gone into once.
func (w *walk) run(ctx context.Context, starts []string) (cut bool) {
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-ctx.Done():
		return true
	}
	w.more = sync.NewCond(&w.mu)
	defer context.AfterFunc(ctx, func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.more.Broadcast()
	})()
	skip := w.skip
	w.skip = func(dir, name string) bool {
		if skip(dir, name) {
			return true
		}
		path := filepath.Join(dir, name)
		for _, start := range starts {
			if same(path, start) {
				return true
			}
		}
		return w.disks.away(path)
	}
	for _, start := range starts {
		if start == "" || !w.disks.has(start) {
			continue
		}
		w.waiting = append(w.waiting, place{dir: start})
		var reading sync.WaitGroup
		for range readers {
			reading.Go(func() { w.read(ctx) })
		}
		reading.Wait()
	}
	return w.cut || ctx.Err() != nil
}

// next waits for a folder to open. It returns false when there is nothing left
// to do, or nothing more may be done.
func (w *walk) next(ctx context.Context) (at place, ok bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for {
		if ctx.Err() != nil {
			return at, false
		}
		if len(w.waiting) > 0 {
			break
		}
		if w.busy == 0 {
			return at, false
		}
		w.more.Wait()
	}
	if w.folders >= w.limits.folders || w.entries >= w.limits.entries {
		w.cut, w.waiting = true, nil
		w.more.Broadcast()
		return at, false
	}
	at = w.waiting[0]
	w.waiting[0] = place{}
	w.waiting = w.waiting[1:]
	w.busy++
	w.folders++
	return at, true
}

func (w *walk) read(ctx context.Context) {
	for {
		at, ok := w.next(ctx)
		if !ok {
			return
		}
		path := at.path()
		names, count, over := w.open(ctx, path, at.depth)
		w.mu.Lock()
		w.busy--
		w.entries += count
		w.cut = w.cut || over
		for _, name := range names {
			if len(w.waiting) >= w.limits.waiting {
				w.cut = true
				break
			}
			w.waiting = append(w.waiting, place{dir: path, name: name, depth: at.depth + 1})
		}
		w.more.Broadcast()
		w.mu.Unlock()
	}
}

// open reads a folder. It returns the names of the ones in it that are to be
// opened, and how many entries it has read.
func (w *walk) open(ctx context.Context, path string, depth int) (names []string, count int, over bool) {
	first := true
	readFolder(path, func(entries []fs.DirEntry) bool {
		if ctx.Err() != nil {
			return false
		}
		if first && depth > 0 && isCheckout(path, entries) {
			if w.repo != nil {
				w.repo(path)
			}
			return false
		}
		first = false
		count += len(entries)
		for _, entry := range entries {
			// A link is no folder, wherever it leads to.
			if !entry.Type().IsDir() || shut(path, entry) || w.skip(path, entry.Name()) {
				continue
			}
			if w.seen != nil {
				w.seen(filepath.Join(path, entry.Name()), depth+1)
			}
			if entry.Name()[0] == '.' {
				continue // where programs keep their own things
			}
			if depth+1 >= w.limits.depth {
				continue
			}
			if len(names) >= w.limits.waiting {
				over = true
				continue
			}
			names = append(names, entry.Name())
		}
		if count >= w.limits.entries {
			over = true
			return false
		}
		return true
	})
	return names, count, over
}

// isCheckout tells a folder that belongs to Git by its first entries. In a large
// one what tells it can be further down.
func isCheckout(path string, entries []fs.DirEntry) bool {
	bare := 0
	for _, entry := range entries {
		switch entry.Name() {
		case ".git":
			return true
		case "HEAD", "objects", "refs":
			bare++
		}
	}
	if len(entries) == piece {
		if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil {
			return true
		}
	}
	return bare == 3
}
