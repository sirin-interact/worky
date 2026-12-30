// Command claude stands in for Claude Code, for tests and for work on the app
// without an account. See package claudetest.
package main

import (
	"os"

	"github.com/sirin-interact/worky/daemon/internal/claudetest"
)

func main() { os.Exit(claudetest.Main(os.Args[1:])) }
