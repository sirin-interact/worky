// Package claude is the source for Claude Code: it reads the conversations that
// Claude Code writes, hears its hooks, and types into its terminal.
//
// Hooks say at once what happens, and the conversation says it for good a
// moment later. They meet by the IDs of the tool calls. Nothing here is a
// promise of Claude Code's, so whatever is not as expected is left out, and the
// terminal shows it.
package claude

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/guard"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/session"
)

// Source is the Claude Code of one run of a session.
type Source struct {
	sess *session.Session
	a    *agentview.Agent
	home string // Claude's directory
	cwd  string
	in   agentview.Folder // the same
	live bool             // the program runs and calls the daemon

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	wake   chan struct{}

	// typeMu is held while keys go to the terminal.
	typeMu sync.Mutex

	mu     sync.Mutex
	closed bool
	// declined is that the user does not trust the directory, and Claude ends.
	declined bool
	loops    bool   // that the files are looked at
	conv     string // the conversation
	file     string // where it is, once it is known
	tails    map[string]*tail
	// watchers follow what nobody looks at: the conversation while Claude asks,
	// and that of a subagent while the terminal asks for it.
	watchers map[string]*tail
	calls    map[string]*call
	asks     map[string]*asked
	tasks    map[string]*task
	said     []*spoken
	message  string // the text that was heard last
	status   bool   // a status line has told how full the context is
	window   int64
	sized    string // the model that has this window, without the size in its name
	reading  *reading
	dir      string // of the output files
	follow   map[string]*reader

	turns int
	over  chan struct{} // closed at the end of the turn
	next  bool          // the turn is expected, and nothing says yet that it has begun
	due   bool          // it should begin with a message, of which that is not known
	// proved is that Claude does something in the turn. That it was given a
	// prompt says less: a hook of the user's can keep that from it.
	proved bool
	// compacts is that the turn is for a shorter conversation alone, and rested
	// that nothing went on by itself before.
	compacts, rested bool
	// full is that a limit was reached before that.
	full bool
	// stopped is the prompt that the user has stopped Claude at.
	stopped string
	// queue has what Claude has and has not read, queues counts them, and
	// limited is how the turn before an expected one ended.
	queue   []*waiting
	queues  int
	limited bool
	// When the turn began and the last one ended, and when Claude last took a
	// message from its queue, by its own account.
	beganAt, endedAt, takenAt time.Time

	typing chan struct{} // closed when the keys are through, nil when there are none
	expect *expected
	sent   map[string]string // IDs of what was sent to be queued, by text
	before string            // the mode before a plan
	mode   string
	// free is that Claude can do without asking anything, and without has the modes
	// that it turned out not to have.
	free    bool
	without []protocol.AgentMode
}

// call is a call of a tool that has not ended.
type call struct {
	id, name, agent string
	print           string // of its input, to tell it by
	at              time.Time
	in              toolInput
	ask             string              // the ask that it waits for
	asked           bool                // it has had one
	step            *protocol.AgentStep // while only this has it
	over            bool
	file            string // its output
}

// New returns the source for a session that runs Claude Code, or has run it.
func New(sess *session.Session, a *agentview.Agent) agentview.Source {
	info := sess.Info()
	if session.AgentOf(info.Command[0]) != protocol.AgentClaude {
		return nil
	}
	live := info.Status == protocol.StatusRunning
	if live && !sess.Hooked() {
		return nil // it is too old, or was given settings we do not touch
	}
	c := &Source{
		sess: sess, a: a, home: sess.ClaudeHome(), cwd: info.Cwd, in: agentview.InFolder(info.Cwd), live: live, wake: make(chan struct{}, 1),
		tails: make(map[string]*tail), watchers: make(map[string]*tail), calls: make(map[string]*call), asks: make(map[string]*asked),
		tasks: make(map[string]*task), follow: make(map[string]*reader), sent: make(map[string]string),
	}
	c.free = startsFree(info.Command)
	c.ctx, c.cancel = context.WithCancel(context.Background())
	c.SessionChanged()
	if live && !sess.Heard() {
		c.wg.Go(c.watchTrust)
	}
	return c
}

// Close ends the source.
func (c *Source) Close() {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	c.cancel()
	c.wg.Wait()
}

// SessionChanged looks at what the session knows better.
func (c *Source) SessionChanged() {
	info, heard := c.sess.Info(), c.sess.Heard()
	c.mu.Lock()
	if info.Status != protocol.StatusRunning {
		c.live = false
	}
	live, offered, declined := c.live, c.offered(), c.declined
	c.mu.Unlock()
	if live && !heard {
		return // it may still ask whether to trust the directory, see watchTrust
	}
	if !heard && info.Conversation == "" && !declined {
		c.a.Converse("") // it ended before there was one, and the terminal may say why
	}
	c.converse(info.Conversation)
	draft := live && c.sess.Unsent()
	c.a.Set(func(s *agentview.State) {
		s.Draft, s.Can, s.Modes = draft, nil, nil
		if live {
			s.Can, s.Modes = abilities, offered
		}
	})
}

// abilities are what a client can do with a Claude that runs.
var abilities = []protocol.AgentAbility{
	protocol.CanSend, protocol.CanSendNow, protocol.CanSendFiles, protocol.CanInterrupt,
	protocol.CanSetMode, protocol.CanSetModel, protocol.CanCommands, protocol.CanContext,
}

// converse notes which conversation the session is in.
func (c *Source) converse(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || id == c.conv {
		return
	}
	c.conv, c.file, c.dir, c.said, c.status = id, "", "", nil, false
	c.queue = nil
	clear(c.watchers)
	if !c.live && c.path("") == "" {
		id = "" // there is nothing to read
	}
	c.a.Converse(id)
}

// path returns the file of a conversation, or "" while there is none. The
// caller holds c.mu.
func (c *Source) path(agent string) string {
	if c.file != "" {
		if _, err := os.Stat(c.file); errors.Is(err, fs.ErrNotExist) {
			c.file = "" // Claude moves it when it goes to work elsewhere
		}
	}
	if c.file == "" {
		c.file = session.ConversationFile(c.home, c.conv)
	}
	if agent == "" || c.file == "" {
		return c.file
	}
	if strings.Trim(agent, "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ_-") != "" {
		return ""
	}
	return filepath.Join(strings.TrimSuffix(c.file, ".jsonl"), "subagents", "agent-"+agent+".jsonl")
}

func (c *Source) open(agent string) (*os.File, error) {
	c.mu.Lock()
	path := c.path(agent)
	c.mu.Unlock()
	if path == "" {
		return nil, fs.ErrNotExist
	}
	return os.Open(path)
}

// History returns steps from the file of a conversation.
func (c *Source) History(ctx context.Context, agent, before string, limit int) (agentview.Page, error) {
	f, err := c.open(agent)
	if errors.Is(err, fs.ErrNotExist) {
		if agent == "" || c.knows(agent) {
			return agentview.Page{}, nil // nothing was said yet
		}
		return agentview.Page{}, agentview.ErrNotFound
	}
	if err != nil {
		return agentview.Page{}, err
	}
	defer f.Close()
	end, err := ends(f)
	if err != nil {
		return agentview.Page{}, err
	}
	if before != "" {
		at, err := strconv.ParseInt(before, 10, 64)
		if err != nil || at < 0 || at > end {
			return agentview.Page{}, agentview.ErrNotFound
		}
		end = at
	}
	p, err := page(ctx, f, end, agent, c.in, limit)
	if err != nil {
		return p, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, s := range p.Steps {
		if s.State == protocol.AgentRunning {
			p.Steps[i].State = c.stateOf(s.ID)
		}
	}
	return p, nil
}

// stateOf returns how far a call is that has no result yet. The caller holds
// c.mu.
func (c *Source) stateOf(id string) protocol.AgentState {
	switch now := c.calls[id]; {
	case now == nil:
		return protocol.AgentStopped // its Claude is gone
	case now.over:
		return protocol.AgentDone
	case now.ask != "":
		return protocol.AgentWaiting
	}
	return protocol.AgentRunning
}

func (c *Source) knows(agent string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.tasks[agent] != nil
}

// Read returns a part of a text in a conversation, or of an output.
func (c *Source) Read(_ context.Context, text string) (string, string, error) {
	if strings.HasPrefix(text, "f/") {
		return c.readOutput(text)
	}
	r, ok := parseRef(text)
	if !ok {
		return "", "", agentview.ErrNotFound
	}
	f, err := c.open(r.agent)
	if err != nil {
		return "", "", agentview.ErrNotFound
	}
	defer f.Close()
	all, err := readText(f, r, c.in)
	if err != nil {
		return "", "", err
	}
	part, next := agentview.Part(all, r.from)
	if next < 0 {
		return part, "", nil
	}
	r.from = next
	return part, r.String(), nil
}

// later calls fn after some time, unless the source is closed before.
func (c *Source) later(d time.Duration, fn func()) {
	c.wg.Go(func() {
		select {
		case <-time.After(d):
			guard.Do("a source", fn)
		case <-c.ctx.Done():
		}
	})
}
