//go:build !windows

package account

import "os"

// link makes path a link to the directory target.
func link(target, path string) error { return os.Symlink(target, path) }
