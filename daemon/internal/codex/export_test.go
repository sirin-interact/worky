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

// Understand is what a command line comes to.
func Understand(args []string) (server []string, conversation string, ok bool) {
	r, ok := understand(args)
	return r.server, r.conversation, ok
}
