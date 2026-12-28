//go:build !windows

package userenv

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

const (
	pathName = "PATH"

	// PrintCommand is the argument that makes this program call Print.
	PrintCommand = "print-environment"

	// How long the user's shell may take to start. Some ask a question at
	// times, which nobody would answer here. Someone waits for a program to
	// start when it is asked again.
	firstLimit = 10 * time.Second
	againLimit = 4 * time.Second

	// What the shell's start-up files print themselves is kept out by these.
	begin = "\x00worky-environment-begin\x00"
	end   = "\x00worky-environment-end\x00"
)

var (
	// What belongs to the shell that was asked, and to nobody else.
	shellsOwn = []string{"PWD", "OLDPWD", "SHLVL", "_", "TERM", "COLUMNS", "LINES", "GPG_TTY"}

	// What leads to services that run for the user. Start-up files that
	// start another agent must not cut the daemon off from the one it knows.
	services = []string{"SSH_AUTH_SOCK", "SSH_AGENT_PID", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"}

	// Where people set up their environment, below the home directory and
	// at large. A change to one of them is when the shell is asked again.
	startupFiles = []string{
		".profile", ".bash_profile", ".bash_login", ".bashrc",
		".zshenv", ".zprofile", ".zshrc", ".zlogin",
		".config/fish/config.fish", ".config/fish/conf.d", ".config/fish/fish_variables",
		".config/nushell/env.nu", ".config/nushell/config.nu",
		".config/powershell/profile.ps1", ".config/powershell/Microsoft.PowerShell_profile.ps1",
		"/etc/profile", "/etc/profile.d", "/etc/paths", "/etc/paths.d", "/etc/environment",
	}
)

// New returns a Keeper that asks the user's shell for the variables it sets
// up. When this process was started from a terminal it has them already.
func New() *Keeper {
	if term := os.Getenv("TERM"); term != "" && term != "dumb" {
		return &Keeper{read: func() (vars, error) { return nil, nil }, stale: func() bool { return false }, extra: agentDirs()}
	}
	a := &asker{started: os.Environ(), limit: firstLimit, services: make(vars)}
	return &Keeper{read: a.read, stale: func() bool { return a.changed != lastChange() }, whole: true, extra: agentDirs()}
}

// asker asks the user's shell for its environment.
type asker struct {
	// started is what this process was started with. The shell starts from
	// that each time: from what it said the last time, it would add to PATH
	// what is there already, and keep what its files no longer set.
	started []string
	// services has the ones the start-up files have come up with. The first
	// one stays, even where the files start another each time.
	services vars
	changed  time.Time // the last change to the start-up files
	limit    time.Duration
}

func (a *asker) read() (vars, error) {
	limit := a.limit
	a.changed, a.limit = lastChange(), againLimit
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	from := slices.Clone(a.started)
	for _, v := range a.services {
		from = append(from, v.name+"="+v.value)
	}
	env, err := ask(Shell(), self, from, limit)
	if err != nil {
		return nil, err
	}
	had := parse(a.started)
	for _, name := range services {
		if _, known := had[name]; known {
			delete(env, name)
		} else if first, known := a.services[name]; known {
			env[name] = first
		} else if found, ok := env[name]; ok {
			a.services[name] = found
		}
	}
	return env, nil
}

// lastChange returns when a start-up file was last changed.
func lastChange() time.Time {
	home, _ := os.UserHomeDir()
	var last time.Time
	for _, path := range startupFiles {
		if !filepath.IsAbs(path) {
			path = filepath.Join(home, path)
		}
		if info, err := os.Stat(path); err == nil && info.ModTime().After(last) {
			last = info.ModTime()
		}
	}
	return last
}

// Shell returns the user's shell.
func Shell() string {
	if shell := os.Getenv("SHELL"); shell != "" {
		return shell
	}
	if u, err := user.Current(); err == nil {
		if data, err := os.ReadFile("/etc/passwd"); err == nil {
			for line := range strings.Lines(string(data)) {
				fields := strings.Split(strings.TrimSpace(line), ":")
				if len(fields) == 7 && fields[2] == u.Uid && fields[6] != "" {
					return fields[6]
				}
			}
		}
	}
	return "/bin/sh"
}

// arguments returns what makes shell start the way it does in a terminal and
// run this program, self, with PrintCommand.
func arguments(shell, self string) []string {
	quoted := "'" + strings.ReplaceAll(self, "'", `'\''`) + "' " + PrintCommand
	switch filepath.Base(shell) {
	case "csh", "tcsh":
		return []string{"-i", "-c", quoted} // -l has to stand alone there
	case "nu":
		return []string{"-i", "-l", "-c", "^" + quoted}
	case "pwsh":
		return []string{"-Login", "-Command", "& '" + strings.ReplaceAll(self, "'", "''") + "' " + PrintCommand}
	}
	return []string{"-i", "-l", "-c", quoted}
}

// ask starts shell the way a terminal does, with the environment env, and
// returns the one it sets up. self is this program.
func ask(shell, self string, env []string, limit time.Duration) (vars, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()

	cmd := exec.CommandContext(ctx, shell, arguments(shell, self)...)
	cmd.Env = slices.Clip(env)
	// A session of its own, so that it finds no terminal to talk to and can
	// be ended with all it started.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	}
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()

	// A shell can print what was asked for and still end with an error.
	_, after, found := strings.Cut(out.String(), begin)
	block, _, whole := strings.Cut(after, end)
	if !found || !whole {
		if err == nil {
			err = errors.New("it printed something else")
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return nil, fmt.Errorf("asking %s: %w", shell, err)
	}
	got := parse(strings.Split(block, "\x00"))
	for _, name := range shellsOwn {
		delete(got, name)
	}
	return got, nil
}

// Print writes the environment for ask to read.
func Print() error {
	_, err := os.Stdout.WriteString(begin + strings.Join(os.Environ(), "\x00") + end)
	return err
}
