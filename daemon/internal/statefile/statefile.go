// Package statefile keeps small pieces of the daemon's state on disk, as
// JSON.
package statefile

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// ErrBroken is returned for a file that can be read but makes no sense.
var ErrBroken = errors.New("the file is broken")

// Read fills v from the file at path. A file that does not exist, or is
// empty, leaves v as it is.
func Read(path string, v any) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil || len(data) == 0 {
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("read %s: %w: %v", path, ErrBroken, err)
	}
	return nil
}

// Load returns what is in the file at path, or a zero T when there is nothing.
// A broken file is put aside, with ".bad" added to its name: losing what was
// in it is bad, and a daemon that does not start is worse.
func Load[T any](path string) (T, error) {
	var v T
	err := Read(path, &v)
	if !errors.Is(err, ErrBroken) {
		return v, err
	}
	slog.Error("a file is broken and is put aside", "err", err)
	var none T
	return none, patiently(func() error { return os.Rename(path, path+".bad") })
}

// Write replaces the file at path with v. The caller makes sure that only one
// Write to a path runs at a time.
func Write(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return Replace(path, data)
}

// Replace does the same with data that is not JSON, or has been made already.
func Replace(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	// Written beside the file and moved over it, so a crash leaves the old
	// contents rather than half of the new ones.
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		// Without this, losing power can leave the new name on an empty file.
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = patiently(func() error { return os.Rename(tmp, path) })
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

// Rename moves a file or a directory.
func Rename(from, to string) error { return patiently(func() error { return os.Rename(from, to) }) }

// Remove deletes the file at path.
func Remove(path string) error { return patiently(func() error { return os.Remove(path) }) }

// patiently changes a file. On Windows that fails while another program, such
// as a virus scanner, has the file open, which does not last.
func patiently(change func() error) error {
	for attempt := 1; ; attempt++ {
		err := change()
		if err == nil || runtime.GOOS != "windows" || attempt == 10 {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
}
