package account

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"

	"github.com/BurntSushi/toml"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/statefile"
)

// The directory in an account's own that has what was copied into it last.
const copies = ".worky"

var errOccupied = errors.New("there is something else in its place")

// prepare makes the directory of an account, or brings it up to date with the
// user's own.
func (m *Manager) prepare(a *account) error {
	m.foldersMu.Lock()
	defer m.foldersMu.Unlock()
	home := m.home(a)
	if err := os.MkdirAll(filepath.Join(home, copies), 0o700); err != nil {
		return err
	}
	if a.Agent == protocol.AgentCodex {
		return prepareCodex(home)
	}
	return prepareClaude(home)
}

// isLink reports whether path is a link, of whatever kind the system has.
func isLink(path string) bool {
	_, err := os.Readlink(path)
	return err == nil
}

// shareAll links directories in home to the ones by the same name in own. They
// are made there when they are missing: once an agent has made one in home,
// what it writes there stays with the account.
func shareAll(own, home string, names []string) error {
	for _, name := range names {
		if err := os.MkdirAll(filepath.Join(own, name), 0o700); err != nil {
			return err
		}
		if err := share(filepath.Join(own, name), filepath.Join(home, name)); err != nil {
			return fmt.Errorf("share %s: %w", name, err)
		}
	}
	return nil
}

// share makes path a link to the directory target.
func share(target, path string) error {
	want, err := os.Stat(target)
	if err != nil {
		return err
	}
	have, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	case isLink(path):
		if have, err := os.Stat(path); err == nil && os.SameFile(have, want) {
			return nil
		}
		if err := os.Remove(path); err != nil {
			return err
		}
	case !have.IsDir() || os.Remove(path) != nil: // which only removes an empty one
		return errOccupied
	}
	return link(target, path)
}

// unshared returns the names of what is in home and the user has nowhere else.
// It leaves out the settings.
func unshared(agent protocol.Agent, home string) (only []string) {
	filled := func(name string) bool {
		path := filepath.Join(home, name)
		entries, err := os.ReadDir(path)
		return err == nil && len(entries) > 0 && !isLink(path)
	}
	names, text := claudeShared, "CLAUDE.md"
	if agent == protocol.AgentCodex {
		names, text = codexShared, "AGENTS.md"
	} else {
		skills, _ := os.ReadDir(filepath.Join(home, "skills"))
		for _, skill := range skills {
			if name := filepath.Join("skills", skill.Name()); !notTheUsers(skill.Name()) && filled(name) {
				only = append(only, name)
			}
		}
	}
	for _, name := range names {
		if filled(name) {
			only = append(only, name)
		}
	}
	mine, _ := os.ReadFile(filepath.Join(home, text))
	copied, _ := os.ReadFile(filepath.Join(home, copies, text))
	if len(bytes.TrimSpace(mine)) > 0 && !bytes.Equal(mine, copied) {
		only = append(only, text)
	}
	return only
}

// removeFolder removes the directory of an account. The links go first, and
// one by one: what they lead to is the user's.
func removeFolder(dir string) error {
	// What is gone already, the directory itself or something in it that a
	// program still deletes, is no reason to leave the rest.
	gone := func(err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	err := filepath.WalkDir(dir, func(path string, _ fs.DirEntry, err error) error {
		if err != nil || !isLink(path) {
			return gone(err)
		}
		return gone(os.Remove(path))
	})
	if err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

// format is how a file keeps its values.
type format struct {
	decode func(data []byte) (map[string]any, error)
	encode func(values map[string]any) ([]byte, error)
}

var asJSON = format{
	decode: func(data []byte) (map[string]any, error) {
		values := make(map[string]any)
		data = bytes.TrimPrefix(data, []byte("\uFEFF"))
		// Numbers stay as they are written.
		d := json.NewDecoder(bytes.NewReader(data))
		d.UseNumber()
		err := d.Decode(&values)
		return values, err
	},
	encode: func(values map[string]any) ([]byte, error) {
		var out bytes.Buffer
		e := json.NewEncoder(&out)
		e.SetEscapeHTML(false)
		e.SetIndent("", "  ")
		err := e.Encode(values)
		return out.Bytes(), err
	},
}

var asTOML = format{
	decode: func(data []byte) (map[string]any, error) {
		values := make(map[string]any)
		err := toml.Unmarshal(bytes.TrimPrefix(data, []byte("\uFEFF")), &values)
		return values, err
	},
	encode: func(values map[string]any) ([]byte, error) {
		var out bytes.Buffer
		err := toml.NewEncoder(&out).Encode(values)
		return out.Bytes(), err
	},
}

// copied reports whether a file has been carried over to an account before.
func copied(home, name string) bool {
	_, err := os.Stat(filepath.Join(home, copies, name))
	return err == nil
}

// follow carries over to the account's file what the user has changed in their
// own since the last time. What was changed in the account's file stays. pick
// says which of the user's values are for the account.
func follow(own, home, name string, f format, pick func(map[string]any) map[string]any) error {
	path, base := filepath.Join(home, name), filepath.Join(home, copies, name)
	read := func(path string) (values map[string]any, there bool, err error) {
		data, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) || err == nil && len(bytes.TrimSpace(data)) == 0 {
			return map[string]any{}, false, nil
		}
		if err == nil {
			values, err = f.decode(data)
		}
		if err != nil {
			return nil, false, fmt.Errorf("read %s: %w", path, err)
		}
		return values, true, nil
	}
	mine, have, err := read(path)
	if err != nil {
		return err
	}
	before, had, err := read(base)
	if err != nil || !have {
		// Without it, what the account has counts as its own. And an account
		// that has nothing gets everything.
		before, had = map[string]any{}, false
	}
	theirs, there, err := read(own)
	if err != nil {
		return err
	}
	if !there && !had {
		return nil
	}
	if pick != nil {
		theirs = pick(theirs)
	}
	if had && reflect.DeepEqual(before, theirs) {
		return nil
	}
	write := func(path string, values map[string]any) error {
		data, err := f.encode(values)
		if err != nil {
			return err
		}
		return statefile.Replace(path, data)
	}
	if merged := merge(before, theirs, mine); !reflect.DeepEqual(merged, mine) {
		if err := write(path, merged); err != nil {
			return err
		}
	}
	return write(base, theirs)
}

// merge returns mine with the changes from before to theirs, except where mine
// was changed as well.
func merge(before, theirs, mine map[string]any) map[string]any {
	out := make(map[string]any, len(mine))
	for key, value := range mine {
		out[key] = value
	}
	keys := make(map[string]bool)
	for key := range before {
		keys[key] = true
	}
	for key := range theirs {
		keys[key] = true
	}
	for key := range keys {
		was, had := before[key]
		now, has := theirs[key]
		have, there := mine[key]

		wasMap, _ := was.(map[string]any)
		nowMap, nowIs := now.(map[string]any)
		haveMap, haveIs := have.(map[string]any)
		if haveIs && (nowIs || !has && wasMap != nil) {
			if inner := merge(wasMap, nowMap, haveMap); len(inner) > 0 || has {
				out[key] = inner
			} else {
				delete(out, key)
			}
			continue
		}
		if had != there || !reflect.DeepEqual(was, have) {
			continue
		}
		if has {
			out[key] = now
		} else {
			delete(out, key)
		}
	}
	return out
}

// followText does the same for a file that is a text: the account has the
// user's until one is written for the account.
func followText(theirs []byte, home, name string) error {
	path, base := filepath.Join(home, name), filepath.Join(home, copies, name)
	before, _ := os.ReadFile(base)
	mine, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	same, untouched := bytes.Equal(mine, theirs), mine == nil || bytes.Equal(before, mine)
	if same && bytes.Equal(before, theirs) || !same && !untouched {
		return nil
	}
	// The copy says what the account was given. Were it written without the
	// file, the file would count as the account's own from then on.
	if err := statefile.Replace(path, theirs); err != nil {
		return err
	}
	return statefile.Replace(base, theirs)
}
