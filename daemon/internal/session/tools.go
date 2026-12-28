package session

import (
	"bufio"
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

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// HostInfo only resolves names. Opening settings must not run agents, sign
// in, install packages or send anything to a provider.
func HostInfo() protocol.HostInfo {
	result := protocol.HostInfo{Shell: defaultShell()[0]}
	result.Programs = findPrograms("git", "node", "claude", "codex", "gemini", "pwsh", "powershell", "cmd", "bash", "zsh", "fish", "sh", "nu")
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
	}
	return result
}

// findPrograms returns the path of each program that is in PATH.
//
// exec.LookPath asks for every extension in every directory. Where a virus
// scanner looks at each of these questions, that takes seconds for a program
// that is not there. Reading the directories, all at once, takes a moment.
func findPrograms(names ...string) map[string]string {
	dirs := filepath.SplitList(os.Getenv("PATH"))
	lists := make([][]string, len(dirs))
	var reading sync.WaitGroup
	for i, dir := range dirs {
		if !filepath.IsAbs(dir) {
			continue // LookPath does not run what is there either
		}
		reading.Go(func() {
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
		model := protocol.AgentModel{ID: m.Slug, Name: m.Name, Efforts: []string{}, Fast: len(m.Tiers) > 0}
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

// ReadCodex queries only on an explicit client request. The child speaks
// JSON-RPC on stdio. No account, token or session payload is forwarded.
func ReadCodex(parent context.Context) (protocol.RateLimits, *protocol.Error) {
	var empty protocol.RateLimits
	select {
	case usageSlot <- struct{}{}:
		defer func() { <-usageSlot }()
	default:
		return empty, protocol.Errorf(protocol.ErrBusy, "a Codex usage request is in progress")
	}
	path, err := exec.LookPath("codex")
	if err != nil {
		return empty, protocol.Errorf(protocol.ErrNotFound, "Codex CLI not found")
	}
	path, args, err := launchCommand(path, []string{"app-server"})
	if err != nil {
		return empty, protocol.Errorf(protocol.ErrSpawnFailed, "%v", err)
	}
	ctx, cancel := context.WithTimeout(parent, 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	hideBackgroundWindow(cmd)
	cmd.Dir, _ = os.UserHomeDir()
	cmd.WaitDelay = 2 * time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		return empty, protocol.Errorf(protocol.ErrIO, "cannot open CLI input")
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return empty, protocol.Errorf(protocol.ErrIO, "cannot open CLI output")
	}
	defer out.Close()
	if err = cmd.Start(); err != nil {
		return empty, protocol.Errorf(protocol.ErrSpawnFailed, "could not start Codex CLI")
	}
	// A wrapper might keep the pipe open after its child exits, so a context
	// timeout has to close our end of the pipe as well.
	stop := context.AfterFunc(ctx, func() { _ = out.Close() })
	defer stop()
	result, err := codexRPC(in, out)
	_ = in.Close()
	_ = out.Close()
	deadline := time.AfterFunc(1500*time.Millisecond, cancel)
	_ = cmd.Wait()
	deadline.Stop()
	if err != nil {
		return empty, protocol.Errorf(protocol.ErrIO, "could not read Codex limits; verify the CLI version and sign-in")
	}
	return result, nil
}

func codexRPC(in io.Writer, out io.Reader) (protocol.RateLimits, error) {
	var empty protocol.RateLimits
	if _, err := fmt.Fprintln(in, `{"id":1,"method":"initialize","params":{"clientInfo":{"name":"worky","version":"0.2.0"}}}`); err != nil {
		return empty, err
	}
	scanner := bufio.NewScanner(out)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	initialized := false
	for scanner.Scan() {
		var msg struct {
			ID     int             `json:"id"`
			Error  json.RawMessage `json:"error"`
			Result struct {
				Limits protocol.RateLimits `json:"rateLimits"`
			} `json:"result"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &msg); err != nil {
			return empty, err
		}
		if len(msg.Error) > 0 && string(msg.Error) != "null" {
			return empty, errors.New("Codex request failed")
		}
		if msg.ID == 1 && !initialized {
			if _, err := fmt.Fprintln(in, `{"method":"initialized"}
{"id":2,"method":"account/rateLimits/read"}`); err != nil {
				return empty, err
			}
			initialized = true
		} else if msg.ID == 2 && initialized {
			limits := msg.Result.Limits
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
	}
	if err := scanner.Err(); err != nil {
		return empty, err
	}
	return empty, io.ErrUnexpectedEOF
}
