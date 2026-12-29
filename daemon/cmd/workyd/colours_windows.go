package main

import (
	"os"

	"golang.org/x/sys/windows"
)

// takesColours reports whether f is a terminal that knows colours. The older
// console has to be asked for them.
func takesColours(f *os.File) bool {
	handle := windows.Handle(f.Fd())
	var mode uint32
	if windows.GetConsoleMode(handle, &mode) != nil {
		return false
	}
	return windows.SetConsoleMode(handle, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) == nil
}
