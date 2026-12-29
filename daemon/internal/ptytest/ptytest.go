// Package ptytest lets a test binary act as the program inside a PTY, so tests
// run the same small program on every platform.
//
// A test package calls RunHelper first thing in TestMain, and starts sessions
// with Command.
package ptytest

import (
	"bufio"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const envMode = "WORKY_PTYTEST_MODE"

// Modes of the helper program.
const (
	// Echo prints "ready", then answers each input line with got:"<line>".
	// The line "exit" ends it with exit code 3.
	Echo = "echo"
	// AskDeviceAttributes sends a primary device attributes query, then
	// behaves like Echo.
	AskDeviceAttributes = "ask-da"
	// PrintReport prints report:<URL>, with the URL it was given to report
	// to, then behaves like Echo.
	PrintReport = "print-report"
	// PrintLogin prints args:<its arguments> and login:<directory:key>, with
	// the last part of Claude's directory and the key in its environment, then
	// behaves like Echo.
	PrintLogin = "print-login"
	// AskCursor asks where the cursor is, then behaves like Echo.
	AskCursor = "ask-cursor"
	// Farewell prints "ready" and does nothing more. When its terminal is
	// taken away it takes a moment, writes the file FarewellFile in its
	// directory and exits.
	Farewell = "farewell"
	// Stubborn prints "ready" and stays, also when its terminal is taken away.
	Stubborn = "stubborn"
)

// FarewellFile is what a helper in the mode Farewell leaves behind.
const FarewellFile = "farewell.txt"

// In every mode the input line FloodLine makes the helper print at least
// FloodSize bytes and then a line holding FloodDone.
const (
	FloodLine = "flood"
	FloodDone = "flood-done"
	FloodSize = 4 << 20
)

// The input line LastWordsLine makes the helper go silent for a moment, print
// LastWords and exit straight away.
const (
	LastWordsLine = "bye"
	LastWords     = "last-words"
)

// An input line that starts with TitlePrefix makes the helper set the window
// title to the rest of it.
const TitlePrefix = "title "

// The input line AltScreenLine makes the helper go to the alternate screen.
const (
	AltScreenLine = "alt"
	AltScreen     = "\x1b[?1049h"
)

// RunHelper turns the process into the helper program when it was started
// through Command. It does not return in that case.
func RunHelper() {
	mode := os.Getenv(envMode)
	if mode == "" {
		return
	}
	if mode == AskDeviceAttributes {
		fmt.Print("\x1b[c")
	}
	if mode == AskCursor {
		fmt.Print("\x1b[6n")
	}
	if mode == Farewell || mode == Stubborn {
		// Windows ends a console with an event that Go turns into SIGTERM.
		hangup := make(chan os.Signal, 1)
		signal.Notify(hangup, syscall.SIGHUP, syscall.SIGTERM)
		go func() {
			<-hangup
			if mode == Farewell {
				time.Sleep(200 * time.Millisecond)
				_ = os.WriteFile(FarewellFile, []byte("bye"), 0o600)
				os.Exit(0)
			}
		}()
	}
	if mode == PrintReport {
		fmt.Printf("report:<%s>\n", os.Getenv("WORKY_REPORT"))
	}
	if mode == PrintLogin {
		fmt.Printf("args:<%s>\n", strings.Join(os.Args[1:], " "))
		fmt.Printf("login:<%s:%s>\n", filepath.Base(os.Getenv("CLAUDE_CONFIG_DIR")), os.Getenv("ANTHROPIC_API_KEY"))
	}
	fmt.Println("ready")
	for mode == Farewell || mode == Stubborn {
		time.Sleep(time.Hour)
	}

	lines := bufio.NewScanner(os.Stdin)
	for lines.Scan() {
		if title, ok := strings.CutPrefix(lines.Text(), TitlePrefix); ok {
			fmt.Printf("\x1b]0;%s\x07", title)
			continue
		}
		switch lines.Text() {
		case "exit":
			os.Exit(3)
		case FloodLine:
			flood()
		case AltScreenLine:
			fmt.Print(AltScreen + "alt\n")
		case LastWordsLine:
			// Silence first, so the words are all the reader has left to
			// collect when the program is gone.
			time.Sleep(300 * time.Millisecond)
			fmt.Println(LastWords)
			os.Exit(0)
		default:
			fmt.Printf("got:%q\n", lines.Text())
		}
	}
	os.Exit(0)
}

// flood prints FloodSize bytes of numbered lines, then FloodDone.
func flood() {
	out := bufio.NewWriterSize(os.Stdout, 64<<10)
	const filler = "the quick brown fox jumps over the lazy dog 0123456789"
	for written, n := 0, 0; written < FloodSize; n++ {
		line := fmt.Sprintf("%08d %s\n", n, filler)
		out.WriteString(line)
		written += len(line)
	}
	out.WriteString(FloodDone + "\n")
	out.Flush()
}

// Command returns the command and environment that run the helper program in
// the given mode.
func Command(mode string) (argv []string, env map[string]string) {
	return []string{os.Args[0]}, map[string]string{envMode: mode}
}
