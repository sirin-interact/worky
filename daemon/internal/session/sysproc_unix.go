//go:build !windows

package session

import (
	"os"
	"syscall"
)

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
