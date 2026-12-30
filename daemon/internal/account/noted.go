package account

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

// The most that is read of a file in which an agent keeps what it knows.
const maxNoted = 64 << 20

// Folders returns the folders that agents remember to have worked in, as they
// have noted them. Of what they keep, the names of these folders are all that is
// read: Claude has them in .claude.json, and Codex in config.toml.
func Folders() []string {
	var folders []string
	if _, state, err := claudeOwn(); err == nil {
		folders = append(folders, claudeFolders(state)...)
	}
	if home, err := codexOwn(); err == nil {
		folders = append(folders, codexFolders(filepath.Join(home, "config.toml"))...)
	}
	return folders
}

func openNoted(path string) (io.ReadCloser, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxNoted {
		return nil, errors.New("not a file to read")
	}
	return os.Open(path)
}

// claudeFolders reads the keys of "projects". The file is gone through bit by
// bit, so that nothing else in it is ever kept.
func claudeFolders(path string) (folders []string) {
	file, err := openNoted(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	d := json.NewDecoder(io.LimitReader(file, maxNoted))
	if start, err := d.Token(); err != nil || start != json.Delim('{') {
		return nil
	}
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return folders
		}
		if key != "projects" {
			if pass(d) != nil {
				return folders
			}
			continue
		}
		if start, err := d.Token(); err != nil || start != json.Delim('{') {
			return folders
		}
		for d.More() {
			folder, err := d.Token()
			if err != nil {
				return folders
			}
			if folder, ok := folder.(string); ok {
				folders = append(folders, folder)
			}
			if pass(d) != nil {
				return folders
			}
		}
		return folders
	}
	return folders
}

// pass goes over one value.
func pass(d *json.Decoder) error {
	for depth := 0; ; {
		token, err := d.Token()
		if err != nil {
			return err
		}
		switch token {
		case json.Delim('{'), json.Delim('['):
			depth++
		case json.Delim('}'), json.Delim(']'):
			depth--
		}
		if depth == 0 {
			return nil
		}
	}
}

func codexFolders(path string) (folders []string) {
	file, err := openNoted(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	var config struct {
		Projects map[string]toml.Primitive `toml:"projects"`
	}
	if _, err := toml.NewDecoder(file).Decode(&config); err != nil {
		return nil
	}
	for folder := range config.Projects {
		folders = append(folders, folder)
	}
	return folders
}
