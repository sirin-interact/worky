// Package codextest is a stand-in for Codex. It has a server, codex app-server,
// that tells its clients what Codex 0.180.0 does, and a terminal that shows it
// with codex --remote, or does without one. Whatever it says is invented. See
// scripts.go for what it can be told.
package codextest

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Version is the Codex that this behaves like.
const Version = "0.180.0"

const (
	// EnvSpeed makes everything go faster by this factor.
	EnvSpeed = "WORKY_STANDIN_SPEED"
	// EnvLike has it behave like another Codex: one of the words below, or a
	// version.
	EnvLike = "WORKY_STANDIN_LIKE"
)

const (
	Old     = "old"     // that does not know the arguments of the server
	Lacks   = "lacks"   // a method
	Hangs   = "hangs"   // instead of listening
	Breaks  = "breaks"  // at its start
	Ports   = "ports"   // which it listens on, but not on sockets
	Nobody  = "nobody"  // is signed in to it
	Bare    = "bare"    // without a sandbox that is set up, on Windows
	Replays = "replays" // to who joins what still runs from turns that are over, which 0.180.0 does not
)

type object = map[string]any

func speed() float64 {
	if v, err := strconv.ParseFloat(os.Getenv(EnvSpeed), 64); err == nil && v > 0 {
		return v
	}
	return 1
}

func after(d time.Duration) <-chan time.Time { return time.After(time.Duration(float64(d) / speed())) }

func version() string {
	if like := os.Getenv(EnvLike); strings.Contains(like, ".") {
		return like
	}
	return Version
}

func home() string { return os.Getenv("CODEX_HOME") }

// Main runs the stand-in and returns its exit code.
func Main(args []string) int {
	if slices.Contains(args, "--version") {
		fmt.Println("codex-cli " + version())
		return 0
	}
	if slices.Contains(args, "--help-scripts") {
		for _, word := range Words() {
			fmt.Printf("%-12s %s\n", word, Script[word])
		}
		return 0
	}
	if home() == "" {
		// Never the directory of a real one.
		fmt.Fprintln(os.Stderr, "the stand-in needs CODEX_HOME")
		return 1
	}
	if len(args) > 0 && args[0] == "app-server" {
		return serve(args[1:])
	}
	return show(args)
}

// config is what the stand-in keeps of config.toml, as JSON beside it.
type config struct {
	Projects map[string]map[string]string `json:"projects"`
	// Hooks has the terminal ask about new hooks before it opens a conversation.
	Hooks bool `json:"hooks,omitempty"`
	// Fails is how many of the next starts of the server fail. See crash.
	Fails int `json:"fails,omitempty"`
}

func configFile() string { return filepath.Join(home(), "standin.json") }

func readConfig() (c config) {
	if data, err := os.ReadFile(configFile()); err == nil {
		_ = json.Unmarshal(data, &c)
	}
	if c.Projects == nil {
		c.Projects = make(map[string]map[string]string)
	}
	return c
}

func (c config) write() error {
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return os.WriteFile(configFile(), data, 0o600)
}

// Trust notes that a folder is trusted, as its user would have before.
func Trust(home, folder string) error {
	old := os.Getenv("CODEX_HOME")
	_ = os.Setenv("CODEX_HOME", home)
	defer func() { _ = os.Setenv("CODEX_HOME", old) }()
	c := readConfig()
	c.Projects[folder] = map[string]string{"trust_level": "trusted"}
	return c.write()
}

// AskAboutHooks has the terminal show something of its own before it opens a
// conversation.
func AskAboutHooks(home string) error {
	old := os.Getenv("CODEX_HOME")
	_ = os.Setenv("CODEX_HOME", home)
	defer func() { _ = os.Setenv("CODEX_HOME", old) }()
	c := readConfig()
	c.Hooks = true
	return c.write()
}

// Trusted reports whether a folder is.
func Trusted(home, folder string) bool {
	data, _ := os.ReadFile(filepath.Join(home, "standin.json"))
	var c config
	_ = json.Unmarshal(data, &c)
	return c.Projects[folder]["trust_level"] == "trusted"
}

func option(args []string, name string) string {
	for i, arg := range args {
		if arg == name && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

func modelOf(args []string) string {
	return cmp.Or(option(args, "-m"), option(args, "--model"), "gpt-6-luna")
}
