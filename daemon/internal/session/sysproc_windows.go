package session

import (
	"os"
	"syscall"
)

// sysProcAttr needs nothing on Windows: the pseudoconsole is attached when the
// process is created.
func sysProcAttr() *syscall.SysProcAttr {
	return nil
}

// hangup has nothing to do: closing the console tells everyone in it.
func hangup(*os.Process) {}

// kill ends a process. Those it runs in its console end with that.
func kill(p *os.Process) { _ = p.Kill() }
