package codex

import (
	"testing"
	"time"
)

// SetStartLimit changes how long a session waits for its server.
func SetStartLimit(t *testing.T, d time.Duration) {
	was := startLimit
	startLimit = d
	t.Cleanup(func() { startLimit = was })
}

// SetStartPause changes how long a server waits after a start that failed.
func SetStartPause(t *testing.T, d time.Duration) {
	was := startPause
	startPause = d
	t.Cleanup(func() { startPause = was })
}

// SetResolve changes what follows the links in a path, and how long that may
// take.
func SetResolve(t *testing.T, fn func(string) (string, error), limit time.Duration) {
	was, wasLimit := resolve, resolveLimit
	resolve, resolveLimit = fn, limit
	t.Cleanup(func() { resolve, resolveLimit = was, wasLimit })
}

// Among is what tells whether a folder was decided about.
func Among(known []string, folders ...string) bool { return among(known, folders...) }

// Understand is what a command line comes to.
func Understand(args []string) (server []string, conversation string, ok bool) {
	r, ok := understand(args)
	return r.server, r.conversation, ok
}
