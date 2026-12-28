package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

func TestDirectTask(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	const prompt = "check this & keep it literal"
	params, runCommand, err := arguments("task", []string{"codex", prompt})
	if err != nil || runCommand {
		t.Fatalf("unexpected run command or error: %v, %v", runCommand, err)
	}
	p := params.(protocol.SessionCreateParams)
	if p.Cwd != dir || len(p.Command) != 1 || p.Command[0] != "codex" || p.Task == nil || *p.Task != prompt {
		t.Fatalf("unexpected launch params: %+v", p)
	}
	if _, _, err := arguments("task", []string{"codex", " "}); err == nil {
		t.Fatal("accepted empty request")
	}
}

func TestArguments(t *testing.T) {
	query, mutate, err := arguments("run.list", []string{"-", "29"})
	if err != nil || mutate || query != (protocol.RunQuery{Before: 29}) {
		t.Fatal(query, mutate, err)
	}
	plan := filepath.Join(t.TempDir(), "plan.json")
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(plan, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("\ufeff" + `{"projectId":"p","title":"테스트","tasks":[]}`)
	cmd, mutate, err := arguments("run.create", []string{plan})
	if err != nil || !mutate || cmd.(protocol.RunCommand).Plan.Title != "테스트" {
		t.Fatal(cmd, mutate, err)
	}
	for _, body := range []string{`{"typo":1}`, `{}{}`, `{"tasks":[{"commmand":[]}]}`} {
		write(body)
		if _, _, err := arguments("run.create", []string{plan}); err == nil {
			t.Fatalf("accepted %s", body)
		}
	}
}
