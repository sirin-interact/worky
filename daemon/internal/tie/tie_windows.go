// Package tie starts programs that do not outlive the daemon, nor leave behind
// what they have started themselves.
package tie

import (
	"fmt"
	"os/exec"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Tie holds a program and all that it runs together, and ends them when this
// process is gone, however that comes.
type Tie struct {
	cmd *exec.Cmd
	job windows.Handle
}

// Start starts a program that ends with this process. The job that the
// processes are in ends with its last handle, and only this process has one.
func Start(cmd *exec.Cmd) (*Tie, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("make a job: %w", err)
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		_ = windows.CloseHandle(job)
		return nil, fmt.Errorf("limit a job: %w", err)
	}
	if err := cmd.Start(); err != nil {
		_ = windows.CloseHandle(job)
		return nil, err
	}
	t := &Tie{cmd: cmd, job: job}
	// What the program starts from here on is in the job as well.
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, process)
		_ = windows.CloseHandle(process)
	}
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = windows.CloseHandle(job)
		return nil, fmt.Errorf("put a program into a job: %w", err)
	}
	return t, nil
}

// Wait returns once the program has ended, with what became of it.
func (t *Tie) Wait() error { return t.cmd.Wait() }

// Cut ends the program and all that it runs. It is called once.
func (t *Tie) Cut() {
	_ = windows.TerminateJobObject(t.job, 1)
	_ = windows.CloseHandle(t.job)
}
