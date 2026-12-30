package folders

import (
	"path/filepath"
	"runtime"
	"strings"
)

func set(names ...string) map[string]bool {
	out := make(map[string]bool, len(names))
	for _, name := range names {
		out[name] = true
	}
	return out
}

var (
	// Folders of package managers and tools, wherever they are.
	managed = set("node_modules", "bower_components", "jspm_packages", "site-packages", "dist-packages", "__pycache__", "venv", "virtualenv",
		"pods", "deriveddata", "miniconda3", "anaconda3", "miniforge3", "mambaforge", "scoop", "appdata", "lost+found")

	// The system's own, at the top of a disk. On Windows other users' homes go
	// with it. Where they are, this one's is gone into by itself.
	system = map[string]map[string]bool{
		"windows": set("windows", "windows.old", "program files", "program files (x86)", "programdata", "users", "documents and settings",
			"recovery", "perflogs", "msocache", "config.msi", "system volume information", "onedrivetemp"),
		"linux":  set("bin", "boot", "dev", "etc", "lib", "lib32", "lib64", "libx32", "proc", "run", "sbin", "snap", "sys", "tmp", "usr", "var", "nix", "gnu"),
		"darwin": set("applications", "library", "system", "private", "cores", "bin", "sbin", "usr", "etc", "tmp", "var", "dev", "network", "nix"),
	}[runtime.GOOS]

	// What a system keeps in the user's home. macOS asks the user before a
	// program may look at some of these.
	atHome = map[string]map[string]bool{
		"darwin": set("library", "applications", "pictures", "music", "movies", "public"),
		"linux":  set("snap"),
	}[runtime.GOOS]

	// Folders of package managers by the one they are in.
	managedIn = map[string]map[string]bool{
		"go":  set("pkg"),
		"opt": set("homebrew", "local", "containerd"),
	}
)

// skipped tells the folders that a search does not go into.
func (f *Finder) skipped(dir, name string) bool {
	name = strings.ToLower(name)
	if managed[name] || managedIn[strings.ToLower(filepath.Base(dir))][name] {
		return true
	}
	if filepath.Dir(dir) == dir && (system[name] || name[0] == '$') || atHome[name] && same(dir, f.home) {
		return true
	}
	if runtime.GOOS == "darwin" {
		// These look like files to the user.
		switch filepath.Ext(name) {
		case ".app", ".bundle", ".framework", ".photoslibrary", ".xcodeproj", ".xcworkspace":
			return true
		}
	}
	return false
}
