package project

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// sysProcAttr keeps git from opening a console window when the daemon has
// none of its own.
func sysProcAttr() *syscall.SysProcAttr {
	const createNoWindow = 0x08000000
	return &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}

// letFinish changes nothing: a program without a window cannot be asked to
// stop on Windows.
func letFinish(*exec.Cmd) {}

// runGit runs a git command. The git that is found first is a launcher, and the
// real one goes on when only that is stopped. So both are in a job, which is
// ended when the command has to stop. What a command leaves running on purpose
// when it is done stays.
func runGit(cmd *exec.Cmd) error {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return cmd.Run()
	}
	defer windows.CloseHandle(job)
	cmd.Cancel = func() error {
		_ = windows.TerminateJobObject(job, 1)
		_ = cmd.Process.Kill() // in case it is in no job
		return nil
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	if process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid)); err == nil {
		_ = windows.AssignProcessToJobObject(job, process)
		_ = windows.CloseHandle(process)
	}
	return cmd.Wait()
}
