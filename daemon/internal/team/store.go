package team

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"log/slog"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/statefile"
)

const (
	snapshotName = "list.json"
	journalName  = "journal"
	// What a copy had before its host sent another list altogether.
	beforeName = "before.json"

	// The journal goes into the snapshot when it reaches this size.
	maxJournal = 256 << 10
)

// errDamaged says that a list is on disk and cannot be read. It is not taken
// for an empty one, which would go on to replace every member's copy.
var errDamaged = errors.New("the list cannot be read")

// store keeps a state on disk: a snapshot, and a journal of the deltas since.
// A change is in the journal before anyone hears of it, so that a machine
// that loses power comes back with everything that was agreed to. The files
// stay small, whatever the list goes through.
type store struct {
	*state
	dir string
	// durable has the disk confirm every change. A copy can do without: what
	// it loses it gets again.
	durable bool

	journal *os.File
	written int64
	// gen ties the journal to its snapshot. Lines of a journal from before
	// the snapshot are in the snapshot already.
	gen int64
	// stale says that the journal could not be emptied after a snapshot, so
	// that nothing may be added to it yet.
	stale bool
}

type snapshot struct {
	Gen     int64                 `json:"gen"`
	Epoch   int64                 `json:"epoch"`
	Rev     int64                 `json:"rev"`
	Floor   int64                 `json:"floor"`
	Tombs   []tomb                `json:"tombs"`
	Items   []protocol.TeamItem   `json:"items"`
	Members []protocol.TeamMember `json:"members"`
}

type header struct {
	Gen int64 `json:"gen"`
}

// newEpoch returns the name of a new line of revisions. It fits into a number
// of JavaScript.
func newEpoch() int64 { return rand.Int64N(1<<53-1) + 1 }

// createStore writes a new list to dir.
func createStore(dir string, s *state, durable bool) (*store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	st := &store{state: s, dir: dir, durable: durable}
	if err := st.openJournal(); err != nil {
		return nil, err
	}
	if err := st.compact(); err != nil {
		st.close()
		return nil, err
	}
	return st, nil
}

// openStore reads the list in dir.
func openStore(dir string, durable bool) (*store, error) {
	data, err := os.ReadFile(filepath.Join(dir, snapshotName))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errDamaged, err)
	}
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil || snap.Epoch == 0 {
		return nil, fmt.Errorf("%w: %s is broken: %v", errDamaged, snapshotName, err)
	}
	s := newState()
	s.apply(&protocol.TeamDelta{Epoch: snap.Epoch, Rev: snap.Rev, Reset: true, Items: snap.Items, Members: snap.Members})
	s.floor, s.tombs = snap.Floor, snap.Tombs

	st := &store{state: s, dir: dir, durable: durable, gen: snap.Gen}
	if err := st.openJournal(); err != nil {
		return nil, err
	}
	sound, err := st.replay()
	if err == nil && !sound {
		// The end of the last line is missing after a crash, as a rule. That
		// change was never confirmed. Should it have been more than that,
		// someone may have seen revisions that are gone now, and starts over.
		slog.Warn("a team's journal was cut off", "dir", dir, "rev", st.rev)
		st.epoch = newEpoch()
		err = st.compact()
	}
	if err != nil {
		st.close()
		return nil, err
	}
	return st, nil
}

func (s *store) openJournal() (err error) {
	s.journal, err = os.OpenFile(filepath.Join(s.dir, journalName), os.O_RDWR|os.O_CREATE, 0o600)
	return err
}

func (s *store) close() { _ = s.journal.Close() }

// line frames a value so that half of it is not taken for a whole one.
func line(v any) []byte {
	data := encode(v)
	out := make([]byte, 0, len(data)+10)
	out = fmt.Appendf(out, "%08x ", crc32.ChecksumIEEE(data))
	return append(append(out, data...), '\n')
}

func unline(raw []byte, v any) bool {
	raw, whole := bytes.CutSuffix(raw, []byte{'\n'})
	if !whole || len(raw) < 9 || raw[8] != ' ' {
		return false
	}
	sum, err := strconv.ParseUint(string(raw[:8]), 16, 32)
	return err == nil && crc32.ChecksumIEEE(raw[9:]) == uint32(sum) && json.Unmarshal(raw[9:], v) == nil
}

// replay applies the journal, one line at a time. It reports whether all of it
// could be read. Items are written whole, so the lines after a bad one count.
func (s *store) replay() (sound bool, err error) {
	reader := bufio.NewReaderSize(s.journal, 32<<10)
	sound = true
	for first := true; ; first = false {
		raw, err := reader.ReadBytes('\n')
		if err != nil && err != io.EOF {
			return false, err
		}
		s.written += int64(len(raw))
		if len(raw) == 0 {
			if first {
				// The power went before the first line was on the disk. Without
				// it the changes to come would be taken for older ones.
				return sound, s.restart()
			}
			return sound, nil
		}
		if first {
			var h header
			if !unline(raw, &h) {
				sound = false
			} else if h.Gen != s.gen {
				// The machine went down after the snapshot was written and
				// before the journal was emptied.
				return sound, s.restart()
			}
			continue
		}
		var d protocol.TeamDelta
		if !unline(raw, &d) {
			sound = false
			continue
		}
		if d.Epoch == s.epoch && d.Rev > s.rev && !d.Reset {
			s.apply(&d)
		}
	}
}

// commit makes a change. When it returns an error nothing has changed.
func (s *store) commit(d *protocol.TeamDelta) error {
	if d.Reset {
		return s.replace(d, nil)
	}
	if s.stale {
		if err := s.restart(); err != nil {
			return err
		}
	}
	raw := line(d)
	if _, err := s.journal.WriteAt(raw, s.written); err != nil {
		_ = s.journal.Truncate(s.written)
		return err
	}
	if s.durable {
		if err := s.journal.Sync(); err != nil {
			_ = s.journal.Truncate(s.written)
			return err
		}
	}
	s.written += int64(len(raw))
	s.apply(d)
	if s.written > maxJournal {
		// It is only longer than it should be when this fails.
		if err := s.compact(); err != nil {
			slog.Warn("a team's journal could not be shortened", "dir", s.dir, "err", err)
		}
	}
	return nil
}

// replace takes over another list altogether, with what is known to have been
// removed from it. The one of before is kept once.
func (s *store) replace(d *protocol.TeamDelta, removed []tomb) error {
	if len(s.items) > 0 {
		if err := statefile.Replace(filepath.Join(s.dir, beforeName), encode(s.snapshot())); err != nil {
			return err
		}
	}
	old := s.state
	s.state = newState()
	s.apply(d)
	s.tombs = removed
	if err := s.compact(); err != nil {
		s.state = old
		return err
	}
	return nil
}

func (s *store) snapshot() snapshot {
	all := s.since(0, 0)
	return snapshot{
		Gen: s.gen, Epoch: s.epoch, Rev: s.rev, Floor: s.floor, Tombs: slices.Clone(s.tombs), Items: all.Items, Members: all.Members,
	}
}

// compact writes a new snapshot and empties the journal.
func (s *store) compact() error {
	snap := s.snapshot()
	snap.Gen++
	if err := statefile.Replace(filepath.Join(s.dir, snapshotName), encode(snap)); err != nil {
		return err
	}
	if err := syncDir(s.dir); err != nil {
		return err
	}
	s.gen, s.stale = snap.Gen, true
	return s.restart()
}

// restart empties the journal.
func (s *store) restart() error {
	if err := s.journal.Truncate(0); err != nil {
		return err
	}
	raw := line(header{Gen: s.gen})
	s.written = 0
	if _, err := s.journal.WriteAt(raw, 0); err != nil {
		return err
	}
	if s.durable {
		if err := s.journal.Sync(); err != nil {
			return err
		}
	}
	s.written = int64(len(raw))
	s.stale = false
	return nil
}

// syncDir has the disk confirm that a file got its new name. Windows does that
// by itself.
func syncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
