// Package logfile is where the daemon's log goes when nobody watches its
// standard error, as when the app started it.
package logfile

import (
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"
)

// File is a log file that starts over when it has grown large. The part
// before that stays beside it, with ".1" added to the name.
type File struct {
	path string
	max  int64

	mu   sync.Mutex
	f    *os.File
	size int64
}

// Open opens the log file at path, creating it if it is not there. It is kept
// to about max bytes. What the runtime prints when the daemon crashes goes
// there too.
func Open(path string, max int64) (*File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	l := &File{path: path, max: max}
	if err := l.open(); err != nil {
		return nil, err
	}
	return l, nil
}

// open opens the file for appending. The caller holds l.mu, or is the only
// one to have l.
func (l *File) open() error {
	f, err := os.OpenFile(l.path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	l.f, l.size = f, 0
	if info, err := f.Stat(); err == nil {
		l.size = info.Size()
	}
	_ = debug.SetCrashOutput(f, debug.CrashOptions{})
	return nil
}

// close closes the file. The caller holds l.mu.
func (l *File) close() error {
	if l.f == nil {
		return nil
	}
	// The runtime has its own handle on the file, and on Windows an open file
	// cannot be renamed.
	_ = debug.SetCrashOutput(nil, debug.CrashOptions{})
	err := l.f.Close()
	l.f = nil
	return err
}

// Write appends one entry.
func (l *File) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f != nil && l.size > 0 && l.size+int64(len(p)) > l.max {
		_ = l.close()
		// This fails when another daemon has the file open. It then grows on.
		_ = os.Rename(l.path, l.path+".1")
	}
	if l.f == nil {
		if err := l.open(); err != nil {
			return 0, err
		}
	}
	n, err := l.f.Write(p)
	l.size += int64(n)
	return n, err
}

// Close closes the file.
func (l *File) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.close()
}
