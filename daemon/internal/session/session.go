// Package session runs processes in PTYs and keeps them alive between client
// connections.
package session

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/charmbracelet/x/xpty"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/termlog"
	"github.com/sirin-interact/worky/daemon/internal/userenv"
)

const (
	maxDimension = 4096

	// What a terminal built on xterm.js answers to a primary device
	// attributes query. The daemon sends it when no client can.
	primaryDAReply = "\x1b[?1;2c"

	// After the process exits, the PTY is closed once it has been quiet for
	// drainQuiet, or after drainLimit at the latest. Off Windows its end is
	// seen, unless something the process left behind still holds it.
	drainLimit = 2 * time.Second

	// How long a process gets to end by itself when its session is closed.
	// An agent may want to save something first.
	hangupLimit = 2 * time.Second

	// How long closing a session waits for its process to be gone after it
	// was killed. Windows gives those it ran 5 seconds of their own.
	closeLimit = 6 * time.Second

	// How long closing a PTY waits for a write to it that is still going on.
	writeLimit = time.Second

	// How long a change of the worktrees waits for the sessions to be matched
	// to them.
	relocateWait = 2 * time.Second

	// How long a program gets to notice the first of the two changes of size
	// that make it draw its screen again.
	repaintLimit = 400 * time.Millisecond

	// The most output that is held back. A program that writes this much does
	// not wait for an answer.
	maxHeld = 1 << 20

	// The variables a session's program finds the daemon by. See Report.
	envReport = "WORKY_REPORT"
	envDaemon = "WORKYD"
)

// Manager owns every session of a daemon.
type Manager struct {
	logOptions termlog.Options

	// Where the sessions are kept between runs. See store.go.
	file      string
	saveMu    sync.Mutex  // held while the file is written
	frozen    bool        // guarded by saveMu
	saveTimer *time.Timer // guarded by mu, set while a save is waiting

	// placeMu is held while sessions are listed and given their worktrees, so
	// the last match made is the one that stands. It is taken before emitMu.
	placeMu sync.Mutex
	placing uint64 // counts the calls of Relocate, guarded by placeMu

	// emitMu is held while an event is sent, so subscribers get events in the
	// order things happened.
	emitMu sync.Mutex

	mu         sync.Mutex
	sessions   map[string]*Session
	order      []*Session
	closing    map[*Session]struct{} // no longer listed, and not gone yet
	stopping   bool                  // set by Shutdown
	subs       map[uint64]func(event string, data any)
	nextSub    uint64
	worktreeOf func(path string) string
	onTitle    func(worktree, title string)
	reportURL  string
	executable string
	env        Environment
	accounts   Accounts
	files      string // see SetFiles
	hold       time.Duration
	// See agent.go.
	hookURL    string
	hooksWork  func(program string) bool
	onTyped    func(session string)
	codex      func(CodexStart) CodexServer // see codex.go
	sleepAfter int                          // in minutes, see SetSleepAfter
}

// Environment sees to the environment that programs inherit from this
// process.
type Environment interface {
	// Touch is called before a program is started.
	Touch()
	// Update is called when a program was not found. It may have been
	// installed a moment ago.
	Update()
}

// NewManager returns a Manager with no sessions. logOptions sets how much
// output each session keeps; its size and start fields are ignored.
func NewManager(logOptions termlog.Options) *Manager {
	return &Manager{
		logOptions: logOptions,
		sessions:   make(map[string]*Session),
		closing:    make(map[*Session]struct{}),
		subs:       make(map[uint64]func(string, any)),
		sleepAfter: defaultSleepAfter,
	}
}

// Subscribe calls fn for every session event until the returned function is
// called. fn must not block.
func (m *Manager) Subscribe(fn func(event string, data any)) (unsubscribe func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.nextSub
	m.nextSub++
	m.subs[id] = fn
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.subs, id)
	}
}

// deliver sends an event to every subscriber. The caller holds emitMu.
func (m *Manager) deliver(event string, data any) {
	m.mu.Lock()
	subs := make([]func(string, any), 0, len(m.subs))
	for _, fn := range m.subs {
		subs = append(subs, fn)
	}
	m.mu.Unlock()
	for _, fn := range subs {
		fn(event, data)
	}
}

// emitUpdated tells subscribers what s looks like now. It says nothing about
// a session that is not listed, so an update can come neither before the
// session's created event nor after its closed event.
func (m *Manager) emitUpdated(s *Session) {
	m.emitMu.Lock()
	defer m.emitMu.Unlock()

	info := s.Info()
	m.mu.Lock()
	listed := m.sessions[info.ID] == s
	m.mu.Unlock()
	if listed {
		m.deliver(protocol.EventSessionUpdated, protocol.SessionResult{Session: info})
	}
}

// SetWorktreeOf sets the function that names the worktree a directory is in,
// or returns "" when it is in none.
func (m *Manager) SetWorktreeOf(fn func(path string) string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.worktreeOf = fn
}

// OnTitle sets a function to call when the program of a session in a worktree
// says what it is working on. fn runs in a goroutine of its own.
func (m *Manager) OnTitle(fn func(worktree, title string)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onTitle = fn
}

// SetReporting tells the programs of new sessions how to reach Report: a URL
// to which the session's key is added, and the daemon's own executable.
func (m *Manager) SetReporting(url, executable string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reportURL, m.executable = url, executable
}

// SetEnvironment sets what sees to the environment of the programs.
func (m *Manager) SetEnvironment(env Environment) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.env = env
}

// HostInfo tells about this machine, with what its user installed a moment ago.
func (m *Manager) HostInfo() protocol.HostInfo {
	m.mu.Lock()
	env, sleepAfter := m.env, m.sleepAfter
	m.mu.Unlock()
	if env != nil {
		env.Touch()
	}
	info := HostInfo()
	info.SleepAfter = &sleepAfter
	info.Uploads = m.uploads()
	return info
}

// SetHold sets how long the output of a new session is held back while no
// client has taken the size. A program that asks the terminal something at
// its start, such as where the cursor is, is then answered by the client that
// created the session. It would go unanswered if it was read before.
func (m *Manager) SetHold(d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hold = d
}

// place returns the worktree a directory is in. That takes as long as the
// drive the directory is on.
func (m *Manager) place(cwd string) *string {
	m.mu.Lock()
	fn := m.worktreeOf
	m.mu.Unlock()
	if fn == nil {
		return nil
	}
	if worktree := fn(cwd); worktree != "" {
		return &worktree
	}
	return nil
}

// Relocate matches every session to its worktree again. It is called when
// the set of worktrees has changed. A session in a directory that does not
// answer is left for later.
func (m *Manager) Relocate() {
	m.placeMu.Lock()
	m.placing++
	turn := m.placing
	sessions := m.all()
	m.placeMu.Unlock()

	placed := make(chan struct{})
	go func() {
		defer close(placed)
		var wg sync.WaitGroup
		for _, s := range sessions {
			wg.Go(func() { m.relocate(s, turn) })
		}
		wg.Wait()
	}()
	select {
	case <-placed:
	case <-time.After(relocateWait):
		slog.Warn("the directories of some sessions do not answer")
	}
}

// relocate matches one session to its worktree, unless the worktrees have
// changed again since turn. The match made for that change is the right one.
func (m *Manager) relocate(s *Session, turn uint64) {
	worktree := m.place(s.Info().Cwd)
	m.placeMu.Lock()
	defer m.placeMu.Unlock()
	if m.placing != turn {
		return
	}
	s.mu.Lock()
	old := s.info.Worktree
	changed := (old == nil) != (worktree == nil) || (old != nil && *old != *worktree)
	if changed {
		s.info.Worktree = worktree
	}
	s.mu.Unlock()
	if changed {
		m.emitUpdated(s)
	}
}

// InWorktree reports whether a session is in the worktree at path, spelled
// as the worktree's entry has it. within is asked about the directory of a
// session that is in no known worktree. One that is being closed counts until
// its program is gone.
func (m *Manager) InWorktree(path string, within func(cwd string) bool) bool {
	m.mu.Lock()
	sessions := slices.AppendSeq(slices.Clone(m.order), maps.Keys(m.closing))
	m.mu.Unlock()
	return slices.ContainsFunc(sessions, func(s *Session) bool {
		info := s.Info()
		if info.Worktree == nil {
			return within(info.Cwd)
		}
		return *info.Worktree == path
	})
}

// WroteSince returns the sessions that were started or put out something
// after t.
func (m *Manager) WroteSince(t time.Time) []protocol.Session {
	var out []protocol.Session
	for _, s := range m.all() {
		s.mu.Lock()
		if s.run != nil && s.run.wroteAt().After(t) {
			out = append(out, s.info)
		}
		s.mu.Unlock()
	}
	return out
}

// all returns every session, oldest first.
func (m *Manager) all() []*Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]*Session(nil), m.order...)
}

// List returns every session, oldest first.
func (m *Manager) List() []protocol.Session {
	sessions := m.all()
	out := make([]protocol.Session, len(sessions))
	for i, s := range sessions {
		out[i] = s.Info()
	}
	return out
}

// Get returns the session with the given id.
func (m *Manager) Get(id string) (*Session, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	return s, ok
}

func validSize(cols, rows int) bool {
	return cols >= 1 && cols <= maxDimension && rows >= 1 && rows <= maxDimension
}

func protocolError(code protocol.ErrorCode, format string, args ...any) *protocol.Error {
	return &protocol.Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// spec is what a session runs.
type spec struct {
	cwd     string
	command []string // empty for the default shell
	env     map[string]string
	key     string // lets the program report about its session
	// statusLine has Claude tell its usage limits. See claude.go.
	statusLine bool
	// account is the ID of the account that the program has, or "" for the
	// one set for cwd. See Accounts.
	account string
	// conversation is the ID of what the agent talks about, and resume has it
	// go on with that. See move.go.
	conversation string
	resume       bool
}

// Create starts a process in a new PTY.
func (m *Manager) Create(p protocol.SessionCreateParams) (*Session, *protocol.Error) {
	return m.create(p, newID("s_"), nil)
}

// CreateManaged receives the launch ID already committed by the scheduler.
// Ordinary session.create callers cannot supply this ID or set ownership.
func (m *Manager) CreateManaged(p protocol.SessionCreateParams, id string, owner protocol.ManagedSession) (*Session, *protocol.Error) {
	return m.create(p, id, &owner)
}

func managedEnv() []string {
	var env []string
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(key) {
		case "HOME", "USER", "LOGNAME", "PATH", "SHELL", "LANG", "LC_ALL", "LC_CTYPE", "TMP", "TMPDIR", "TEMP",
			"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "TERM", "TZ",
			"SYSTEMROOT", "WINDIR", "PATHEXT", "COMSPEC", "APPDATA", "LOCALAPPDATA", "PROGRAMDATA", "PROGRAMFILES",
			"USERPROFILE", "USERNAME", "HOMEDRIVE", "HOMEPATH", "PSMODULEPATH", "PROCESSOR_ARCHITECTURE":
			env = append(env, entry)
		}
	}
	return env
}

func (m *Manager) create(p protocol.SessionCreateParams, id string, owner *protocol.ManagedSession) (*Session, *protocol.Error) {
	if !validSize(p.Cols, p.Rows) {
		return nil, protocolError(protocol.ErrInvalidRequest, "size %dx%d is out of range", p.Cols, p.Rows)
	}
	// A relative one would be taken from wherever the daemon was started.
	if !filepath.IsAbs(p.Cwd) {
		return nil, protocolError(protocol.ErrInvalidRequest, "cwd %q is not an absolute path", p.Cwd)
	}
	if owner != nil && p.Task != nil {
		return nil, protocolError(protocol.ErrInvalidRequest, "a managed session cannot start a direct task")
	}
	sp := spec{cwd: filepath.Clean(p.Cwd), command: p.Command, env: p.Env, key: newID(""), statusLine: p.ClaudeStatusLine, account: p.Account}
	task, pictures, giveBack, perr := m.takeFiles(id, p)
	if perr != nil {
		return nil, perr
	}
	run, argv, perr := m.launch(sp, p.Cols, p.Rows, task, pictures, owner != nil)
	if perr != nil {
		giveBack()
		return nil, perr
	}
	sp.account = run.account

	name := p.Name
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(argv[0]), filepath.Ext(argv[0]))
	}
	logOptions := m.logOptions
	// Run sessions can accumulate until the user closes them. Verifiers
	// have a short persistent tail in the attempt as well as this replay.
	if owner != nil {
		limit := 2 << 20
		if owner.Verifier {
			limit = 512 << 10
		}
		if logOptions.Capacity <= 0 || logOptions.Capacity > limit {
			logOptions.Capacity = limit
		}
	}
	logOptions.Cols, logOptions.Rows, logOptions.Start = uint16(p.Cols), uint16(p.Rows), 0

	// Held until the session is listed, so a change to the worktrees in the
	// meantime does not pass it by.
	m.placeMu.Lock()
	defer m.placeMu.Unlock()

	s := &Session{
		mgr:      m,
		Log:      termlog.New(logOptions),
		spec:     sp,
		ended:    make(chan struct{}),
		reserved: offsetReserve,
		info: protocol.Session{
			ID:        id,
			Managed:   owner,
			Name:      name,
			Cwd:       sp.cwd,
			Cols:      p.Cols,
			Rows:      p.Rows,
			Worktree:  m.place(sp.cwd),
			CreatedAt: time.Now().UTC().Format(time.RFC3339),
		},
	}
	s.mu.Lock()
	s.begin(run, argv)
	s.typing.spoken = p.Task != nil
	s.mu.Unlock()

	// Held from before the session is listed, so its created event comes
	// before any update, even if the process exits at once.
	m.emitMu.Lock()
	defer m.emitMu.Unlock()

	m.mu.Lock()
	if m.stopping {
		m.mu.Unlock()
		s.mu.Lock()
		s.closed = true
		s.stopTimers()
		s.mu.Unlock()
		run.abandon()
		return nil, protocolError(protocol.ErrInternal, "the daemon is about to end")
	}
	m.sessions[s.info.ID] = s
	m.order = append(m.order, s)
	m.mu.Unlock()

	s.follow(run)
	m.deliver(protocol.EventSessionCreated, protocol.SessionResult{Session: s.Info()})
	m.saveSoon()
	return s, nil
}

// Restart runs the command of a session that has exited again, or another one
// in its place. The session's clients stay attached and see the new output.
func (m *Manager) Restart(p protocol.SessionRestartParams) (*Session, *protocol.Error) {
	s, ok := m.Get(p.SessionID)
	if !ok {
		return nil, protocolError(protocol.ErrNotFound, "no session %q", p.SessionID)
	}
	s.restartMu.Lock()
	defer s.restartMu.Unlock()
	return m.restart(s, p)
}

// restart does the work of Restart. The caller holds s.restartMu.
func (m *Manager) restart(s *Session, p protocol.SessionRestartParams) (*Session, *protocol.Error) {
	s.mu.Lock()
	if s.info.Managed != nil {
		s.mu.Unlock()
		return nil, protocolError(protocol.ErrInUse, "use task.retry to start another attempt")
	}
	status, sp, cols, rows := s.info.Status, s.spec, s.info.Cols, s.info.Rows
	s.mu.Unlock()
	if status != protocol.StatusExited {
		return nil, protocolError(protocol.ErrInvalidRequest, "the session is still running")
	}
	if sp.resume = p.Resume; !p.Resume {
		sp.conversation = ""
	} else if sp.conversation == "" || len(p.Command) > 0 {
		return nil, protocolError(protocol.ErrInvalidRequest, "there is no conversation to go on with")
	}
	if len(p.Command) > 0 {
		if len(sp.command) == 0 || AgentOf(p.Command[0]) != AgentOf(sp.command[0]) {
			// The account was one of the program that ran before.
			sp.account = ""
		}
		sp.command, sp.statusLine = p.Command, false
	}
	if p.Account != "" {
		sp.account = p.Account
	}
	sp.key = newID("")
	run, argv, perr := m.launch(sp, cols, rows, nil, nil, false)
	if perr != nil {
		return nil, perr
	}
	sp.account = run.account

	// Held so that no change of size falls between the new process and the
	// log that is laid out for it.
	s.sizeMu.Lock()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		s.sizeMu.Unlock()
		go run.abandon()
		return nil, protocolError(protocol.ErrNotFound, "no session %q", p.SessionID)
	}
	if s.info.Cols != cols || s.info.Rows != rows {
		run.resize(s.info.ID, s.info.Cols, s.info.Rows)
	}
	s.Log.Restart()
	s.spec = sp
	s.begin(run, argv)
	s.mu.Unlock()
	s.sizeMu.Unlock()

	s.follow(run)
	m.emitUpdated(s)
	m.saveSoon()
	return s, nil
}

// launch starts a process in a new PTY. argv is the public command. A direct
// task belongs only to this launch and is never replayed on restart, and so do
// the pictures that a Codex is given with it.
func (m *Manager) launch(sp spec, cols, rows int, task *string, pictures []string, managed bool) (run *process, argv []string, perr *protocol.Error) {
	m.mu.Lock()
	hold := m.hold
	m.mu.Unlock()
	argv = sp.command
	if len(argv) == 0 {
		argv = defaultShell()
	}
	path, program, args, perr := m.find(argv, sp.cwd, task)
	if perr != nil {
		return nil, nil, perr
	}
	for _, picture := range pictures {
		args = append(args, "--image", picture) // after the task, which it would take for one more
	}

	// Where a script is the program, only the command says whose it is.
	name := path
	if len(program) > 1 {
		name = argv[0]
	}
	login, perr := m.login(argv, sp.account, sp.cwd)
	if perr != nil {
		return nil, nil, perr
	}
	if sp.resume {
		if !conversationIn(claudeHome(login), sp.conversation) {
			login.Done()
			return nil, nil, protocolError(protocol.ErrNotFound, "%s", noConversation)
		}
		var err error
		if args, err = resumeArguments(args, sp.conversation); err != nil {
			login.Done()
			return nil, nil, protocolError(protocol.ErrInvalidRequest, "%v", err)
		}
	}
	// A conversation that goes on may have begun as a direct task, and been
	// told that it can ask its user.
	direct := task != nil || sp.resume
	var env []string
	if managed {
		env = buildEnv(login.environ(managedEnv()), login.vars(sp.env), login.Env)
	} else {
		extra := m.reportEnv(sp.key)
		if direct && extra != nil {
			extra["WORKY_WORKER_URL"] = strings.TrimSuffix(extra[envReport], "/v1/report/"+sp.key) + "/v1/worker"
			extra["WORKY_WORKER_TOKEN"] = "direct:" + sp.key
		}
		env = buildEnv(login.environ(os.Environ()), login.vars(sp.env), login.Env, extra)
	}
	hooks := m.claudeHooks(name, append([]string{path}, program[1:]...), managed, claudeHome(login), sp.cwd, sp.key, args, env)
	args, remove, err := claudeArguments(name, args, sp.cwd, login.Env[envClaudeConfig], sp.statusLine, &hooks)
	if err != nil {
		login.Done()
		return nil, nil, protocolError(protocol.ErrSpawnFailed, "%v", err)
	}
	if hooks.url != "" && !slices.ContainsFunc(env, func(entry string) bool { return strings.HasPrefix(entry, envCursor+"=") }) {
		env = append(env, envCursor+"=1")
	}
	// The process has the files it was given until it is done.
	var server CodexServer
	cleanup := func() {
		if server != nil {
			server.Close()
		}
		remove()
		login.Done()
	}
	defer func() {
		if run == nil {
			cleanup()
		}
	}()
	if !managed {
		if server = m.codexServer(name, sp.key, sp.cwd, append([]string{path}, program[1:]...), args, env); server != nil {
			args, env = append(server.Arguments(), args...), buildEnv(env, server.Env())
		}
	}
	if path, args, err = launchCommand(path, append(program[1:len(program):len(program)], args...)); err != nil {
		return nil, nil, protocolError(protocol.ErrSpawnFailed, "%v", err)
	}

	pty, err := xpty.NewPty(cols, rows)
	if err != nil {
		return nil, nil, protocolError(protocol.ErrInternal, "open pty: %v", err)
	}

	cmd := exec.Command(path, args...)
	cmd.Dir, cmd.Env = sp.cwd, env
	cmd.SysProcAttr = sysProcAttr()
	run = &process{
		direct: direct,
		hooked: hooks.url != "",
		viewed: hooks.url != "" || server != nil,
		home:   claudeHome(login),
		pty:    pty,
		output: make(chan []byte, 32),
		over:   make(chan struct{}),
		cmd:    cmd,
		input:  make(chan []byte, 256),
		hold:   hold,
		exited: make(chan struct{}),
		done:   make(chan struct{}),
		told:   make(chan struct{}),
	}
	run.ctx, run.cancel = context.WithCancel(context.Background())
	// Reading begins before there is something to read, and goes on whatever
	// becomes of it. macOS throws away what a program put out and nobody read
	// when the program is gone, which can be at once.
	reading := make(chan struct{})
	go run.read(reading)
	<-reading
	run.cleanup, run.account = cleanup, login.Account
	if server != nil && server.Gate() != nil {
		run.gate, run.enter = server.Gate(), server.Enter
		return run, argv, nil
	}
	if err := pty.Start(cmd); err != nil {
		run.cancel()
		close(run.over)
		_ = pty.Close()
		return nil, nil, protocolError(protocol.ErrSpawnFailed, "%v", err)
	}
	return run, argv, nil
}

// find returns the path of a command's program, the program as it is started
// and its arguments. It also makes sure of the directory to start in.
func (m *Manager) find(argv []string, cwd string, task *string) (path string, program, args []string, perr *protocol.Error) {
	fail := func(perr *protocol.Error) (string, []string, []string, *protocol.Error) { return "", nil, nil, perr }
	if info, err := os.Stat(cwd); err != nil || !info.IsDir() {
		return fail(protocolError(protocol.ErrInvalidRequest, "cwd %q is not a directory", cwd))
	}
	m.mu.Lock()
	env := m.env
	m.mu.Unlock()
	if env != nil {
		env.Touch()
	}
	program, args, perr = agentCommand(argv, task)
	if perr != nil {
		return fail(perr)
	}
	path, err := exec.LookPath(commandPath(program[0], cwd))
	if errors.Is(err, exec.ErrNotFound) && env != nil {
		env.Update()
		path, err = exec.LookPath(commandPath(program[0], cwd))
	}
	if err != nil {
		return fail(protocolError(protocol.ErrSpawnFailed, "%v", err))
	}
	return path, program, args, nil
}

// reportEnv returns the variables that let a program report about the session
// with the given key.
func (m *Manager) reportEnv(key string) map[string]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.reportURL == "" {
		return nil
	}
	return map[string]string{envReport: m.reportURL + key, envDaemon: m.executable}
}

// commandPath returns what to look up to find the program called name. A
// relative path means what it would mean in a shell started in cwd, not in
// the daemon's own directory.
func commandPath(name, cwd string) string {
	if filepath.IsAbs(name) || !strings.ContainsAny(name, "/"+string(filepath.Separator)) {
		return name
	}
	return filepath.Join(cwd, name)
}

// Close ends a session and forgets it. It returns once the program is gone,
// which can take a few seconds.
func (m *Manager) Close(id string) *protocol.Error {
	// Ownership never changes and a managed session cannot restart.
	if s, ok := m.Get(id); ok {
		if info := s.Info(); info.Managed != nil && info.Status == protocol.StatusRunning {
			return protocolError(protocol.ErrInUse, "cancel run %s to stop this session", info.Managed.RunID)
		}
	}
	m.mu.Lock()
	s, ok := m.sessions[id]
	if ok {
		delete(m.sessions, id)
		for i, other := range m.order {
			if other == s {
				m.order = append(m.order[:i], m.order[i+1:]...)
				break
			}
		}
		m.closing[s] = struct{}{}
	}
	m.mu.Unlock()
	if !ok {
		return protocolError(protocol.ErrNotFound, "no session %q", id)
	}

	s.close()
	m.mu.Lock()
	delete(m.closing, s)
	m.mu.Unlock()
	m.emitMu.Lock()
	m.deliver(protocol.EventSessionClosed, protocol.SessionIDParams{SessionID: id})
	m.emitMu.Unlock()
	m.saveSoon()
	return nil
}

// Shutdown ends every session's process. The sessions stay in the file, for
// the next Open.
func (m *Manager) Shutdown() {
	// First, so that every session there is gets into the file.
	m.mu.Lock()
	m.stopping = true
	m.mu.Unlock()
	m.freeze()
	m.mu.Lock()
	sessions := slices.AppendSeq(slices.Clone(m.order), maps.Keys(m.closing))
	m.mu.Unlock()
	var wg sync.WaitGroup
	for _, s := range sessions {
		wg.Go(s.close)
	}
	wg.Wait()
}

// begun is what times are counted from that must not jump when someone sets
// the clock.
var begun = time.Now()

// wrote notes that the process put something out just now.
func (r *process) wrote() { r.lastRead.Store(int64(time.Since(begun))) }

// wroteAt returns when the process last put something out.
func (r *process) wroteAt() time.Time { return begun.Add(time.Duration(r.lastRead.Load())) }

// process is one run of a session's command, in a PTY of its own.
type process struct {
	direct   bool
	hooked   bool      // it is a Claude that calls the daemon
	viewed   bool      // its conversation can be shown once it has one
	heard    bool      // it has said which conversation it is in, protected by Session.mu
	home     string    // the directory of a Claude
	question *question // protected by Session.mu
	pty      xpty.Pty
	output   chan []byte   // what was read from the PTY, closed at its end
	over     chan struct{} // closed when nobody waits for output any more
	cmd      *exec.Cmd
	ctx      context.Context
	cancel   context.CancelFunc
	input    chan []byte
	hold     time.Duration // see SetHold
	cleanup  func()        // removes what was made for the process alone
	account  string        // what it runs with, see Accounts
	exited   chan struct{} // closed when the process is gone
	done     chan struct{} // closed when its output is logged as well
	told     chan struct{} // closed when the session says so too
	endOnce  sync.Once     // cancellation can race daemon shutdown

	// gate is what the program waits for before it starts, or nil, and enter
	// says whether it does with the answer. startMu guards cmd.Process and
	// ending as long as it has not started.
	gate    *Gate
	enter   func(choice int) bool
	startMu sync.Mutex
	ending  bool

	// held is set when the terminal was still in use after the process was
	// gone. It is not to be read before done.
	held bool

	lastRead atomic.Int64 // when it last put something out, as the time since begun

	// ptyMu keeps the PTY from being closed while it is written to or
	// resized, and from being used after it is closed.
	ptyMu     sync.RWMutex
	ptyClosed bool
	// ptyGone is set when the PTY had to be closed under a write that was
	// stuck, without ptyMu. resizeMu is what keeps that from happening in
	// the middle of a resize.
	ptyGone  atomic.Bool
	resizeMu sync.Mutex
}

// Session is a command running in a PTY, and what is left of it when the
// command is done.
type Session struct {
	// Log holds the session's output.
	Log *termlog.Log

	mgr *Manager

	// restartMu is held while the command is started again.
	restartMu sync.Mutex

	// sizeMu is held while a size change is applied, so sizes reach the log
	// and the PTY in the order they were set.
	sizeMu sync.Mutex

	mu    sync.Mutex
	info  protocol.Session
	spec  spec
	run   *process // the last run, nil when there was none since the daemon started
	owner any      // key of the size owner, nil when there is none
	// ownerSince is where the log ended when owner took the size. The daemon
	// answered the queries before it itself.
	ownerSince uint64
	closed     bool
	ended      chan struct{} // closed when close is through

	reported time.Time // when the program last reported a state

	// See sleep.go.
	settled bool      // the program said that nothing goes on by itself
	viewers int       // how many clients show the session
	left    time.Time // when one last began or stopped to
	dozing  bool      // the program ends to go on later
	woken   bool      // it does, and has done nothing since

	// What the output says about the session. See activity.go.
	scan       titleScanner
	quiet      *time.Timer // fires when the output has stopped
	titleTimer *time.Timer // set while a title change is waiting to be reported

	// Output that waits for a client to take the size. See SetHold.
	holding   bool
	held      []byte
	holdTimer *time.Timer

	task string // what the title last said the program works on

	typing typing // see Typed

	// reserved is an offset the log has not reached. See store.go.
	reserved uint64
}

// begin makes run the session's process. The caller holds s.mu.
func (s *Session) begin(run *process, argv []string) {
	s.run = run
	s.info.Command, s.info.Account = argv, run.account
	s.info.Question = nil
	s.info.Readable, s.info.Opening, s.info.Agents = false, run.viewed, nil
	s.info.Conversation, s.info.Limited = s.spec.conversation, false
	s.typing = typing{}
	s.info.Status, s.info.ExitCode = protocol.StatusRunning, nil
	if s.woken = s.info.Asleep && s.spec.resume; s.woken {
		s.left = time.Now() // which it rests from
	}
	s.info.Asleep, s.dozing, s.settled = false, false, false
	s.info.State, s.info.StateAt = nil, nil
	s.scan = titleScanner{}
	if !s.spec.resume { // or it is still about the same, with the same model
		s.info.Title, s.info.Model, s.task = "", "", ""
	}
	s.setActivity(protocol.ActivityBusy)
	run.wrote()
	s.stopTimers()
	s.quiet = time.AfterFunc(idleAfter, s.goIdle)
	if s.holding = s.owner == nil && run.hold > 0; s.holding {
		s.holdTimer = time.AfterFunc(run.hold, func() {
			s.mu.Lock()
			var e effects
			if s.run == run {
				e = s.unhold()
			}
			s.mu.Unlock()
			s.apply(e)
		})
	}
}

// follow starts to carry a process's output and input.
func (s *Session) follow(run *process) {
	readDone := make(chan struct{})
	go s.readLoop(run, readDone)
	go run.writeLoop()
	go s.waitLoop(run, readDone)
}

// show puts something into the terminal while its program has not started.
func (s *Session) show(text string) {
	s.mu.Lock()
	e := s.take([]byte(text))
	s.mu.Unlock()
	s.apply(e)
}

// pass waits at the gate, if there is one, and starts the program. It reports
// whether that runs.
func (s *Session) pass(run *process) bool {
	if run.gate == nil {
		return true
	}
	s.show(run.gate.text)
	<-run.gate.Done()
	defer run.gate.pass()
	if choice := run.gate.Choice(); choice < 0 || !run.enter(choice) {
		return false
	}
	s.show("\x1b[H\x1b[2J\x1b[3J")
	if err := run.start(); err != nil {
		s.show("workyd: " + err.Error() + "\r\n")
		return false
	}
	return true
}

// start starts a program that has waited, unless its session has ended.
func (r *process) start() error {
	r.startMu.Lock()
	defer r.startMu.Unlock()
	if r.ending {
		return os.ErrClosed
	}
	return r.pty.Start(r.cmd)
}

// program returns the process, or nil when it has not started.
func (r *process) program() *os.Process {
	r.startMu.Lock()
	defer r.startMu.Unlock()
	return r.cmd.Process
}

// Info returns a snapshot of the session.
func (s *Session) Info() protocol.Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.info
}

// Closed reports whether the session has been closed.
func (s *Session) Closed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// A managed session has just one process for the lifetime of the attempt.
func (s *Session) process() *process {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.run
}

// Done closes after the process exits and the last PTY bytes are logged.
func (s *Session) Done() <-chan struct{} {
	if r := s.process(); r != nil {
		return r.done
	}
	return nil
}

func (s *Session) PID() int {
	if r := s.process(); r != nil {
		if p := r.program(); p != nil {
			return p.Pid
		}
	}
	return 0
}

func (s *Session) ExitCode() *int {
	if r := s.process(); r != nil {
		select {
		case <-r.done:
			if state := r.cmd.ProcessState; state != nil {
				code := state.ExitCode()
				return &code
			}
		default:
		}
	}
	return nil
}

// Stop terminates the process without discarding its session or log.
func (s *Session) Stop() {
	if r := s.process(); r != nil {
		r.end()
	}
}

// read passes on what the PTY gives. A read cannot be broken off while
// something holds on to the terminal, so this can outlast the process.
func (r *process) read(reading chan<- struct{}) {
	defer close(r.output)
	buf := make([]byte, 32<<10)
	close(reading)
	for {
		n, err := r.pty.Read(buf)
		if n > 0 {
			r.wrote()
			select {
			case r.output <- slices.Clone(buf[:n]):
			case <-r.over:
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// readLoop logs what the process puts out, until the end of that or until
// nobody waits for more.
func (s *Session) readLoop(run *process, done chan<- struct{}) {
	defer close(done)
	defer func() {
		s.mu.Lock()
		e := s.unhold()
		s.mu.Unlock()
		s.apply(e)
	}()
	for {
		var p []byte
		var more bool
		select {
		case p, more = <-run.output:
		case <-run.over:
			// What was read already still counts.
			select {
			case p, more = <-run.output:
			default:
			}
		}
		if !more {
			return
		}
		// Under the lock, so a client that takes the size meanwhile knows
		// exactly which queries were left for it.
		s.mu.Lock()
		e := s.take(p)
		s.mu.Unlock()
		s.apply(e)
	}
}

// effects is what is left to do after output was taken, without the lock.
type effects struct {
	answers int  // queries for the daemon to answer
	active  bool // the session's activity changed
	reserve bool // the file has to be written before more output comes
}

func (e *effects) add(more effects) {
	e.answers += more.answers
	e.active = e.active || more.active
	e.reserve = e.reserve || more.reserve
}

// take logs output, or keeps it while it is held back. It is read in any
// case: macOS throws away what nobody read when a program ends. The caller
// holds s.mu.
func (s *Session) take(p []byte) (e effects) {
	if s.dozing {
		return e // a farewell would be all there is to see
	}
	if s.holding && len(s.held)+len(p) <= maxHeld {
		s.held = append(s.held, p...)
		return e
	}
	e = s.unhold()
	e.add(s.log(p))
	return e
}

// unhold logs what was held back, and ends that. The caller holds s.mu.
func (s *Session) unhold() (e effects) {
	if !s.holding {
		return e
	}
	s.holdTimer.Stop()
	if held := s.held; len(held) > 0 {
		e = s.log(held)
	}
	s.holding, s.held = false, nil
	return e
}

// log adds output to the log. The caller holds s.mu.
func (s *Session) log(p []byte) (e effects) {
	queries := s.Log.Write(p)
	if s.owner == nil {
		e.answers = queries
	}
	e.active = s.observe(p)
	e.reserve = s.reserveOffsets()
	return e
}

func (s *Session) apply(e effects) {
	if e.reserve {
		s.mgr.save()
	}
	if e.active {
		s.mgr.emitUpdated(s)
	}
	// Some programs wait for this answer before they start, and without a
	// size owner no client will send it.
	if e.answers > 0 {
		s.Input([]byte(strings.Repeat(primaryDAReply, e.answers)))
	}
}

// writeLoop writes queued input to the PTY. A process that stops reading
// blocks only this goroutine.
func (r *process) writeLoop() {
	for {
		select {
		case <-r.ctx.Done():
			return
		case p := <-r.input:
			r.ptyMu.RLock()
			var err error
			if r.ptyClosed || r.ptyGone.Load() {
				err = os.ErrClosed
			} else {
				_, err = r.pty.Write(p)
			}
			r.ptyMu.RUnlock()
			if err != nil {
				return
			}
		}
	}
}

// resize changes the size of the PTY, if it is still open.
func (r *process) resize(session string, cols, rows int) {
	r.ptyMu.RLock()
	defer r.ptyMu.RUnlock()
	r.resizeMu.Lock()
	defer r.resizeMu.Unlock()
	if r.ptyClosed || r.ptyGone.Load() {
		return
	}
	if err := r.pty.Resize(cols, rows); err != nil {
		slog.Warn("resize pty", "session", session, "err", err)
	}
}

// end takes the terminal away from the process, as closing a terminal's
// window does, and kills it when it does not leave. The same goes for those
// it runs in its group, which can be what holds on to the terminal.
func (r *process) end() {
	r.endOnce.Do(r.terminate)
}

func (r *process) terminate() {
	if r.gate != nil {
		r.startMu.Lock()
		r.ending = true
		r.startMu.Unlock()
		r.gate.Answer(noAnswer)
	}
	program := r.program()
	over := program == nil
	select {
	case <-r.exited:
		// Its id may be another process's by now.
		over = true
	default:
		if !over {
			hangup(program)
		}
	}
	// Beside the wait, because on Windows this can last until the process is
	// gone.
	go r.closePty()
	limit := time.After(hangupLimit)
	select {
	case <-r.done:
		if r.held && !over {
			<-limit
			kill(program)
		}
	case <-limit:
		if !over {
			kill(program)
		}
	}
	r.cancel()
}

// abandon ends a process that nothing follows yet.
func (r *process) abandon() {
	r.cancel()
	program := r.program()
	if program != nil {
		_ = program.Kill()
	}
	// Closing a console on Windows can wait for its output to be read.
	go func() {
		for range r.output {
		}
	}()
	r.closePty()
	if program != nil {
		_ = xpty.WaitProcess(context.Background(), r.cmd)
	}
	r.cleanup()
}

// dropSlave closes this process's copy of the slave end. A console has none.
func (r *process) dropSlave() {
	if unix, ok := r.pty.(*xpty.UnixPty); ok {
		_ = unix.Slave().Close()
	}
}

// closePty closes the PTY once nothing is using it.
func (r *process) closePty() {
	deadline := time.Now().Add(writeLimit)
	for !r.ptyMu.TryLock() {
		if time.Now().After(deadline) {
			// A write is stuck on a program that reads nothing. Closing the
			// PTY is what ends that write.
			r.resizeMu.Lock()
			r.ptyGone.Store(true)
			_ = r.pty.Close()
			r.resizeMu.Unlock()
			r.ptyMu.Lock()
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	defer r.ptyMu.Unlock()
	if !r.ptyClosed {
		r.ptyClosed = true
		if !r.ptyGone.Load() {
			_ = r.pty.Close()
		}
	}
}

func (s *Session) waitLoop(run *process, readDone <-chan struct{}) {
	defer close(run.told)
	if s.pass(run) {
		_ = xpty.WaitProcess(run.ctx, run.cmd)
	}
	close(run.exited)
	// The process had its own copy of the slave end. Without ours, reading
	// ends when the last one that uses the terminal is gone.
	run.dropSlave()

	// Let the last output arrive before closing the PTY under the reader.
	// Quiet counts from the exit: a program that was silent before its last
	// words has not been read to the end yet.
	exited := time.Now()
	deadline := exited.Add(drainLimit)
drain:
	for time.Now().Before(deadline) {
		last := run.wroteAt()
		if last.Before(exited) {
			last = exited
		}
		// Output that waits to be logged is no silence.
		left := drainQuiet - time.Since(last)
		if len(run.output) > 0 {
			left = max(left, 10*time.Millisecond)
		}
		if left <= 0 {
			break
		}
		select {
		case <-readDone:
			break drain
		case <-time.After(left):
		}
	}
	select {
	case <-readDone:
	default:
		run.held = seesEnd
	}
	run.closePty()
	if !seesEnd {
		<-readDone // which the closed console sees to, after its last words
	}
	close(run.over)
	<-readDone
	run.cancel()
	run.cleanup()
	close(run.done)

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.info.Status, s.info.Opening = protocol.StatusExited, false
	s.info.Question = nil
	// One that sleeps still has the state it was put to sleep in.
	if s.info.Asleep = s.dozing; !s.dozing {
		s.info.State, s.info.StateAt = nil, nil
	}
	if s.info.Activity != protocol.ActivityIdle {
		s.setActivity(protocol.ActivityIdle)
	}
	if state := run.cmd.ProcessState; state != nil && !s.dozing {
		code := state.ExitCode()
		s.info.ExitCode = &code
	}
	s.mu.Unlock()

	s.Log.Wake()
	s.mgr.emitUpdated(s)
	s.mgr.saveSoon()
}

// close ends the session's process and returns when it is gone. Another call
// waits for the first.
func (s *Session) close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		<-s.ended
		return
	}
	defer close(s.ended)
	s.closed = true
	s.stopTimers()
	id, run := s.info.ID, s.run
	s.mu.Unlock()

	if run != nil {
		run.end()
		// Callers go on to delete the directory the process ran in, which
		// fails on Windows while the process still exists.
		select {
		case <-run.done:
		case <-time.After(closeLimit):
			slog.Warn("session process did not exit in time", "session", id)
		}
	}
	s.Log.Wake()
}

// Input queues bytes to be written to the PTY. Input for a session that has
// exited, or that has stopped reading for a long time, is dropped.
func (s *Session) Input(p []byte) {
	if len(p) == 0 {
		return
	}
	s.mu.Lock()
	live := !s.closed && s.info.Status == protocol.StatusRunning
	run := s.run
	s.mu.Unlock()
	if !live {
		return
	}
	if run.gate != nil {
		if show, ok := run.gate.typed(string(p)); ok {
			if show != "" {
				s.show(show)
			}
			return
		}
	}
	select {
	case run.input <- append([]byte(nil), p...):
	default:
		slog.Warn("dropping input for a session that is not reading", "session", s.info.ID)
	}
}

// IsOwner reports whether key is the session's size owner.
func (s *Session) IsOwner(key any) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.owner != nil && s.owner == key
}

// Resize sets the session's size and makes key, which belongs to clientID,
// its size owner. It returns where the log ended when key took the size:
// queries in the output before that point are not key's to answer.
func (s *Session) Resize(key any, clientID string, cols, rows int) (since uint64, perr *protocol.Error) {
	if !validSize(cols, rows) {
		return 0, protocolError(protocol.ErrInvalidRequest, "size %dx%d is out of range", cols, rows)
	}

	s.sizeMu.Lock()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		s.sizeMu.Unlock()
		return 0, protocolError(protocol.ErrNotFound, "session is closed")
	}
	sizeChanged := s.info.Cols != cols || s.info.Rows != rows
	ownerChanged := s.owner != key
	var held effects
	if ownerChanged {
		s.owner = key
		s.ownerSince = s.Log.Head()
		held = s.unhold()
	}
	since = s.ownerSince
	s.info.SizeOwner = &clientID
	s.info.Cols, s.info.Rows = cols, rows
	run := s.run
	s.mu.Unlock()

	if sizeChanged {
		// The log hears first, so what the program draws in answer to its new
		// size is laid out at that size.
		s.Log.Resize(uint16(cols), uint16(rows))
		if run != nil {
			run.resize(s.info.ID, cols, rows)
		}
	}
	s.sizeMu.Unlock()

	s.apply(held)
	if sizeChanged || ownerChanged {
		s.mgr.emitUpdated(s)
	}
	return since, nil
}

// Repaint makes a full-screen program draw its screen again. A client whose
// stream began partway through knows the program's modes, and not what was on
// the screen. Programs draw everything when their size changes, and only then,
// so it changes for a moment.
func (s *Session) Repaint() {
	if !s.Log.AltScreen() || !s.shape(-1) {
		return
	}
	// A program that is busy could take two changes at once for none. It has
	// noticed the first one when it draws.
	head := s.Log.Head()
	for deadline := time.Now().Add(repaintLimit); s.Log.Head() == head && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	s.shape(0)
}

// shape sets the terminal to the session's size with some rows more. It
// reports whether there is a program that sees that.
func (s *Session) shape(more int) bool {
	s.sizeMu.Lock()
	defer s.sizeMu.Unlock()
	s.mu.Lock()
	closed, live := s.closed, !s.closed && s.info.Status == protocol.StatusRunning
	id, run, cols, rows := s.info.ID, s.run, s.info.Cols, s.info.Rows+more
	s.mu.Unlock()
	if !live || rows < 1 {
		if more == 0 && !closed {
			// The program ended while its size was another for a moment. The
			// log goes back to the session's size, or the next program in it
			// would be laid out a row short.
			s.Log.Resize(uint16(cols), uint16(rows))
		}
		return false
	}
	s.Log.Resize(uint16(cols), uint16(rows))
	run.resize(id, cols, rows)
	return true
}

// Release gives up size ownership if key holds it.
func (s *Session) Release(key any) {
	s.mu.Lock()
	if s.owner == nil || s.owner != key || s.closed {
		s.mu.Unlock()
		return
	}
	s.owner = nil
	s.info.SizeOwner = nil
	s.mu.Unlock()

	s.mgr.emitUpdated(s)
}

// Rename changes the session's name.
func (s *Session) Rename(name string) {
	s.mu.Lock()
	if s.closed || s.info.Name == name {
		s.mu.Unlock()
		return
	}
	s.info.Name = name
	s.mu.Unlock()

	s.mgr.emitUpdated(s)
	s.mgr.saveSoon()
}

func newID(prefix string) string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err) // the system's random source is broken
	}
	return prefix + hex.EncodeToString(b[:])
}

// NewClientID returns an id for a client connection.
func NewClientID() string { return newID("c_") }

// defaultShell returns the command for the user's shell.
func defaultShell() []string {
	if runtime.GOOS == "windows" {
		found := findPrograms("pwsh", "powershell")
		for _, name := range []string{"pwsh", "powershell"} {
			if found[name] != "" {
				return []string{name + ".exe"}
			}
		}
	}
	return []string{userenv.Shell()}
}

// utf8Locale is the name of a UTF-8 locale that is always there.
var utf8Locale = map[bool]string{true: "UTF-8", false: "C.UTF-8"}[runtime.GOOS == "darwin"]

// envCursor has Claude Code show the terminal's own cursor in its input. It draws
// one there instead for some accounts, and then nothing tells that the input has
// the focus. See findInput in package claude.
const envCursor = "CLAUDE_CODE_ACCESSIBILITY"

// buildEnv returns base with each of extra applied on top, one entry per
// variable. Off Windows it also describes the terminal the clients emulate.
func buildEnv(base []string, extra ...map[string]string) []string {
	fold := func(key string) string { return key }
	if runtime.GOOS == "windows" {
		fold = strings.ToUpper // names are case-insensitive there
	}

	index := make(map[string]int)
	var env []string
	set := func(key, value string) {
		entry := key + "=" + value
		if i, ok := index[fold(key)]; ok {
			env[i] = entry
			return
		}
		index[fold(key)] = len(env)
		env = append(env, entry)
	}

	for _, entry := range base {
		if key, value, ok := strings.Cut(entry, "="); ok && key != "" {
			set(key, value)
		}
	}
	if runtime.GOOS != "windows" {
		set("TERM", "xterm-256color")
		set("COLORTERM", "truecolor")
	} else if i, ok := index["TERM"]; ok && strings.EqualFold(env[i], "TERM=dumb") {
		// The daemon has that from whoever started it, and it is not so here:
		// Codex would ask whether to start at all.
		env[i] = "TERM=xterm-256color"
	}
	for _, vars := range extra {
		for key, value := range vars {
			set(key, value)
		}
	}
	// Without one of these, programs take text for ASCII. A terminal sets
	// them where the system does not.
	if runtime.GOOS != "windows" && !slices.ContainsFunc([]string{"LC_ALL", "LC_CTYPE", "LANG"}, func(name string) bool {
		i, ok := index[name]
		return ok && env[i] != name+"="
	}) {
		set("LC_CTYPE", utf8Locale)
	}
	return env
}
