package session

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestTaskTakesTheAgentsOptions(t *testing.T) {
	dir := t.TempDir()
	name := "claude"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	task := "Fix it"
	program, args, perr := agentCommand([]string{"claude", "--model", "opus"}, &task)
	if perr != nil || len(program) != 1 || program[0] != filepath.Join(dir, name) || len(args) != 3 || args[1] != "opus" || !strings.HasSuffix(args[2], task) {
		t.Errorf("%q %q, %v", program, args, perr)
	}
	if _, _, perr := agentCommand([]string{"sh", "-c"}, &task); perr == nil {
		t.Error("a shell takes a task")
	}
}

func TestAsked(t *testing.T) {
	for _, prompt := range []string{"Fix it", "고쳐줘\n\n요청\n둘째 줄", "a\n\nRequest\nb"} {
		if got := Asked(taskGuide(prompt) + prompt); got != prompt {
			t.Errorf("%q became %q", prompt, got)
		}
		if got := Asked(prompt); got != prompt {
			t.Errorf("without a guide %q became %q", prompt, got)
		}
	}
	// Worded in another way, as by an earlier version, and one that is cut off.
	if got := Asked("요청 범위만 직접 처리하세요. 짧게 하세요.\n\n요청\n분석해봐"); got != "분석해봐" {
		t.Errorf("an earlier guide leaves %q", got)
	}
	if cut := "Do only what is asked, yourself. Keep"; Asked(cut) != cut {
		t.Errorf("a guide without a request leaves %q", Asked(cut))
	}
}

func TestTaskGuideSpeaksTheLanguageOfTheRequest(t *testing.T) {
	for prompt, start := range map[string]string{
		"Check the failing test":         "Do only what is asked",
		"실패한 테스트 확인해줘":                   "요청 범위만",
		"daemon.go의 lint 고쳐줘":            "요청 범위만",
		"直して":                            "Do only what is asked",
		"rename “café” to cafe in $PATH": "Do only what is asked",
	} {
		if guide := taskGuide(prompt); !strings.HasPrefix(guide, start) || !strings.HasSuffix(guide, "\n") {
			t.Errorf("%q got %q", prompt, guide)
		}
	}
}
