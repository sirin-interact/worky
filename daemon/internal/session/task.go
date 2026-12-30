package session

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// agy is the Antigravity CLI, which took the place of Gemini CLI for most.
var builtInAgents = []string{"codex", "claude", "agy", "gemini"}

// TaskAgents checks the daemon's PATH, without launching any agent. That takes
// a few milliseconds, so an agent installed meanwhile is found.
func TaskAgents() []string {
	// Resolve the names concurrently and preserve their display order.
	agents := slices.Clone(builtInAgents)
	var wg sync.WaitGroup
	for i, name := range agents {
		wg.Go(func() {
			if taskProgram(name) == nil {
				agents[i] = ""
			}
		})
	}
	wg.Wait()
	return slices.DeleteFunc(agents, func(name string) bool { return name == "" })
}

// On Windows, LookPath tries every PATHEXT suffix in every directory,
// including script types we cannot safely launch. Only a native executable
// or a known npm shim is usable. Keep PATH order and skip relative paths.
func agentPath(name string) string {
	if runtime.GOOS != "windows" {
		if path, err := exec.LookPath(name); err == nil && filepath.IsAbs(path) {
			return path
		}
		return ""
	}
	extensions := []string{".exe", ".cmd"}
	if name == "node" {
		extensions = extensions[:1]
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(dir) {
			continue
		}
		for _, ext := range extensions {
			path := filepath.Join(dir, name+ext)
			if file, err := os.Stat(path); err == nil && file.Mode().IsRegular() {
				return path
			}
		}
	}
	return ""
}

// Never pass free text through cmd.exe. Some Windows npm installs expose
// only a .cmd shim, so launch the known entry point next to it directly.
func taskProgram(name string) []string {
	path := agentPath(name)
	if path == "" {
		return nil
	}
	if runtime.GOOS != "windows" || strings.EqualFold(filepath.Ext(path), ".exe") {
		return []string{path}
	}
	root := filepath.Join(filepath.Dir(path), "node_modules")
	if name == "claude" {
		bin := filepath.Join(root, "@anthropic-ai", "claude-code", "bin", "claude.exe")
		if file, err := os.Stat(bin); err == nil && file.Mode().IsRegular() {
			return []string{bin}
		}
	}
	entry := map[string]string{
		"codex":  "@openai/codex/bin/codex.js",
		"claude": "@anthropic-ai/claude-code/cli.js",
		"gemini": "@google/gemini-cli/dist/index.js",
	}
	if entry[name] == "" {
		return nil // agy is a native program and comes with no shim
	}
	js := filepath.Join(root, entry[name])
	if file, err := os.Stat(js); err != nil || !file.Mode().IsRegular() {
		return nil
	}
	if node := agentPath("node"); node != "" {
		return []string{node, js}
	}
	return nil
}

// The guide in front of a direct task. It speaks the language of the request,
// as agents tend to answer in the language they are spoken to.
const (
	taskGuideEnglish = "Do only what is asked, yourself. Keep changes that are already there. Without being asked, do not delegate, write plans, refactor what is unrelated, commit or push. When only the user can decide something, hold back that part and do not guess the answer. Leave the question, and go on with the work and checks that are safe without it. Start with the checks closest to the change, and widen them only when they fail or much is affected. For access control and data changes, check denied cases and recovery. If WORKY_WORKER_URL is set, use the executable in WORKYD to ask --async \"question\", continue independent work, then check ID or wait ID only when blocked. Say briefly what came out and what you could not confirm.\n\nRequest\n"
	taskGuideKorean  = "요청 범위만 직접 처리하세요. 기존 변경을 보존하고, 요청이 없으면 위임·계획서·무관한 리팩터링·커밋·푸시는 생략하세요. 사용자 결정이 꼭 필요하면 그 부분만 보류하고 답을 추측하지 마세요. 질문을 남기고 답변 없이 안전하게 할 수 있는 나머지 작업과 검사를 계속하세요. 변경에 가장 가까운 검사부터 하고, 실패하거나 영향이 넓을 때만 검증을 확대하세요. 권한·데이터 변경은 거부 사례와 복구도 확인하세요. WORKY_WORKER_URL이 있으면 WORKYD 환경 변수의 실행 파일로 ask --async \"질문\"을 보내고, 다른 일을 하는 동안 check ID로 확인한 뒤 답이 꼭 필요해질 때만 wait ID를 쓰세요. 결과와 확인하지 못한 점을 짧게 알려 주세요.\n\n요청\n"
)

func taskGuide(prompt string) string {
	if strings.ContainsFunc(prompt, func(r rune) bool { return unicode.Is(unicode.Hangul, r) }) {
		return taskGuideKorean
	}
	return taskGuideEnglish
}

// Asked returns what the user said without the guide in front of it, which the
// agent keeps as part of the first message. The guide has been worded in other
// ways before, always with the same first sentence and the same end.
func Asked(text string) string {
	for _, guide := range []string{taskGuideEnglish, taskGuideKorean} {
		first, _, _ := strings.Cut(guide, ". ")
		if rest, ok := strings.CutPrefix(text, first+". "); ok {
			if _, asked, ok := strings.Cut(rest, guide[strings.LastIndex(guide, "\n\n"):]); ok {
				return asked
			}
		}
	}
	return text
}

// A task is appended to a normal interactive launch. Recognize only the
// argument pairs emitted by the built-in pickers. In particular a shell, a
// custom command, a positional prompt or a permission override is never inferred.
func taskOptions(command []string) bool {
	if len(command)%2 == 0 || len(command) > 7 || !slices.Contains(builtInAgents, command[0]) {
		return false
	}
	seen := make(map[string]bool)
	for i := 1; i < len(command); i += 2 {
		flag, v := command[i], command[i+1]
		key := flag
		if flag == "-c" {
			key, _, _ = strings.Cut(v, "=")
		}
		if seen[key] {
			return false
		}
		seen[key] = true
		if v == "" || strings.HasPrefix(v, "-") || strings.ContainsAny(v, "\x00\r\n") {
			return false
		}
		switch command[0] + " " + flag {
		case "codex -m", "claude --model", "agy --model", "gemini --model":
		case "codex -c":
			if v != "service_tier=fast" {
				effort, ok := strings.CutPrefix(v, "model_reasoning_effort=")
				if !ok || !validEffort(effort) {
					return false
				}
			}
		case "agy --effort":
			if !slices.Contains([]string{"low", "medium", "high", "xhigh", "max"}, v) {
				return false
			}
		case "claude --effort":
			if !validEffort(v) && v != "ultracode" {
				return false
			}
		case "claude --settings":
			if v != `{"fastMode":true}` {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func validEffort(v string) bool {
	return slices.Contains([]string{"minimal", "low", "medium", "high", "xhigh", "max", "ultra", "persistent"}, v)
}

// agentCommand resolves the agent on every start. The session stores only the
// public name and options, so a Windows npm install still needs its real executable on a
// restart, when the original prompt is no longer present, and for options that
// cmd.exe would garble. The program can be more than one argument, such as
// node and the script it runs.
func agentCommand(command []string, task *string) (program, args []string, perr *protocol.Error) {
	if task == nil {
		if runtime.GOOS == "windows" && slices.Contains(builtInAgents, command[0]) {
			if program := taskProgram(command[0]); program != nil {
				return program, command[1:], nil
			}
		}
		return command[:1], command[1:], nil
	}
	prompt := strings.TrimSpace(*task)
	if !taskOptions(command) || prompt == "" || strings.ContainsRune(prompt, 0) {
		return nil, nil, protocolError(protocol.ErrInvalidRequest, "expected one available task agent and a non-empty task")
	}
	if program = taskProgram(command[0]); program == nil {
		return nil, nil, protocolError(protocol.ErrSpawnFailed, "%s is unavailable", command[0])
	}
	args = slices.Clone(command[1:])
	if command[0] == "gemini" || command[0] == "agy" {
		args = append(args, "--prompt-interactive")
	}
	return program, append(args, taskGuide(prompt)+prompt), nil
}
