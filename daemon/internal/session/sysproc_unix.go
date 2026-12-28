//go:build !windows

package session

import (
	"os"
	"os/exec"
	"syscall"
	"time"
)

// drainQuiet is long, because it only matters when something holds on to the
// terminal of a process that is gone.
const drainQuiet = time.Second

// seesEnd says that reading ends when nobody uses the terminal any more.
const seesEnd = true

func settingsArgument(path string) string { return path }

func hideBackgroundWindow(_ *exec.Cmd) {}

// sysProcAttr makes the child the leader of a new session with the PTY as its
// controlling terminal, so job control and signals from the keyboard work.
func sysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true, Setctty: true}
}

// hangup tells a process and its group that their terminal is gone. A shell
// passes it on to its jobs. Closing the terminal would do that too, but only
// once nobody reads from it any more.
func hangup(p *os.Process) {
	_ = syscall.Kill(-p.Pid, syscall.SIGHUP)
	_ = syscall.Kill(-p.Pid, syscall.SIGCONT)
}

// kill ends a process and the ones it runs in its group.
func kill(p *os.Process) {
	_ = syscall.Kill(-p.Pid, syscall.SIGKILL)
	_ = p.Kill()
}
