package watch

import (
	"runtime"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// Any thread of the process can start a watch, and then wait for something else
// for hours, such as the output of a terminal. Windows does not cancel what a
// thread has asked for while it waits like that.
func TestStopWhileTheThreadThatAddedWaits(t *testing.T) {
	w, err := New()
	if err != nil {
		t.Fatal(err)
	}
	var out, in windows.Handle
	if err := windows.CreatePipe(&out, &in, nil, 0); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	added := make(chan *Watch)
	over := make(chan struct{})
	go func() {
		defer close(over)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		x, err := w.Add(dir, "", func(Change) {})
		if err != nil {
			t.Error(err)
		}
		added <- x
		var n uint32
		_ = windows.ReadFile(out, make([]byte, 1), &n, nil)
	}()
	x := <-added
	time.Sleep(200 * time.Millisecond) // until it waits

	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		if x != nil {
			x.Stop()
		}
	}()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Error("the watch does not stop")
	}
	windows.CloseHandle(in)
	<-over
	windows.CloseHandle(out)
	<-stopped
	w.Close()
}
