//go:build !windows

package main

import "os"

// takesColours reports whether f is a terminal that knows colours.
func takesColours(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0 && os.Getenv("TERM") != "dumb"
}
