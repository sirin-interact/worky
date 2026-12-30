//go:build !windows

package folders

import (
	"io/fs"
	"path/filepath"
)

// disks has where file systems are mounted, and which of them are on this
// machine. It is read from what the system notes: to ask one of them could mean
// to wait for another computer.
type disks map[string]bool

// has reports whether a path is on this machine, by its text alone.
func (d disks) has(path string) bool {
	for {
		if here, ok := d[path]; ok {
			return here
		}
		parent := filepath.Dir(path)
		if parent == path {
			return false
		}
		path = parent
	}
}

// away tells the folders in which another machine's are mounted.
func (d disks) away(path string) bool {
	here, ok := d[path]
	return ok && !here
}

func (disks) roots() []string { return []string{"/"} }

func shut(string, fs.DirEntry) bool { return false }

func plain(path string) string { return path }
