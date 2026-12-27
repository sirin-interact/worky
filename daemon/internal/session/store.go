package session

import (
	"errors"
	"log/slog"
	"os"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/statefile"
	"github.com/sirin-interact/worky/daemon/internal/termlog"
)

// The sessions are kept in a file, so that they are still listed, and can be
// started again, after the daemon or its machine went down. Their processes
// and their output are gone by then.

const (
	// A client may hold on to its place in a session's output while the
	// daemon restarts. That place must not be taken for one in what the
	// session puts out afterwards. So the file has an offset the output has
	// not reached, and the log of a restored session starts from there. It
	// is moved on, this many bytes at a time, before the output gets to it.
	offsetReserve = 1 << 30
)

// How long changes are collected before the file is written. Tests lower it.
var saveDelay = time.Second

// stored is the part of a session that is kept.
type stored struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Cwd        string            `json:"cwd"`
	Command    []string          `json:"command"`
	Shell      bool              `json:"shell,omitempty"` // Command is the default shell
	Env        map[string]string `json:"env,omitempty"`
	Cols       int               `json:"cols"`
	Rows       int               `json:"rows"`
	ExitCode   *int              `json:"exitCode,omitempty"`
	CreatedAt  string            `json:"createdAt"`
	Title      string            `json:"title,omitempty"`
	ActivityAt string            `json:"activityAt"`
	Offset     uint64            `json:"offset"`
}

type storedFile struct {
	Sessions []stored `json:"sessions"`
}

// Open returns a Manager with the sessions saved in file, all of them exited.
func Open(file string, logOptions termlog.Options) (*Manager, error) {
	m := NewManager(logOptions)
	m.file = file

	var saved storedFile
	if err := statefile.Read(file, &saved); err != nil {
		if !errors.Is(err, statefile.ErrBroken) {
			return nil, err
		}
		// Losing the list is bad, and a daemon that does not start is worse.
		slog.Error("the list of sessions cannot be read and is put aside", "err", err)
		if err := os.Rename(file, file+".bad"); err != nil {
			return nil, err
		}
		saved = storedFile{}
	}
	for _, st := range saved.Sessions {
		if st.ID == "" || !validSize(st.Cols, st.Rows) || len(st.Command) == 0 {
			continue
		}
		s := m.restore(st)
		m.sessions[st.ID] = s
		m.order = append(m.order, s)
	}
	if len(m.order) > 0 {
		// The offsets reserved for them now are past the ones in the file.
		m.save()
	}
	return m, nil
}

func (m *Manager) restore(st stored) *Session {
	logOptions := m.logOptions
	logOptions.Cols, logOptions.Rows, logOptions.Start = uint16(st.Cols), uint16(st.Rows), st.Offset
	s := &Session{
		mgr:      m,
		Log:      termlog.New(logOptions),
		spec:     spec{cwd: st.Cwd, env: st.Env},
		task:     taskOf(st.Title),
		ended:    make(chan struct{}),
		reserved: st.Offset + offsetReserve,
		info: protocol.Session{
			ID:         st.ID,
			Name:       st.Name,
			Cwd:        st.Cwd,
			Command:    st.Command,
			Status:     protocol.StatusExited,
			ExitCode:   st.ExitCode,
			Cols:       st.Cols,
			Rows:       st.Rows,
			CreatedAt:  st.CreatedAt,
			Title:      st.Title,
			Activity:   protocol.ActivityIdle,
			ActivityAt: st.ActivityAt,
		},
	}
	if !st.Shell {
		s.spec.command = st.Command
	}
	return s
}

func (s *Session) stored() stored {
	s.mu.Lock()
	defer s.mu.Unlock()
	return stored{
		ID: s.info.ID, Name: s.info.Name, Cwd: s.info.Cwd,
		Command: s.info.Command, Shell: len(s.spec.command) == 0, Env: s.spec.env,
		Cols: s.info.Cols, Rows: s.info.Rows, ExitCode: s.info.ExitCode,
		CreatedAt: s.info.CreatedAt, Title: s.info.Title, ActivityAt: s.info.ActivityAt,
		Offset: s.reserved,
	}
}

// reserveOffsets moves the reserved offset on when the log has come near it.
// It reports whether the file has to be written before the output goes on. The
// caller holds s.mu.
func (s *Session) reserveOffsets() bool {
	head := s.Log.Head()
	if head+offsetReserve/2 <= s.reserved {
		return false
	}
	s.reserved = head + offsetReserve
	return true
}

// save writes the sessions to the file.
func (m *Manager) save() {
	m.saveMu.Lock()
	defer m.saveMu.Unlock()
	if m.file == "" || m.frozen {
		return
	}
	out := storedFile{Sessions: []stored{}}
	for _, s := range m.all() {
		out.Sessions = append(out.Sessions, s.stored())
	}
	if err := statefile.Write(m.file, out); err != nil {
		slog.Error("saving sessions", "err", err)
	}
}

// saveSoon writes the sessions to the file in the background. Calls that come
// while one is waiting are folded into it.
func (m *Manager) saveSoon() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.file == "" || m.saveTimer != nil {
		return
	}
	m.saveTimer = time.AfterFunc(saveDelay, func() {
		m.mu.Lock()
		m.saveTimer = nil
		m.mu.Unlock()
		m.save()
	})
}

// freeze writes the sessions a last time. What happens to them afterwards is
// not saved.
func (m *Manager) freeze() {
	m.save()
	m.saveMu.Lock()
	m.frozen = true
	m.saveMu.Unlock()
}
