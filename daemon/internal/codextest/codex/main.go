// Command codex stands in for Codex, for tests and for work on the app without
// an account. See package codextest.
package main

import (
	"os"

	"github.com/sirin-interact/worky/daemon/internal/codextest"
)

func main() { os.Exit(codextest.Main(os.Args[1:])) }
