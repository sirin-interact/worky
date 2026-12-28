package userenv

import (
	"os"
	"time"

	"golang.org/x/sys/windows"
)

const (
	pathName = "PATH"

	// PrintCommand is the argument that makes this program call Print.
	PrintCommand = "print-environment"

	// Asking Windows is quick, and still not needed for each of several
	// programs started at once.
	readEvery = 2 * time.Second
)

// New returns a Keeper that reads the variables Windows gives to a program
// the user starts.
func New() *Keeper {
	var last time.Time
	return &Keeper{
		read: func() (vars, error) {
			last = time.Now()
			entries, err := windows.GetCurrentProcessToken().Environ(false)
			if err != nil {
				return nil, err
			}
			return parse(entries), nil
		},
		stale: func() bool { return time.Since(last) >= readEvery },
		extra: agentDirs(),
	}
}

// Shell returns the shell every Windows has.
func Shell() string {
	if comspec := os.Getenv("COMSPEC"); comspec != "" {
		return comspec
	}
	return "cmd.exe"
}

// Print is for the login shells of other systems.
func Print() error { return nil }
