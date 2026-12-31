package session

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// HostInfo only resolves names. Opening settings must not run agents, sign
// in, install packages or send anything to a provider.
func HostInfo() protocol.HostInfo {
	result := protocol.HostInfo{Shell: defaultShell()[0]}
	result.Programs = findPrograms("git", "node", "claude", "codex", "agy", "gemini", "pwsh", "powershell", "cmd", "bash", "zsh", "fish", "sh", "nu")
	// Only of those that are there: to look for one that is not takes long.
	for _, name := range builtInAgents {
		if result.Programs[name] != "" && taskProgram(name) != nil {
			result.TaskAgents = append(result.TaskAgents, name)
		}
	}
	if own, err := os.Executable(); err == nil {
		result.Programs["workyd"] = own
		result.ClaudeStatusLine = claudeStatusLine(own)
	}
	if home, err := os.UserHomeDir(); err == nil {
		dir := os.Getenv("CODEX_HOME")
		if dir == "" {
			dir = filepath.Join(home, ".codex")
		}
		if models := codexModels(filepath.Join(dir, "models_cache.json")); len(models) > 0 {
			result.Models = map[string][]protocol.AgentModel{"codex": models}
		}
		result.Defaults = map[string]protocol.AgentDefaults{"claude": claudeDefaults(claudeHome(Login{})), "codex": codexDefaults(filepath.Join(dir, "config.toml"))}
	}
	return result
}

// findPrograms returns the path of each program that is in PATH.
//
// exec.LookPath asks for every extension in every directory. Where a virus
// scanner looks at each of these questions, that takes seconds for a program
// that is not there. Reading the directories, several at once, takes a moment.
func findPrograms(names ...string) map[string]string {
	dirs := filepath.SplitList(os.Getenv("PATH"))
	lists := make([][]string, len(dirs))
	var reading sync.WaitGroup
	// Each read has a thread to itself, and a thread that was made once stays
	// for as long as the daemon runs.
	slots := make(chan struct{}, 8)
	for i, dir := range dirs {
		if !filepath.IsAbs(dir) {
			continue // LookPath does not run what is there either
		}
		slots <- struct{}{}
		reading.Go(func() {
			defer func() { <-slots }()
			if f, err := os.Open(dir); err == nil {
				lists[i], _ = f.Readdirnames(-1)
				f.Close()
			}
		})
	}
	reading.Wait()

	fold := func(name string) string { return name }
	endings := []string{""}
	if runtime.GOOS == "windows" {
		fold = strings.ToLower
		endings = strings.Split(strings.ToLower(cmp.Or(os.Getenv("PATHEXT"), ".com;.exe;.bat;.cmd")), ";")
	}
	found := map[string]string{}
	for i, files := range lists {
		there := make(map[string]string, len(files))
		for _, file := range files {
			there[fold(file)] = file
		}
		for _, name := range names {
			for _, ending := range endings {
				file, ok := there[name+ending]
				if !ok || found[name] != "" {
					continue
				}
				// A directory, or a file that may not be run, does not count.
				if path, err := exec.LookPath(filepath.Join(dirs[i], file)); err == nil {
					found[name] = path
				}
			}
		}
	}
	return found
}

// codexDefaults returns what the user's own settings of Codex say. With a profile
// that overrides them it says nothing.
func codexDefaults(path string) protocol.AgentDefaults {
	var config struct {
		Model   string `toml:"model"`
		Effort  string `toml:"model_reasoning_effort"`
		Profile string `toml:"profile"`
	}
	data, err := os.ReadFile(path)
	if err != nil || toml.Unmarshal(bytes.TrimPrefix(data, []byte("\uFEFF")), &config) != nil || config.Profile != "" {
		return protocol.AgentDefaults{}
	}
	return protocol.AgentDefaults{Model: config.Model, Effort: config.Effort}
}

// codexModels reads the list Codex keeps of the models it can use. It is
// Codex's own file and may look different one day, which only costs the list.
func codexModels(path string) []protocol.AgentModel {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var file struct {
		Models []struct {
			Slug       string `json:"slug"`
			Name       string `json:"display_name"`
			Visibility string `json:"visibility"`
			Effort     string `json:"default_reasoning_level"`
			Levels     []struct {
				Effort string `json:"effort"`
			} `json:"supported_reasoning_levels"`
			Tiers []json.RawMessage `json:"service_tiers"`
		} `json:"models"`
	}
	if json.NewDecoder(io.LimitReader(f, 8<<20)).Decode(&file) != nil {
		return nil
	}
	var models []protocol.AgentModel
	for _, m := range file.Models {
		if m.Slug == "" || m.Visibility != "list" || len(models) == 32 {
			continue
		}
		model := protocol.AgentModel{ID: m.Slug, Name: m.Name, Efforts: []string{}, Effort: m.Effort, Fast: len(m.Tiers) > 0}
		if model.Name == "" {
			model.Name = m.Slug
		}
		for _, level := range m.Levels {
			if level.Effort != "" {
				model.Efforts = append(model.Efforts, level.Effort)
			}
		}
		models = append(models, model)
	}
	return models
}

// npm distributes command files on Windows. CreateProcess needs a real
// executable. A batch file also has a second parser, so only pass arguments to
// it that both read alike. Arbitrary ones still go directly to native programs.
func launchCommand(path string, args []string) (string, []string, error) {
	ext := strings.ToLower(filepath.Ext(path))
	if runtime.GOOS != "windows" || (ext != ".cmd" && ext != ".bat") {
		return path, args, nil
	}
	if strings.ContainsAny(path, "\r\n&|^%!<>\"") {
		return "", nil, errors.New("unsupported batch path")
	}
	// cmd takes quotes off when both the path and an argument have some.
	quoted := strings.ContainsAny(path, " \t")
	for _, arg := range args {
		if strings.ContainsAny(arg, "\x00\r\n&|^%!<>()\"") || quoted && (arg == "" || strings.ContainsAny(arg, " \t")) {
			return "", nil, errors.New("use the terminal for shell expressions in batch arguments")
		}
	}
	command := os.Getenv("ComSpec")
	if command == "" {
		command = filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
	}
	return command, append([]string{"/d", "/v:off", "/c", path}, args...), nil
}

var usageSlot = make(chan struct{}, 1)

// ReadCodex queries only on an explicit client request. No account, token or
// session payload is forwarded.
func ReadCodex(parent context.Context) (protocol.RateLimits, *protocol.Error) {
	select {
	case usageSlot <- struct{}{}:
		defer func() { <-usageSlot }()
	default:
		return protocol.RateLimits{}, protocol.Errorf(protocol.ErrBusy, "a Codex usage request is in progress")
	}
	return ReadCodexAs(parent, Login{})
}

// ReadCodexAs does the same for one of several accounts, and leaves it to the
// caller how many run at a time.
func ReadCodexAs(parent context.Context, login Login) (protocol.RateLimits, *protocol.Error) {
	var empty protocol.RateLimits
	ctx, cancel := context.WithTimeout(parent, 25*time.Second)
	defer cancel()
	answer, err := askCodex(ctx, login, `"method":"account/rateLimits/read"`)
	if errors.Is(err, exec.ErrNotFound) {
		return empty, protocol.Errorf(protocol.ErrNotFound, "Codex CLI not found")
	}
	limits, limitsErr := codexLimits(answer)
	if err != nil || limitsErr != nil {
		return empty, protocol.Errorf(protocol.ErrIO, "could not read Codex limits; verify the CLI version and sign-in")
	}
	return limits, nil
}

// askCodex has a Codex of its own answer one request. The child speaks
// JSON-RPC on stdio.
func askCodex(parent context.Context, login Login, request string) (json.RawMessage, error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	cmd, err := agentProcess(ctx, login, "codex", "app-server")
	if err != nil {
		return nil, err
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	defer out.Close()
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	// A wrapper might keep the pipe open after its child exits, so a context
	// timeout has to close our end of the pipe as well.
	stop := context.AfterFunc(ctx, func() { _ = out.Close() })
	defer stop()
	result, err := codexRPC(in, out, request)
	_ = in.Close()
	_ = out.Close()
	deadline := time.AfterFunc(1500*time.Millisecond, cancel)
	_ = cmd.Wait()
	deadline.Stop()
	return result, err
}

func codexRPC(in io.Writer, out io.Reader, request string) (json.RawMessage, error) {
	if _, err := fmt.Fprintln(in, `{"id":1,"method":"initialize","params":{"clientInfo":{"name":"worky","version":"0.2.5"}}}`); err != nil {
		return nil, err
	}
	scanner := bufio.NewScanner(out)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	initialized := false
	for scanner.Scan() {
		var msg struct {
			ID     int             `json:"id"`
			Error  json.RawMessage `json:"error"`
			Result json.RawMessage `json:"result"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &msg); err != nil {
			return nil, err
		}
		if len(msg.Error) > 0 && string(msg.Error) != "null" {
			return nil, errors.New("Codex request failed")
		}
		if msg.ID == 1 && !initialized {
			if _, err := fmt.Fprintf(in, "{\"method\":\"initialized\"}\n{\"id\":2,%s}\n", request); err != nil {
				return nil, err
			}
			initialized = true
		} else if msg.ID == 2 && initialized {
			return msg.Result, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return nil, io.ErrUnexpectedEOF
}

// codexLimits takes only the two windows out of Codex's answer.
func codexLimits(answer json.RawMessage) (protocol.RateLimits, error) {
	var empty protocol.RateLimits
	var result struct {
		Limits protocol.RateLimits `json:"rateLimits"`
	}
	if err := json.Unmarshal(answer, &result); err != nil {
		return empty, err
	}
	limits := result.Limits
	for _, win := range []*protocol.RateWindow{limits.Primary, limits.Secondary} {
		if win != nil && (win.UsedPercent == nil || *win.UsedPercent < 0 || *win.UsedPercent > 100) {
			return empty, errors.New("invalid window")
		}
	}
	if limits.Primary == nil && limits.Secondary == nil {
		return empty, errors.New("no limits")
	}
	return limits, nil
}
