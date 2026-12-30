//go:build !windows

package tie

import (
	"os"
	"os/exec"
	"syscall"
)

// Tie holds a program and all that it runs together, and ends them when this
// process is gone, however that comes.
type Tie struct {
	cmd  *exec.Cmd
	line *os.File // held open for as long as the program may run
}

// watch becomes the program, and leaves a shell behind that waits until the
// other end of file 3 is closed, which the system does when this process is
// killed. It then ends the group of both. Before that the program, whose ID is
// $$, has two seconds to end what it runs outside of the group. Linux alone
// could do without the shell, but macOS has nothing like it.
const watch = `{
read -r line; trap '' TERM; kill -TERM 0; n=0
while [ $n -lt 40 ] && kill -0 $$; do sleep .05; n=$((n+1)); done
kill -KILL 0
} <&3 >/dev/null 2>&1 & exec 3<&- "$@"`

// Start starts a program that ends with this process.
func Start(cmd *exec.Cmd) (*Tie, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	cmd.Args = append([]string{"/bin/sh", "-c", watch, "sh", cmd.Path}, cmd.Args[1:]...)
	cmd.Path, cmd.ExtraFiles = "/bin/sh", []*os.File{r}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		_ = w.Close()
		return nil, err
	}
	return &Tie{cmd: cmd, line: w}, nil
}

// Wait returns once the program has ended, with what became of it.
func (t *Tie) Wait() error { return t.cmd.Wait() }

// Cut ends the program and all that it runs. It is called once.
func (t *Tie) Cut() { _ = t.line.Close() }
