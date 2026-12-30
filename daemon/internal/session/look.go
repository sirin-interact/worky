package session

import (
	"github.com/sirin-interact/worky/daemon/internal/termlog"
	"github.com/sirin-interact/worky/daemon/internal/vt"
)

// Look follows what a session's terminal shows, while the daemon itself types a
// message or stops a turn there. It is for nothing else, see CONTRIBUTING.md,
// and costs a session nothing where neither happens.
type Look struct {
	log    *termlog.Log
	cursor termlog.Cursor
	screen *vt.Screen
	buf    []byte
}

// Look returns what the terminal shows, from all the output there still is.
func (s *Session) Look() *Look {
	l := &Look{log: s.Log}
	l.open()
	return l
}

func (l *Look) open() {
	start := l.log.Open(nil, nil)
	l.cursor = start.Cursor
	if l.screen = vt.NewScreen(int(start.Cols), int(start.Rows)); l.screen != nil {
		l.screen.Write(start.State)
	}
}

// Screen returns the screen as it is now, or nil when it cannot be told.
func (l *Look) Screen() *vt.Screen {
	const piece = 64 << 10
	for {
		item, ok := l.log.Next(&l.cursor, l.buf, piece)
		if !ok {
			return l.screen
		}
		switch {
		case item.Kind == termlog.Truncated:
			l.open()
		case l.screen == nil:
		case item.Kind == termlog.Resize:
			if !l.screen.Resize(int(item.Cols), int(item.Rows)) {
				l.screen = nil
			}
		default:
			l.buf = item.Data
			l.screen.Write(item.Data)
		}
	}
}
