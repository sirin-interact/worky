//go:build !windows

package project

import (
	"os/exec"
	"syscall"
)

func sysProcAttr() *syscall.SysProcAttr { return nil }

// letFinish has git asked to stop before it is killed. It then removes its
// locks, which would keep everyone from the repository otherwise.
func letFinish(cmd *exec.Cmd) {
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
}
