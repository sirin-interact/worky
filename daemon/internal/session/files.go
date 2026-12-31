package session

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// Files for an agent are in a directory of its session, which package agentview
// removes with the session. Those that go along with the task it starts with are
// there before it is. They wait in a directory of their own, which is removed
// when the daemon starts, as one that belongs to no session.

const (
	waitingFiles = "new"
	maxFiles     = 20
)

// SetFiles sets the directory that has those of the sessions.
func (m *Manager) SetFiles(dir string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.files = dir
}

// uploads returns the directory for files that wait for a session, and makes
// it, or returns "".
func (m *Manager) uploads() string {
	m.mu.Lock()
	dir := m.files
	m.mu.Unlock()
	if dir == "" {
		return ""
	}
	dir = filepath.Join(dir, waitingFiles)
	if os.MkdirAll(dir, 0o700) != nil {
		return ""
	}
	return dir
}

// takeFiles moves the files that go along with a task to the session with an
// ID, and returns the task with their names in it. pictures are those that the
// agent takes as arguments instead. giveBack undoes it when nothing has started.
func (m *Manager) takeFiles(id string, p protocol.SessionCreateParams) (task *string, pictures []string, giveBack func(), perr *protocol.Error) {
	giveBack = func() {}
	if len(p.Files) == 0 {
		return p.Task, nil, giveBack, nil
	}
	from := m.uploads()
	switch {
	case from == "":
		return nil, nil, nil, protocolError(protocol.ErrInvalidRequest, "files cannot be sent here")
	case p.Task == nil || len(p.Command) == 0:
		return nil, nil, nil, protocolError(protocol.ErrInvalidRequest, "files need a task to go along with")
	case len(p.Files) > maxFiles:
		return nil, nil, nil, protocolError(protocol.ErrInvalidRequest, "more than %d files", maxFiles)
	}
	// All of them before the first is moved.
	for _, path := range p.Files {
		if !filepath.IsAbs(path) || filepath.Dir(filepath.Clean(path)) != from || strings.ContainsAny(path, "\"\r\n\x00") {
			return nil, nil, nil, protocolError(protocol.ErrInvalidRequest, "%q was not uploaded for a task", path)
		}
		if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
			return nil, nil, nil, protocolError(protocol.ErrNotFound, "%s is gone. Attach it again", filepath.Base(path))
		}
	}
	to := filepath.Join(filepath.Dir(from), id)
	var moved []string
	giveBack = func() {
		for _, path := range moved {
			_ = os.Rename(path, filepath.Join(from, filepath.Base(path)))
		}
		_ = os.Remove(to)
	}
	err := os.MkdirAll(to, 0o700)
	for _, path := range p.Files {
		path = filepath.Clean(path)
		at := filepath.Join(to, filepath.Base(path))
		if err = errors.Join(err, os.Rename(path, at)); err != nil {
			giveBack()
			return nil, nil, nil, protocolError(protocol.ErrIO, "%v", err)
		}
		moved = append(moved, at)
	}
	text, agent := strings.TrimSpace(*p.Task), AgentOf(p.Command[0])
	for _, path := range moved {
		switch {
		case agent == protocol.AgentClaude && strings.ContainsAny(path, " \t"):
			text += ` @"` + path + `"`
		case agent == protocol.AgentClaude:
			text += " @" + path
		// Codex takes a comma for the end of a name. Without a word there has to
		// be something that it can begin with.
		case agent == protocol.AgentCodex && strings.TrimSpace(*p.Task) != "" && isPicture(path) && !strings.Contains(path, ","):
			pictures = append(pictures, path)
		default:
			text += "\n" + path
		}
	}
	text = strings.TrimSpace(text)
	return &text, pictures, giveBack, nil
}

// isPicture tells the pictures that Codex shows to its model.
func isPicture(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return true
	}
	return false
}
