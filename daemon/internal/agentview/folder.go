package agentview

import (
	"path/filepath"
	"strings"
)

// Folder is where an agent works, under each of its names. A path through a link
// has two, and an agent may use the one that was not asked for.
type Folder []string

// InFolder returns the folder at a path.
func InFolder(path string) Folder {
	f := Folder{path}
	if to, err := filepath.EvalSymlinks(path); err == nil && to != path {
		f = append(f, to)
	}
	return f
}

// Short returns a path as it is written in the folder.
func (f Folder) Short(path string) string {
	if path == "" {
		return ""
	}
	for _, dir := range f {
		if rel, err := filepath.Rel(dir, path); err == nil && filepath.IsAbs(path) && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			path = rel
			break
		}
	}
	return Line(filepath.ToSlash(path))
}
