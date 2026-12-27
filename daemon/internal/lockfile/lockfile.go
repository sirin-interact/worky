// Package lockfile keeps two daemons from using one directory. Each would
// overwrite what the other saved there.
package lockfile

import (
	"errors"
	"os"
	"path/filepath"
)

// ErrHeld is returned when another process holds the lock.
var ErrHeld = errors.New("held by another process")

// Lock is a lock on a file. The system lets go of it when the process ends,
// however that happens.
type Lock struct{ f *os.File }

// Acquire takes the lock at path. The file stays there afterwards, and means
// nothing by itself.
func Acquire(path string) (*Lock, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lock(f); err != nil {
		_ = f.Close()
		return nil, err
	}
	return &Lock{f: f}, nil
}

// Release gives the lock back.
func (l *Lock) Release() error { return l.f.Close() }
