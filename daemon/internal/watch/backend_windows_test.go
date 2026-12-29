package watch

import (
	"runtime"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// The thread adding a project can next be used for a blocking terminal read.
// Removing the project must not wait for the terminal to produce output.
func TestStopWhileCallerReadsPipe(t *testing.T) {
	w := testWatcher(t)
	var in, out windows.Handle
	if err := windows.CreatePipe(&in, &out, nil, 0); err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(in)

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	x, err := w.Add(t.TempDir(), "", func(Change) {})
	if err != nil {
		windows.CloseHandle(out)
		t.Fatal(err)
	}

	// Allow ReadFile to start before requesting cancellation.
	stopped := make(chan struct{})
	time.AfterFunc(50*time.Millisecond, func() {
		x.Stop()
		close(stopped)
	})
	// Release the pipe even if Stop is stuck so the test can clean up.
	result := make(chan bool, 1)
	go func() {
		defer windows.CloseHandle(out)
		select {
		case <-stopped:
			result <- true
		case <-time.After(waitLimit):
			result <- false
		}
	}()
	var buf [1]byte
	var n uint32
	if err := windows.ReadFile(in, buf[:], &n, nil); err != windows.ERROR_BROKEN_PIPE {
		t.Fatalf("reading the closed pipe: %v", err)
	}
	if !<-result {
		t.Error("stopping a watch waited for an unrelated read on the caller's thread")
	}
	<-stopped
}
