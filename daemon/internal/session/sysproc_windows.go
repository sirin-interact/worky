package session

import (
	"os"
	"os/exec"
	"syscall"
	"time"
)

// drainQuiet is how a console's last output is told: it goes on for as long
// as the console is open.
const drainQuiet = 100 * time.Millisecond

const seesEnd = false

func hideBackgroundWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}

// npm shims pass arguments through cmd. Use a short name when Windows
// provides one. launchCommand checks the result before it is run.
func settingsArgument(path string) string {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return path
	}
	buf := make([]uint16, syscall.MAX_PATH)
	n, err := syscall.GetShortPathName(name, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || n >= uint32(len(buf)) {
		return path
	}
	return syscall.UTF16ToString(buf[:n])
}

// sysProcAttr needs nothing on Windows: the pseudoconsole is attached when the
// process is created.
func sysProcAttr() *syscall.SysProcAttr {
	return nil
}

// hangup has nothing to do: closing the console tells everyone in it.
func hangup(*os.Process) {}

// kill ends a process. Those it runs in its console end with that.
func kill(p *os.Process) { _ = p.Kill() }
