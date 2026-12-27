//go:build !windows

package userenv

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeShell makes a shell whose start-up files are startup.
func fakeShell(t *testing.T, startup string) string {
	t.Helper()
	shell := filepath.Join(t.TempDir(), "sh with space")
	script := "#!/bin/sh\n" + startup + "\n[ \"$1 $2 $3\" = '-i -l -c' ] || exit 9\neval \"$4\"\necho bye\nexit 3\n"
	if err := os.WriteFile(shell, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return shell
}

func TestAskTheShell(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// It talks, sets things and ends with an error, as some do.
	shell := fakeShell(t, "echo welcome\nexport ADDED='한글 값\nsecond line'")
	env, err := ask(shell, self, os.Environ(), firstLimit)
	if err != nil {
		t.Fatal(err)
	}
	if env["ADDED"].value != "한글 값\nsecond line" || env["PATH"].value != os.Getenv("PATH") {
		t.Errorf("the shell's environment came out as %q", env)
	}
	if _, ok := env["PWD"]; ok {
		t.Error("the shell's own directory was taken over")
	}
	if _, err := ask("/bin/echo", self, nil, firstLimit); err == nil {
		t.Error("a program that is no shell gave an environment")
	}
	if _, err := ask(fakeShell(t, "sleep 60"), self, nil, 100*time.Millisecond); err == nil {
		t.Error("a shell that hangs gave an environment")
	}
}

// Reading again must not pile up what the files add, nor keep what they no
// longer set, nor lose the services the daemon knows.
func TestReadAgain(t *testing.T) {
	rc := filepath.Join(t.TempDir(), "rc")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(rc, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("SHELL", fakeShell(t, ". '"+rc+"'"))
	a := &asker{
		started:  []string{"PATH=/usr/bin:/bin", "XDG_RUNTIME_DIR=/run/mine"},
		services: make(vars),
		limit:    firstLimit,
	}
	read := func() vars {
		t.Helper()
		env, err := a.read()
		if err != nil {
			t.Fatal(err)
		}
		return env
	}
	write("export PATH=/opt/bin:$PATH FOO=1 XDG_RUNTIME_DIR=/run/other SSH_AUTH_SOCK=/tmp/agent.$$")
	first := read()
	second := read()
	if got := second["PATH"].value; got != "/opt/bin:/usr/bin:/bin" || first["PATH"].value != got {
		t.Errorf("PATH is %q, then %q", first["PATH"].value, got)
	}
	if first["SSH_AUTH_SOCK"].value == "" {
		t.Error("the agent the files started was not taken over")
	}
	if v := second["SSH_AUTH_SOCK"]; v != first["SSH_AUTH_SOCK"] {
		t.Errorf("the agent changed from %q to %q", first["SSH_AUTH_SOCK"].value, v.value)
	}
	if v, ok := second["XDG_RUNTIME_DIR"]; ok {
		t.Errorf("a service the daemon knows was replaced with %q", v.value)
	}
	write("export PATH=/opt/bin:$PATH")
	if v, ok := read()["FOO"]; ok {
		t.Errorf("a variable that is no longer set is still %q", v.value)
	}
}

func TestArguments(t *testing.T) {
	for shell, want := range map[string]string{
		"/bin/zsh":            `-i -l -c '/opt/it'\''s/workyd' print-environment`,
		"/opt/bin/fish":       `-i -l -c '/opt/it'\''s/workyd' print-environment`,
		"/bin/tcsh":           `-i -c '/opt/it'\''s/workyd' print-environment`,
		"/usr/local/bin/pwsh": `-Login -Command & '/opt/it''s/workyd' print-environment`,
	} {
		if got := strings.Join(arguments(shell, "/opt/it's/workyd"), " "); got != want {
			t.Errorf("%s: %s\nwant %s", shell, got, want)
		}
	}
	if got := strings.Join(arguments("/bin/nu", "/opt/workyd"), " "); got != "-i -l -c ^'/opt/workyd' print-environment" {
		t.Errorf("nu: %s", got)
	}
}

func TestShell(t *testing.T) {
	t.Setenv("SHELL", "/bin/zsh")
	if got := Shell(); got != "/bin/zsh" {
		t.Errorf("got %q", got)
	}
	t.Setenv("SHELL", "")
	if got := Shell(); !filepath.IsAbs(got) {
		t.Errorf("without SHELL: %q", got)
	}
}
