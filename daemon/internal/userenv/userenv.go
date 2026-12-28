// Package userenv gives the daemon the environment a terminal would have that
// its user opened just now.
//
// The daemon needs that because everything it runs inherits it. Started by an
// app or as a service, it gets little: on macOS and Linux a PATH without the
// places people install things to. And it runs for weeks, while its user
// installs programs and changes variables.
package userenv

import (
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// Keeper keeps the environment of this process up to date.
type Keeper struct {
	// read returns the user's environment as it is now, or nil when this
	// process has the right one anyway.
	read func() (vars, error)
	// stale reports whether the environment may have changed since the last
	// reading.
	stale func() bool
	// whole is set when what is read replaces what the process was started
	// with, rather than adding to it.
	whole bool
	// extra are directories the search path always has, at its end.
	extra []string

	mu   sync.Mutex
	seen vars // what was read last
}

// variable is one environment variable.
type variable struct{ name, value string }

// vars has variables by their name, folded where case does not matter.
type vars map[string]variable

// Update reads the user's environment and puts it to use.
func (k *Keeper) Update() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.update()
}

// Touch updates the environment if it may be out of date. It is called before
// a program is started.
func (k *Keeper) Touch() {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.stale() {
		k.update()
	}
}

// update does the work of Update. The caller holds k.mu.
func (k *Keeper) update() {
	fresh, err := k.read()
	if err != nil {
		slog.Warn("reading the user's environment", "err", err)
		return
	}
	current := parse(os.Environ())
	if fresh == nil {
		fresh = make(vars)
		if path, ok := current[pathName]; ok {
			fresh[pathName] = path
		}
	}
	if len(k.extra) > 0 {
		path, ok := fresh[pathName]
		if !ok {
			path.name = pathName
		}
		path.value = addPaths(path.value, strings.Join(k.extra, string(filepath.ListSeparator)))
		fresh[pathName] = path
	}
	set, unset := changes(current, k.seen, fresh, k.whole)
	for _, v := range set {
		_ = os.Setenv(v.name, v.value)
	}
	for _, name := range unset {
		_ = os.Unsetenv(name)
	}
	k.seen = fresh
}

// agentDirs returns where agents get installed that is not always in the search
// path: the installer of Claude Code only tells its user to add it.
func agentDirs() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	return []string{filepath.Join(home, ".local", "bin")}
}

// changes returns the variables to set and the names of those to unset.
// current is what the process has, seen what was read the time before, and
// fresh what was read now.
//
// Without whole, a variable the process was started with stays when it
// differs from the user's: whoever started it set it on purpose.
func changes(current, seen, fresh vars, whole bool) (set []variable, unset []string) {
	for key, v := range fresh {
		have, ok := current[key]
		before, known := seen[key]
		switch {
		case ok && have.value == v.value:
		case !ok || whole || (known && have.value == before.value):
			set = append(set, v)
		case key == pathName:
			if joined := addPaths(have.value, v.value); joined != have.value {
				set = append(set, variable{have.name, joined})
			}
		}
	}
	for key, before := range seen {
		have, ok := current[key]
		if _, still := fresh[key]; !still && ok && have.value == before.value {
			unset = append(unset, have.name)
		}
	}
	return set, unset
}

// addPaths returns the search path have, with the directories only more has
// at its end.
func addPaths(have, more string) string {
	in := make(map[string]bool)
	for _, dir := range filepath.SplitList(have) {
		in[fold(filepath.Clean(dir))] = true
	}
	out := have
	for _, dir := range filepath.SplitList(more) {
		if dir == "" || in[fold(filepath.Clean(dir))] {
			continue
		}
		in[fold(filepath.Clean(dir))] = true
		if out != "" {
			out = strings.TrimSuffix(out, string(filepath.ListSeparator)) + string(filepath.ListSeparator)
		}
		out += dir
	}
	return out
}

// fold makes two spellings alike that mean the same on this system.
func fold(name string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(name)
	}
	return name
}

// parse reads a list of name=value.
func parse(entries []string) vars {
	out := make(vars, len(entries))
	for _, entry := range entries {
		// Windows has entries that begin with "=", which are its own.
		if name, value, ok := strings.Cut(entry, "="); ok && name != "" {
			out[fold(name)] = variable{name, value}
		}
	}
	return out
}
