package session

import (
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// A session is busy while its process produces output and idle once it has
// been quiet for idleAfter. An agent that stops printing is, as a rule,
// waiting for its user, and that holds for any program, not for one agent.
var idleAfter = 2 * time.Second

const (
	// A program that animates its title is reported at most this often.
	titleEvery = time.Second
	maxTitle   = 256
)

type scanState uint8

const (
	scanGround scanState = iota
	scanEsc              // after ESC
	scanOsc              // after ESC ], up to BEL or ST
	scanOscEsc           // ESC seen inside the string, maybe the start of ST
)

// titleScanner picks the window titles a program sets out of its output: the
// operating system commands 0 and 2. It reads the output and changes nothing.
type titleScanner struct {
	st   scanState
	buf  []byte
	over bool // the string is too long to be a title
}

// write feeds output to the scanner. It returns the last title set in p.
func (t *titleScanner) write(p []byte) (title string, ok bool) {
	for _, b := range p {
		switch t.st {
		case scanGround:
			if b == 0x1b {
				t.st = scanEsc
			}
		case scanEsc:
			switch b {
			case ']':
				t.st = scanOsc
				t.buf = t.buf[:0]
				t.over = false
			case 0x1b:
			default:
				t.st = scanGround
			}
		case scanOsc:
			switch b {
			case 0x07:
				if s, found := t.finish(); found {
					title, ok = s, true
				}
				t.st = scanGround
			case 0x1b:
				t.st = scanOscEsc
			default:
				if len(t.buf) < maxTitle+8 {
					t.buf = append(t.buf, b)
				} else {
					t.over = true
				}
			}
		case scanOscEsc:
			if b == '\\' {
				if s, found := t.finish(); found {
					title, ok = s, true
				}
				t.st = scanGround
			} else if b == ']' {
				// The string was cut off and another one starts.
				t.st = scanOsc
				t.buf = t.buf[:0]
				t.over = false
			} else {
				t.st = scanGround
			}
		}
	}
	return title, ok
}

func (t *titleScanner) finish() (string, bool) {
	if t.over {
		return "", false
	}
	command, text, found := strings.Cut(string(t.buf), ";")
	if !found || (command != "0" && command != "2") {
		return "", false
	}
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(text, ""))
	return strings.TrimSpace(text), true
}

// observe notes output the process just wrote. It reports whether the
// session's activity changed. The caller holds s.mu.
func (s *Session) observe(p []byte) (changed bool) {
	if s.closed {
		return false
	}
	// Windows titles a new console with the path of its program, which says less
	// than what a conversation that goes on was about.
	if title, ok := s.scan.write(p); ok && title != s.info.Title && !(s.spec.resume && filepath.IsAbs(title)) {
		s.info.Title = title
		if s.titleTimer == nil {
			s.titleTimer = time.AfterFunc(titleEvery, s.flushTitle)
		}
	}
	s.quiet.Reset(idleAfter)
	if s.info.Activity == protocol.ActivityBusy || s.info.Status != protocol.StatusRunning {
		return false
	}
	s.setActivity(protocol.ActivityBusy)
	return true
}

// setActivity records a change of activity. The caller holds s.mu.
func (s *Session) setActivity(a protocol.Activity) {
	s.info.Activity = a
	s.info.ActivityAt = time.Now().UTC().Format(time.RFC3339Nano)
}

// goIdle runs when the quiet timer fires.
func (s *Session) goIdle() {
	s.mu.Lock()
	changed := s.settle()
	s.mu.Unlock()

	if changed {
		s.mgr.emitUpdated(s)
	}
}

// settle draws the conclusions from the program's silence, and sets the timer
// again when there are more to come. It reports whether the session changed.
// The caller holds s.mu.
func (s *Session) settle() (changed bool) {
	if s.closed || s.info.Status != protocol.StatusRunning {
		return false
	}
	wrote := s.run.wroteAt()
	if s.info.Activity == protocol.ActivityBusy {
		// The timer may have fired just as more output arrived.
		if left := idleAfter - time.Since(wrote); left > 0 {
			s.quiet.Reset(left)
			return false
		}
		s.setActivity(protocol.ActivityIdle)
		changed = true
	}
	if s.info.State == nil || *s.info.State != protocol.StateWorking {
		return changed
	}
	since := wrote
	if s.reported.After(since) {
		since = s.reported
	}
	if left := lapseAfter - time.Since(since); left > 0 {
		s.quiet.Reset(left)
		return changed
	}
	s.info.State, s.info.StateAt = nil, nil
	return true
}

// flushTitle reports the title once the program has had time to settle on it.
func (s *Session) flushTitle() {
	s.mu.Lock()
	s.titleTimer = nil
	closed := s.closed
	task := taskOf(s.info.Title)
	changed := task != s.task
	s.task = task
	// A shell's title is where it is, not what someone works on.
	worktree := s.info.Worktree
	tell := changed && task != "" && worktree != nil && len(s.spec.command) > 0 && !onlyNames(task, s.info.Command[0])
	s.mu.Unlock()

	if closed {
		return
	}
	s.mgr.emitUpdated(s)
	if changed {
		s.mgr.saveSoon()
	}
	if tell {
		s.mgr.mu.Lock()
		fn := s.mgr.onTitle
		s.mgr.mu.Unlock()
		if fn != nil {
			fn(*worktree, task)
		}
	}
}

// taskOf returns what a title says its program works on, without the symbol
// agents animate in front of it. A path says where a program is, not what it
// does: Windows titles a new console with one.
func taskOf(title string) string {
	if filepath.IsAbs(title) {
		return ""
	}
	return strings.TrimLeftFunc(title, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// onlyNames reports whether a title says no more than which program it is, as
// "Claude Code" does for claude. Agents start out with such a title.
func onlyNames(task, program string) bool {
	name := strings.TrimSuffix(filepath.Base(program), filepath.Ext(program))
	words := strings.Fields(task)
	return len(words) <= 2 && strings.EqualFold(words[0], name)
}

// stopTimers ends the session's timers. The caller holds s.mu.
func (s *Session) stopTimers() {
	if s.quiet != nil {
		s.quiet.Stop()
	}
	if s.holdTimer != nil {
		s.holdTimer.Stop()
	}
	if s.titleTimer != nil {
		s.titleTimer.Stop()
		s.titleTimer = nil
	}
}
