// Package guard keeps a mistake in one place from ending the daemon, and with
// it every session on the machine.
package guard

import (
	"log/slog"
	"runtime/debug"
)

// Do runs fn and reports whether it came to its end. When it panics instead,
// that goes to the log. what says what fn does.
func Do(what string, fn func()) (ok bool) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("recovered from a panic", "in", what, "panic", r, "stack", string(debug.Stack()))
		}
	}()
	fn()
	return true
}
