// Package codex is the source for Codex. A session that runs it gets a server of
// its own, codex app-server, which does the work. The terminal shows that with
// codex --remote, and the daemon is a second client of the same conversation.
//
// OpenAI calls the server experimental. So it is asked what it can do before
// the terminal starts, and with any doubt the session runs Codex as ever and
// has its terminal only.
package codex

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/session"
	"github.com/sirin-interact/worky/daemon/internal/tie"
)

// The first version whose terminal shows a server on a Unix socket the way the
// source needs it.
var oldest = [3]int{0, 180, 0}

// needed are the methods that the source cannot do without.
var needed = []string{
	"account/read", "config/read", "config/value/write", "thread/backgroundTerminals/clean", "thread/compact/start", "thread/items/list", "thread/items/read", "thread/loaded/list",
	"thread/read", "thread/resume", "thread/settings/update", "thread/turns/list", "thread/unsubscribe", "turn/interrupt", "turn/start", "turn/steer",
}

// Tests change these.
var (
	// How long a session waits for its server before it does without.
	startLimit = 5 * time.Second
	// How long a server gets to end by itself.
	endLimit = 4 * time.Second
	// How often a server that ends by itself is started again, and in what time.
	mostStarts  = 3
	startsCount = 10 * time.Minute
	// How long it waits after a start that failed.
	startPause = time.Second
)

const (
	// envToken has the token for a server that listens on a port. The terminal
	// is told the name of the variable, so the token is in no command line.
	envToken = "WORKY_CODEX_TOKEN"
	// The longest path of a socket that every system takes.
	maxSocket = 100
	// What a server can say before there is a source to hear it.
	maxEarly = 10000
)

// Servers has the servers of all sessions.
type Servers struct {
	dir string // of the sockets

	mu     sync.Mutex
	closed bool
	byKey  map[string]*server // by the key of the run
	// ports has the programs that do not listen on a socket here.
	ports map[string]bool
}

// NewServers returns an empty set. dir is for the sockets, and is emptied.
func NewServers(dir string) *Servers {
	_ = os.RemoveAll(dir)
	return &Servers{dir: dir, byKey: make(map[string]*server), ports: make(map[string]bool)}
}

// Close ends the servers there still are.
func (s *Servers) Close() {
	s.mu.Lock()
	s.closed = true
	var all []*server
	for _, one := range s.byKey {
		all = append(all, one)
	}
	s.mu.Unlock()
	var wg sync.WaitGroup
	for _, one := range all {
		wg.Go(one.Close)
	}
	wg.Wait()
	_ = os.RemoveAll(s.dir)
}

func (s *Servers) find(key string) *server {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.byKey[key]
}

// Start starts a server for a Codex, or returns nil when that has to do without
// one. The user is not told: nothing is wrong with their Codex.
func (s *Servers) Start(p session.CodexStart) session.CodexServer {
	r, ok := understand(p.Args)
	if !ok {
		return nil
	}
	one := &server{all: s, start: p, asks: r}
	one.ctx, one.cancel = context.WithCancel(context.Background())
	ctx, cancel := context.WithTimeout(one.ctx, startLimit)
	defer cancel()
	began := time.Now()
	if err := one.open(ctx); err != nil {
		slog.Info("a Codex runs without the agent view", "why", err)
		one.Close()
		return nil
	}
	s.mu.Lock()
	closed := s.closed
	if !closed {
		s.byKey[p.Key] = one
	}
	s.mu.Unlock()
	if closed {
		one.Close()
		return nil
	}
	slog.Debug("a server for Codex", "version", one.version, "took", time.Since(began))
	one.worker.Go(one.keep)
	return one
}

// server is the server of one run of a session.
type server struct {
	all    *Servers
	start  session.CodexStart
	asks   request
	ctx    context.Context
	cancel context.CancelFunc
	worker sync.WaitGroup
	once   sync.Once

	dir                     string
	network, address, token string
	version                 string
	gate                    *session.Gate
	folder                  string // that the gate asks about

	mu    sync.Mutex
	tie   *tie.Tie
	ended chan struct{} // closed when the program of tie has ended
	conn  *conn
	early []message
	src   *Source
}

// open starts the program and makes sure that it can do what is needed.
func (s *server) open(ctx context.Context) error {
	program := s.program()
	s.all.mu.Lock()
	port := s.all.ports[program]
	s.all.mu.Unlock()
	var err error
	if !port {
		if err = s.listen(ctx, false); err == nil {
			return s.check(ctx)
		}
		if errors.Is(err, errOther) || ctx.Err() != nil {
			return err
		}
		s.stop()
	}
	if perr := s.listen(ctx, true); perr != nil {
		return errors.Join(err, perr)
	}
	if !port && program != "" {
		s.all.mu.Lock()
		s.all.ports[program] = true
		s.all.mu.Unlock()
	}
	return s.check(ctx)
}

// program names the file that is run, as it is now.
func (s *server) program() string {
	cmd, err := s.start.Command()
	if err != nil {
		return ""
	}
	path := cmd.Path
	if len(cmd.Args) > 1 {
		path += "|" + cmd.Args[1]
	}
	if info, err := os.Stat(cmd.Path); err == nil {
		path += "|" + info.ModTime().String()
	}
	return path
}

// errOther is for a program that is no server, or none that is known.
var errOther = errors.New("this Codex has no server that is known")

// listen starts the program and connects to it: on a socket in a directory of
// this user's alone, or on a port of this machine that wants a token.
func (s *server) listen(ctx context.Context, port bool) error {
	if s.dir == "" {
		if err := os.MkdirAll(s.all.dir, 0o700); err != nil {
			return err
		}
		dir := filepath.Join(s.all.dir, agentview.NewID(""))
		if err := makePrivate(dir); err != nil {
			return err
		}
		s.dir = dir
	}
	if port {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return err
		}
		s.network, s.address = "tcp", l.Addr().String()
		_ = l.Close()
		s.token = agentview.NewID("") + agentview.NewID("") + agentview.NewID("")
		if err := os.WriteFile(filepath.Join(s.dir, "token"), []byte(s.token), 0o600); err != nil {
			return err
		}
	} else {
		s.network, s.address, s.token = "unix", filepath.Join(s.dir, "s"), ""
		if len(s.address) > maxSocket {
			return errors.New("the path is too long for a socket")
		}
	}
	return s.run(ctx)
}

func (s *server) url() string {
	if s.network == "unix" {
		return "unix://" + s.address
	}
	return "ws://" + s.address
}

// run starts the program at its address, and connects to it.
func (s *server) run(ctx context.Context) error {
	args := []string{"app-server"}
	args = append(args, s.asks.server...)
	args = append(args, "--listen", s.url())
	if s.network == "unix" {
		_ = os.Remove(s.address) // what a server that was killed left
	} else {
		args = append(args, "--ws-auth", "capability-token", "--ws-token-file", filepath.Join(s.dir, "token"))
	}
	cmd, err := s.start.Command(args...)
	if err != nil {
		return err
	}
	last := &words{}
	cmd.Stderr, cmd.WaitDelay = last, time.Second
	t, err := tie.Start(cmd)
	if err != nil {
		return err
	}
	ended := make(chan struct{})
	s.worker.Go(func() {
		_ = t.Wait()
		close(ended)
	})
	s.mu.Lock()
	s.tie, s.ended = t, ended
	s.mu.Unlock()
	for wait := 5 * time.Millisecond; ; wait = min(2*wait, 100*time.Millisecond) {
		c, err := dial(ctx, s.network, s.address, s.token)
		if err == nil {
			s.worker.Go(func() { c.read(s.tell) })
			s.mu.Lock()
			s.conn = c
			s.mu.Unlock()
			return s.greet(ctx, c)
		}
		select {
		case <-ended:
			if text := last.String(); strings.Contains(text, "Usage:") || strings.Contains(text, "--help") {
				return errOther // it did not take the arguments
			} else {
				return errors.New("codex app-server ended: " + text)
			}
		case <-ctx.Done():
			return errors.New("codex app-server does not listen in time")
		case <-time.After(wait):
		}
	}
}

// words keeps the first that a program says.
type words struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (w *words) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if room := 2<<10 - w.buf.Len(); room > 0 {
		w.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func (w *words) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return agentview.Line(w.buf.String())
}

// quiet are notifications that nobody here needs.
var quiet = []string{
	"account/rateLimits/updated", "account/updated", "app/list/updated", "command/exec/outputDelta", "item/fileChange/outputDelta",
	"item/mcpToolCall/progress", "mcpServer/startupStatus/updated", "process/outputDelta", "remoteControl/status/changed", "skills/changed",
	"thread/readState/changed", "turn/diff/updated",
}

func (s *server) greet(ctx context.Context, c *conn) error {
	var hello struct {
		Agent string `json:"userAgent"`
	}
	err := c.ask(ctx, "initialize", object{
		"clientInfo":   object{"name": "worky", "title": "Worky", "version": "1"},
		"capabilities": object{"experimentalApi": true, "optOutNotificationMethods": quiet},
	}, &hello)
	if err != nil {
		if refused(err) {
			return errOther
		}
		return err
	}
	s.version = versionText.FindString(hello.Agent)
	return c.write(ctx, object{"method": "initialized"})
}

var versionText = regexp.MustCompile(`\d+\.\d+\.\d+`)

func newEnough(version string) bool {
	parts := strings.Split(version, ".")
	if len(parts) != len(oldest) {
		return false
	}
	for i, least := range oldest {
		if n, err := strconv.Atoi(parts[i]); err != nil || n != least {
			return err == nil && n > least
		}
	}
	return true
}

// check makes sure that the server is one that the source knows how to use,
// and finds out whether Codex has a decision about the folder.
func (s *server) check(ctx context.Context) error {
	if !newEnough(s.version) {
		return errors.New("Codex " + cmp.Or(s.version, "of an unknown version") + " is too old")
	}
	// The server names all there are when it is asked for one that is not.
	has := known(s.conn.call(ctx, "worky/none", object{}, nil))
	for _, method := range needed {
		if !slices.Contains(has, method) {
			return errors.New("Codex " + s.version + " has no " + method)
		}
	}
	// Codex has a screen for signing in, which belongs to it alone.
	var is struct {
		Account json.RawMessage `json:"account"`
		Needs   bool            `json:"requiresOpenaiAuth"`
	}
	if err := s.conn.ask(ctx, "account/read", object{"refreshToken": false}, &is); err != nil {
		return err
	}
	if is.Needs && (len(is.Account) == 0 || string(is.Account) == "null") {
		return errors.New("nobody is signed in")
	}
	return s.trust(ctx)
}

// Arguments are the ones that have the terminal show the server.
func (s *server) Arguments() []string {
	args := []string{"--remote", s.url()}
	if s.token != "" {
		args = append(args, "--remote-auth-token-env", envToken)
	}
	return args
}

// Env is what the terminal gets for that.
func (s *server) Env() map[string]string {
	if s.token == "" {
		return nil
	}
	return map[string]string{envToken: s.token}
}

// tell passes a message on to the source, or keeps it until there is one.
func (s *server) tell(m message) {
	s.mu.Lock()
	src := s.src
	if src == nil && len(s.early) < maxEarly {
		s.early = append(s.early, m)
	}
	s.mu.Unlock()
	if src != nil {
		src.hear(m)
	}
}

// connection returns the connection there is now, or nil.
func (s *server) connection() *conn {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn
}

// keep connects again when the connection is lost, and starts the program again
// when that has ended by itself. The terminal comes back to it by itself.
func (s *server) keep() {
	var starts []time.Time
	for {
		s.mu.Lock()
		c, ended := s.conn, s.ended
		s.mu.Unlock()
		select {
		case <-s.ctx.Done():
			return
		case <-c.done:
		}
		c.close()
		s.lost()
		anew := true
		select {
		case <-ended:
		case <-time.After(200 * time.Millisecond):
			anew = s.dialAgain() != nil
		}
		var err error
		if anew {
			starts, err = s.startAgain(starts)
		}
		if s.ctx.Err() != nil {
			s.stop() // Close may have come before the program
			return
		}
		if err != nil {
			slog.Warn("the server of a Codex does not come back", "err", err)
			s.stop()
			s.gone()
			return
		}
		s.back(anew)
	}
}

// startAgain starts the program again, and once more when it does not come up:
// a machine can be busy. starts are the times when that was done before. It
// fails when it was done too often.
func (s *server) startAgain(starts []time.Time) ([]time.Time, error) {
	err := errGone
	for {
		s.stop()
		starts = slices.DeleteFunc(starts, func(t time.Time) bool { return time.Since(t) > startsCount })
		if s.ctx.Err() != nil || len(starts) >= mostStarts {
			return starts, err
		}
		starts = append(starts, time.Now())
		slog.Warn("the server of a Codex has ended and is started again")
		ctx, cancel := context.WithTimeout(s.ctx, startLimit)
		err = s.run(ctx)
		cancel()
		if err == nil {
			return starts, nil
		}
		select {
		case <-time.After(startPause):
		case <-s.ctx.Done():
		}
	}
}

func (s *server) dialAgain() error {
	ctx, cancel := context.WithTimeout(s.ctx, startLimit)
	defer cancel()
	c, err := dial(ctx, s.network, s.address, s.token)
	if err != nil {
		return err
	}
	s.worker.Go(func() { c.read(s.tell) })
	s.mu.Lock()
	s.conn = c
	s.mu.Unlock()
	return s.greet(ctx, c)
}

func (s *server) lost() {
	s.mu.Lock()
	src := s.src
	s.early = nil
	s.mu.Unlock()
	if src != nil {
		src.lost()
	}
}

func (s *server) back(anew bool) {
	s.mu.Lock()
	src := s.src
	s.mu.Unlock()
	if src != nil {
		src.back(anew)
	}
}

func (s *server) gone() {
	s.mu.Lock()
	src := s.src
	s.mu.Unlock()
	if src != nil {
		src.gone()
	}
}

// attach gives the server its source, and the source what came before.
func (s *server) attach(src *Source) {
	s.mu.Lock()
	early := s.early
	s.early = nil
	// The reader waits for s.mu, so nothing overtakes these.
	for _, m := range early {
		src.hear(m)
	}
	s.src = src
	s.mu.Unlock()
}

func (s *server) detach(src *Source) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.src == src {
		s.src = nil
	}
}

// stop ends the program and what it runs, and returns once that is gone.
func (s *server) stop() {
	s.mu.Lock()
	t, c, ended := s.tie, s.conn, s.ended
	s.tie = nil
	s.mu.Unlock()
	if c != nil {
		c.close()
	}
	if t == nil {
		return
	}
	t.Cut()
	select {
	case <-ended:
	case <-time.After(endLimit):
		slog.Warn("the server of a Codex does not end")
	}
}

// Close ends the server, after the terminal has ended.
func (s *server) Close() {
	s.once.Do(func() {
		s.mu.Lock()
		src := s.src
		s.mu.Unlock()
		if src != nil {
			src.leave()
		}
		s.cancel()
		s.stop()
		s.worker.Wait()
		s.all.mu.Lock()
		if s.all.byKey[s.start.Key] == s {
			delete(s.all.byKey, s.start.Key)
		}
		s.all.mu.Unlock()
		if s.dir != "" {
			_ = os.RemoveAll(s.dir)
		}
	})
}

// Gate is what the terminal waits for, or nil.
func (s *server) Gate() *session.Gate { return s.gate }
