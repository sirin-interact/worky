//go:build !windows

package codex

import "os"

// makePrivate makes a directory that only this user can get at. Codex wants
// that of the place for its socket.
func makePrivate(dir string) error { return os.Mkdir(dir, 0o700) }
