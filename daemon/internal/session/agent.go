package session

import (
	"cmp"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/sirin-interact/worky/daemon/internal/auth"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// This is what package agentview, and the sources in it, need of a session.

// claudeHooks is how a Claude tells what goes on in it: with a command, or by
// calling the daemon itself, which starts no process and can take an answer
// back. See addHooks.
type claudeHooks struct {
	command  string
	url, key string // both "" when the command has to do
}

// How long Claude waits for its hooks, in seconds. The daemon answers at once,
// except when it asks its user. If it is slow, Claude goes on without it.
const (
	hookWait = 5
	askWait  = 24 * 60 * 60
)

// SetHooks has Claude call url with what goes on in it, where works says that
// the program can.
func (m *Manager) SetHooks(url string, works func(program string) bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hookURL, m.hooksWork = url, works
}

// claudeHooks returns the hooks of a Claude that is about to start. program is
// its name, path the file that is run, and args and env what it gets.
func (m *Manager) claudeHooks(program string, path []string, managed bool, home, cwd, key string, args, env []string) claudeHooks {
	h := claudeHooks{command: m.hookCommand(program, managed)}
	m.mu.Lock()
	address, works := m.hookURL, m.hooksWork
	m.mu.Unlock()
	if h.command == "" || address == "" || works == nil || !works(path[len(path)-1]) {
		return h
	}
	var way calling
	for _, pair := range env {
		name, value, _ := strings.Cut(pair, "=")
		way.set(name, value)
	}
	for _, file := range settingsFiles(home, cwd) {
		data, _ := os.ReadFile(file)
		way.read(data)
	}
	if inline, _, given := inlineSettings(args); given {
		data, _ := json.Marshal(inline)
		way.read(data)
	}
	data, _ := os.ReadFile(managedSettings())
	if way.read(data); way.open(address) {
		h.url, h.key = address, key
	}
	return h
}

// settingsFiles returns the settings of the user and of a project. What a later
// one says counts.
func settingsFiles(home, cwd string) []string {
	return []string{
		filepath.Join(home, "settings.json"), filepath.Join(cwd, ".claude", "settings.json"), filepath.Join(cwd, ".claude", "settings.local.json"),
	}
}

// Vim reports whether the session's Claude has the keys of vim in its input. Its
// user can change that while it runs, and then it is in the settings at once.
func (s *Session) Vim() bool {
	info := s.Info()
	inline, _, _ := inlineSettings(info.Command[1:])
	mode, _ := inline["editorMode"].(string)
	files := settingsFiles(s.ClaudeHome(), info.Cwd)
	for _, file := range slices.Backward(files) {
		mode = cmp.Or(mode, readSettings(file).EditorMode)
	}
	return cmp.Or(readSettings(managedSettings()).EditorMode, mode) == "vim"
}

// managedSettings returns the file that the administrator of a machine puts
// Claude's settings in.
func managedSettings() string {
	switch runtime.GOOS {
	case "windows":
		return filepath.Join(cmp.Or(os.Getenv("ProgramFiles"), `C:\Program Files`), "ClaudeCode", "managed-settings.json")
	case "darwin":
		return "/Library/Application Support/ClaudeCode/managed-settings.json"
	}
	return "/etc/claude-code/managed-settings.json"
}

// calling is what decides whether a call of a hook gets to this daemon, and to
// nobody else.
type calling struct {
	closed bool // Claude does not call every address
	proxy  bool
	direct string // what goes past the proxy
}

// read takes what one of Claude's settings files says.
func (c *calling) read(data []byte) {
	var settings struct {
		// The addresses that hooks may call. Ours is not among them.
		Allowed *[]string `json:"allowedHttpHookUrls"`
		// A sandbox lets the calls to the hosts through that it is given.
		Sandbox struct{ Enabled bool }
		Env     map[string]string
	}
	_ = json.Unmarshal(data, &settings)
	c.closed = c.closed || settings.Allowed != nil || settings.Sandbox.Enabled
	for name, value := range settings.Env {
		c.set(name, value)
	}
}

func (c *calling) set(name, value string) {
	switch strings.ToUpper(name) {
	case "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY":
		c.proxy = c.proxy || value != ""
	case "NO_PROXY":
		c.direct = value
	}
}

// open reports whether a call to an address gets there, and not by way of a
// proxy: it has the session's key with it.
func (c *calling) open(address string) bool {
	if c.closed || !c.proxy {
		return !c.closed
	}
	u, err := url.Parse(address)
	if err != nil {
		return false
	}
	for _, host := range strings.FieldsFunc(c.direct, func(r rune) bool { return r == ',' || r == ' ' }) {
		if host == "*" || strings.Trim(host, "[]") == u.Hostname() {
			return true
		}
	}
	return false
}

// calls returns the hooks that call the daemon, by their events. The key is in
// a header, because Claude shows its user the addresses.
func (h claudeHooks) calls() map[string]map[string]any {
	call := func(wait int) map[string]any {
		return map[string]any{
			"type": "http", "url": h.url, "timeout": wait, "headers": map[string]any{"Authorization": "Bearer " + h.key},
		}
	}
	out := make(map[string]map[string]any)
	for _, event := range []string{
		"UserPromptSubmit", "PreToolUse", "PostToolUse", "PostToolUseFailure", "MessageDisplay", "SubagentStart",
		"SubagentStop", "Notification", "Stop", "StopFailure", "Interrupt", "SessionEnd", "PreCompact", "PostCompact",
	} {
		out[event] = call(hookWait)
	}
	out["PermissionRequest"] = call(askWait)
	return out
}

// ByKey returns the session whose running program was given a key.
func (m *Manager) ByKey(key string) (*Session, bool) {
	for _, s := range m.all() {
		s.mu.Lock()
		found := auth.Equal(key, s.spec.key) && !s.closed && s.info.Status == protocol.StatusRunning
		s.mu.Unlock()
		if found {
			return s, true
		}
	}
	return nil, false
}

// Key returns the key that the session's program has, or had. Each run has
// another one.
func (s *Session) Key() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.spec.key
}

// Hooked reports whether the session's Claude calls the daemon.
func (s *Session) Hooked() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.run != nil && s.run.hooked
}

// Heard reports whether the program has said which conversation it is in. Before
// that it may ask whether to trust the directory, and has no input.
func (s *Session) Heard() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.run != nil && s.run.heard
}

// ClaudeHome returns the directory of the session's Claude.
func (s *Session) ClaudeHome() string {
	s.mu.Lock()
	run := s.run
	s.mu.Unlock()
	home := ""
	if run != nil {
		home = run.home
	}
	// Every account finds the conversations of all of them.
	return cmp.Or(home, claudeHome(Login{}))
}

// ConversationFile returns the file of a conversation of Claude, or "".
func ConversationFile(home, id string) string {
	if !isConversation(id) {
		return ""
	}
	projects, _ := os.ReadDir(filepath.Join(home, "projects"))
	found, at := "", int64(0)
	for _, project := range projects {
		path := filepath.Join(home, "projects", project.Name(), id+".jsonl")
		info, err := os.Stat(path)
		if err == nil && info.Mode().IsRegular() && (found == "" || info.ModTime().UnixNano() > at) {
			found, at = path, info.ModTime().UnixNano()
		}
	}
	return found
}

// Report is Manager.Report for this session.
func (s *Session) Report(r protocol.Report) { _ = s.mgr.Report(s.Key(), r) }

// ShowAgent sets what the session says of its agent.
func (s *Session) ShowAgent(readable bool, agents []protocol.SessionAgent) {
	s.mu.Lock()
	s.info.Readable, s.info.Agents = readable, agents
	s.info.Opening = s.info.Opening && !readable
	s.mu.Unlock()
	s.mgr.emitUpdated(s)
}

// Unsent reports whether there seems to be text in the terminal that was not
// sent.
func (s *Session) Unsent() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.typing.unsent
}

// Sent notes that the agent was sent something.
func (s *Session) Sent() {
	s.mu.Lock()
	s.typing.sent()
	s.mu.Unlock()
}

// Undelivered notes that a message of ours may have stayed in the terminal.
func (s *Session) Undelivered() {
	s.mu.Lock()
	s.typing.unsent = true
	s.mu.Unlock()
}

// ClaudeProgram returns the file that is run for the command claude, or "".
func ClaudeProgram() string {
	if program := taskProgram("claude"); len(program) > 0 {
		return program[len(program)-1]
	}
	return ""
}

// HideWindow keeps a program that runs unseen from opening a console.
func HideWindow(cmd *exec.Cmd) { hideBackgroundWindow(cmd) }

// Discarded notes that such a text is gone.
func (s *Session) Discarded() {
	s.mu.Lock()
	s.typing.unsent, s.typing.mention = false, false
	s.mu.Unlock()
}

// OnTyped sets a function to call when Unsent has changed because of what was
// typed. It must not wait.
func (m *Manager) OnTyped(fn func(session string)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onTyped = fn
}
