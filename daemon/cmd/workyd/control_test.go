package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCommands(t *testing.T) {
	dir := t.TempDir()
	flags := []string{"-config-dir", dir}
	var out bytes.Buffer

	if err := status(flags, &out); !errors.Is(err, errNotRunning) {
		t.Errorf("status with no daemon: %v", err)
	}
	if err := status([]string{"-config-dir", filepath.Join(dir, "typo")}, &out); !errors.Is(err, errNotRunning) {
		t.Errorf("status in a directory that is not there: %v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Errorf("asking left %v behind, %v", entries, err)
	}
	if err := stop(flags, &out); err != nil {
		t.Errorf("stop with no daemon: %v", err)
	}
	if err := printToken(flags, &out); err == nil {
		t.Error("there is a token before the daemon ever ran")
	}

	o, err := parseOptions(append(flags, "-addr", "127.0.0.1:0", "-token-file", filepath.Join(dir, "elsewhere")), &out)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- run(context.Background(), o) }()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		out.Reset()
		if err = status(flags, &out); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the daemon never answered: %v", err)
		}
	}
	if got := out.String(); !strings.Contains(got, "is running") || !strings.Contains(got, "0 running, 0 ended") || !strings.Contains(got, "127.0.0.1:") {
		t.Errorf("status says:\n%s", got)
	}

	out.Reset()
	if err := printToken(flags, &out); err != nil {
		t.Error(err)
	}
	if want, err := os.ReadFile(filepath.Join(dir, "elsewhere")); err != nil || out.String() != string(want) {
		t.Errorf("the token is %q, want %q, %v", out.String(), want, err)
	}
	// The app reads this file, and leaves a daemon alone that no app has started.
	if data, err := os.ReadFile(filepath.Join(dir, runName)); err != nil || !strings.Contains(string(data), `"service": true`) || !strings.Contains(string(data), `"addr": "127.0.0.1:`) {
		t.Errorf("the daemon wrote %s, %v", data, err)
	}

	out.Reset()
	if err := stop(flags, &out); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("the daemon ended with %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the daemon goes on after stop returned")
	}
	if _, err := os.Stat(filepath.Join(dir, runName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the daemon left its file: %v", err)
	}
	if err := status(append(flags, "extra"), &out); err == nil {
		t.Error("an argument too many went unnoticed")
	}
}

func TestSystemdUnit(t *testing.T) {
	unit := systemdUnit([]string{"/home/me/my $tools/workyd", "-share", "tail$cale", `100%"\`})
	want := `ExecStart="/home/me/my $tools/workyd" "-share" "tail$$cale" "100%%\"\\"` + "\n"
	if !strings.Contains(unit, want) {
		t.Errorf("no line %q in\n%s", want, unit)
	}
}

func TestLaunchdPlist(t *testing.T) {
	plist := launchdPlist([]string{"/Users/me/a & b/workyd", "-share", "<x>"}, "Aqua")
	for _, want := range []string{"<string>/Users/me/a &amp; b/workyd</string>", "<string>&lt;x&gt;</string>", "<string>" + launchdLabel + "</string>", "<string>Aqua</string>"} {
		if !strings.Contains(plist, want) {
			t.Errorf("no %q in\n%s", want, plist)
		}
	}
}

// The service starts in another directory than the one it was installed from.
func TestGivenFlags(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	o, err := parseOptions([]string{"-config-dir", "here", "-share=tailscale", "-team-share=tailscale", "-token-file", "secret"}, new(bytes.Buffer))
	if err != nil {
		t.Fatal(err)
	}
	here, err := filepath.Abs("here")
	if err != nil {
		t.Fatal(err)
	}
	secret, _ := filepath.Abs("secret")
	// -share does nothing. Services that were installed with it start all the
	// same, and new ones do without.
	want := []string{"-config-dir=" + here, "-team-share=tailscale", "-token-file=" + secret}
	if !slices.Equal(o.given, want) {
		t.Errorf("got %q, want %q", o.given, want)
	}
}

func TestFlagErrorsAreSaid(t *testing.T) {
	for _, args := range [][]string{{"-relay", "https://relay.example.com"}, {"extra"}, {"-no-such-flag"}} {
		var said bytes.Buffer
		if _, err := parseOptions(args, &said); err == nil || said.Len() == 0 {
			t.Errorf("%q: %v, and the user reads %q", args, err, said.String())
		}
	}
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(name, "")
	}
	var said bytes.Buffer
	if _, err := parseOptions(nil, &said); err == nil || !strings.Contains(said.String(), "config directory") {
		t.Errorf("without a home: %v, and the user reads %q", err, said.String())
	}
}

func TestServiceArguments(t *testing.T) {
	t.Setenv("WORKY_REPORT", "")
	for _, args := range [][]string{nil, {"start"}, {"install", "-no-such-flag"}, {"uninstall", "now"}, {"restart", "now"}} {
		if err := service(args, new(bytes.Buffer)); err == nil {
			t.Errorf("service %v went through", args)
		}
	}
	// In a session, the command would end with the daemon it replaces.
	t.Setenv("WORKY_REPORT", "http://127.0.0.1:1/v1/report/x")
	for _, args := range [][]string{{"install"}, {"uninstall"}} {
		if err := service(args, new(bytes.Buffer)); err == nil || !strings.Contains(err.Error(), "session") {
			t.Errorf("service %v in a session: %v", args, err)
		}
	}
}
