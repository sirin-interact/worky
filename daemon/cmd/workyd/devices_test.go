package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/device"
	"github.com/sirin-interact/worky/daemon/internal/peer"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// output is what a command prints, for a test that reads along.
type output struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.Write(p)
}

func (o *output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.String()
}

func await(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("never happened: " + what)
		}
	}
}

func TestLinkAndDevices(t *testing.T) {
	dir := t.TempDir()
	flags := []string{"-config-dir", dir}
	if err := linkDevice(flags, new(output), false); err == nil {
		t.Error("there is a link without a daemon")
	}
	// Services that were installed with -share still start, and are open to
	// nobody by that.
	o, err := parseOptions(append(flags, "-addr", "127.0.0.1:0", "-team-share", "none", "-relay", "none", "-share", "tailscale"), new(output))
	if err != nil {
		t.Fatal(err)
	}
	// What an earlier version was told in the app does not count any more.
	if err := os.WriteFile(filepath.Join(dir, "network.json"), []byte(`{"interfaces":["tailscale"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx, o) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	await(t, "the daemon answers", func() bool { return status(flags, new(output)) == nil })
	log, err := os.ReadFile(filepath.Join(dir, logName))
	if err != nil || !strings.Contains(string(log), "-share does nothing") || !strings.Contains(string(log), "workyd link") || strings.Contains(string(log), "msg=shared") {
		t.Errorf("the log says\n%s\n%v", log, err)
	}

	port, err := peer.New(peer.Options{File: filepath.Join(t.TempDir(), "identity.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer port.Close()
	laptop, err := device.Open(device.Options{File: filepath.Join(t.TempDir(), "devices.json"), Port: port, Name: "My laptop"})
	if err != nil {
		t.Fatal(err)
	}
	defer laptop.Close()

	var said output
	linked := make(chan error, 1)
	go func() { linked <- linkDevice(flags, &said, true) }()
	pattern := regexp.MustCompile(`(?m)^worky://device/\S+$`)
	await(t, "the link is printed", func() bool { return pattern.MatchString(said.String()) && strings.Contains(said.String(), "Waiting") })
	if !strings.Contains(said.String(), "\x1b[38;5;16;48;5;231m") {
		t.Error("there is no QR code")
	}
	select {
	case err := <-linked:
		t.Fatalf("it does not wait: %v", err)
	default:
	}
	if _, perr := laptop.Connect(t.Context(), protocol.DeviceLinkParams{Link: pattern.FindString(said.String())}); perr != nil {
		t.Fatal(perr)
	}
	if err := <-linked; err != nil || !strings.HasSuffix(said.String(), "My laptop has connected.\n") {
		t.Errorf("%v, after\n%s", err, said.String())
	}

	// Another link ends the one that a command waits for.
	var first, second output
	go func() { linked <- linkDevice(flags, &first, false) }()
	await(t, "the first link", func() bool { return strings.Contains(first.String(), "Waiting") })
	other := make(chan error, 1)
	go func() { other <- linkDevice(flags, &second, false) }()
	if err := <-linked; err == nil || !strings.Contains(err.Error(), "has ended") {
		t.Errorf("the first command ends with %v", err)
	}
	await(t, "the second link", func() bool { return strings.Contains(second.String(), "Waiting") })
	if strings.Contains(second.String(), "\x1b") {
		t.Error("colours for something that does not take them")
	}

	var list output
	if err := devices(flags, &list); err != nil || !strings.Contains(list.String(), port.ID()) || !strings.Contains(list.String(), "My laptop") {
		t.Errorf("the devices are\n%s\n%v", list.String(), err)
	}
	for _, args := range [][]string{{"remove"}, {"rename", "x"}, {"remove", "Nobody"}} {
		if err := devices(append(args[:1:1], append(flags, args[1:]...)...), new(output)); err == nil {
			t.Errorf("devices %v went through", args)
		}
	}
	if err := devices(append([]string{"remove"}, append(flags, "My", "laptop")...), &list); err != nil || !strings.HasSuffix(list.String(), "My laptop cannot come in any more\n") {
		t.Errorf("%v, after\n%s", err, list.String())
	}
	if err := <-other; err == nil {
		t.Error("a link outlived the removal")
	}
	if _, perr := laptop.Dial(t.Context(), laptop.List().Known[0].ID); perr == nil {
		t.Error("the laptop still gets in")
	}
	var state output
	if err := status(flags, &state); err != nil || strings.Contains(state.String(), "devices") || strings.Contains(state.String(), "shared") {
		t.Errorf("status says\n%s\n%v", state.String(), err)
	}
}

func TestDrawQR(t *testing.T) {
	lines := strings.Split(strings.TrimSuffix(drawQR([]string{"101", "010", "111"}), "\n"), "\n")
	const begin, end = "\x1b[38;5;16;48;5;231m", "\x1b[0m"
	want := []string{"           ", "           ", "    ▀▄▀    ", "    ▀▀▀    ", "           ", "           "}
	if len(lines) != len(want) {
		t.Fatalf("%d lines", len(lines))
	}
	for i, line := range lines {
		if line != begin+want[i]+end {
			t.Errorf("line %d is %q", i, line)
		}
	}
}
