package codex

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/session"
)

// Source is the Codex of one run of a session.
//
// The server tells every client what happens in a conversation that it follows.
// Which one the terminal shows it does not say, so that is concluded from what
// all clients are told.
type Source struct {
	srv  *server
	sess *session.Session
	a    *agentview.Agent
	cwd  string
	in   agentview.Folder // the same

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu      sync.Mutex
	closed  bool
	over    bool                // the program has ended, or its server for good
	main    *thread             // the conversation of the terminal
	threads map[string]*thread  // it and those of its subagents, by Codex's ID
	others  map[string]bool     // conversations that are none of the terminal's
	asks    map[string]*asked   // by the ID of the ask
	cmds    map[string]*task    // commands in the background, by the ID of the task
	sent    []agentview.Message // that Codex has and has not read
	cut     string              // the turn that went on when the connection was lost
	is      settings
	models  []model

	// says is what Codex said last that it does in this turn. retries is set
	// while it says instead that it tries to reach the model again.
	says    string
	retries bool
}

// thread is a conversation.
type thread struct {
	id    string
	agent string // the ID of the subagent, or "" for the session's own
	name  string // of a subagent
	// follows is set once the server tells what happens in it, and trying while
	// that is asked for. again has it asked at once.
	follows, trying bool
	again           chan struct{}
	// open is set once messages can be sent: the server has it open, and it is
	// known whether a turn goes on. awaited is set as long as the terminal has
	// it still to open. See join.
	open, awaited bool

	turn  string // that goes on, or ""
	began string // when a subagent did
	plan  string // that the turn has made
	works map[string]*work
	count int // of all works, for their order
	tools int
	total usage // of tokens
	base  usage // the same when the turn began
	size  int64 // of the conversation

	// last is the item that was settled last. extras are steps that Codex does
	// not list among the items, or not in their place, the oldest first. hidden
	// are the items that are among the extras.
	last      string
	extras    []extra
	hidden    map[string]bool
	compacted map[string][2]int64 // the size before and after, by the item

	// The places of the items that a view has had, and whether there is one.
	watched   bool
	pos       map[string]float64
	low, high float64
}

// extra is a step of our own, the nth behind an item. That number stays, also
// when the ones before it are dropped.
type extra struct {
	after string
	n     int
	step  protocol.AgentStep
}

// work is an item that has begun and not ended.
type work struct {
	item  item
	turn  string
	n     int
	step  protocol.AgentStep
	text  strings.Builder
	full  bool    // something had no room in text
	out   *output // of a command
	spent bool    // the model has been asked since
	task  *task   // set once it goes on in the background
}

// usage is a count of tokens.
type usage struct {
	Total  int64 `json:"totalTokens"`
	Input  int64 `json:"inputTokens"`
	Output int64 `json:"outputTokens"`
}

const (
	// The most of these steps that are kept of a conversation. With more, the
	// oldest goes.
	maxExtras = 300
	// firstPos is the place of the last item when the first view opens. Older
	// ones are below it.
	firstPos = 1e6
	// The most places that are remembered without a view.
	maxPlaces = 5000
	maxOther  = 1000
	// How much of the output of a running command is kept.
	maxOutput = 256 << 10
)

// New returns the source for a session whose Codex has a server.
func (s *Servers) New(sess *session.Session, a *agentview.Agent) agentview.Source {
	info := sess.Info()
	if session.AgentOf(info.Command[0]) != protocol.AgentCodex || info.Status != protocol.StatusRunning {
		return nil
	}
	srv := s.find(sess.Key())
	if srv == nil {
		return nil
	}
	c := &Source{
		srv: srv, sess: sess, a: a, cwd: info.Cwd, in: agentview.InFolder(info.Cwd), threads: make(map[string]*thread), others: make(map[string]bool),
		asks: make(map[string]*asked), cmds: make(map[string]*task),
	}
	c.ctx, c.cancel = context.WithCancel(context.Background())
	if srv.gate != nil {
		c.askTrust()
	}
	srv.attach(c)
	switch id := srv.asks.conversation; {
	case id == "":
	case srv.gate == nil:
		c.await(id)
	default:
		// Not before the question about the folder has its answer: it is all there
		// is until then, and with a no the terminal never opens the conversation.
		c.wg.Go(func() {
			select {
			case <-srv.gate.Done():
				if choice := srv.gate.Choice(); choice == trustIt || choice == startOnly {
					c.await(id)
				}
			case <-c.ctx.Done():
			}
		})
	}
	return c
}

// await has the session be in the conversation that its terminal was started
// with, and is about to open.
func (c *Source) await(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.over || c.main != nil {
		return
	}
	c.turnTo(id)
	c.main.awaited = true
	c.join(c.main)
}

// Close ends the source.
func (c *Source) Close() {
	c.srv.detach(c)
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	c.cancel()
	c.wg.Wait()
}

// SessionChanged is called when something about the session has.
func (c *Source) SessionChanged() {
	if c.sess.Info().Status == protocol.StatusRunning {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	// With the program its server is gone, which knows the conversation.
	c.over = true
	c.a.Converse("")
}

// run does something that waits for the server.
func (c *Source) run(fn func(ctx context.Context, s *conn)) {
	if c.closed {
		return
	}
	c.wg.Go(func() {
		if s := c.srv.connection(); s != nil {
			fn(c.ctx, s)
		}
	})
}

// known returns a conversation that is the terminal's, or of a subagent there.
func (c *Source) known(id string) *thread { return c.threads[id] }

func newThread(id, agent string) *thread {
	return &thread{
		id: id, agent: agent, works: make(map[string]*work), hidden: make(map[string]bool),
		compacted: make(map[string][2]int64), again: make(chan struct{}, 1),
	}
}

// --- What the server tells.

type told struct {
	Thread    string `json:"threadId"`
	Turn      string `json:"turnId"`
	ID        string `json:"itemId"`
	Delta     string `json:"delta"`
	Item      json.RawMessage
	Status    json.RawMessage
	WillRetry bool
	Message   string
	RequestID json.RawMessage
}

// hear takes a message of the server's. It must not wait.
func (c *Source) hear(m message) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.over {
		return
	}
	var p told
	_ = json.Unmarshal(m.Params, &p)
	if len(m.ID) > 0 {
		c.request(m, p)
		return
	}
	switch m.Method {
	case "thread/started":
		var is struct {
			Thread threadInfo `json:"thread"`
		}
		_ = json.Unmarshal(m.Params, &is)
		c.started(is.Thread)
		return
	case "thread/status/changed":
		// Codex puts a conversation away some time after everybody has left it.
		// That is no sign of the terminal.
		var is status
		if _ = json.Unmarshal(p.Status, &is); is.Type != "notLoaded" {
			c.perhaps(p.Thread)
		}
		return
	case "thread/goal/cleared":
		c.perhaps(p.Thread)
		return
	case "serverRequest/resolved":
		c.resolved(string(p.RequestID))
		return
	}
	t := c.known(p.Thread)
	if t == nil {
		return
	}
	switch m.Method {
	case "turn/started":
		var is struct{ Turn turnInfo }
		_ = json.Unmarshal(m.Params, &is)
		c.begin(t, is.Turn.ID)
	case "turn/completed":
		var is struct{ Turn turnInfo }
		_ = json.Unmarshal(m.Params, &is)
		c.end(t, is.Turn)
	case "item/started":
		// It does not say that its turn goes on: that a subagent is done is told
		// as an item of the turn that started it, which can be over for long.
		if it, ok := readItem(p.Item); ok {
			c.start(t, p.Turn, it)
		}
	case "item/completed":
		if it, ok := readItem(p.Item); ok {
			c.finish(t, p.Turn, it)
		}
	case "item/agentMessage/delta", "item/plan/delta", "item/reasoning/summaryTextDelta", "item/reasoning/textDelta":
		if w := t.works[p.ID]; w != nil {
			w.add(p.Delta)
			c.a.Append(t.agent, p.ID, agentview.Clean(p.Delta))
		}
	case "item/reasoning/summaryPartAdded":
		if w := t.works[p.ID]; w != nil && w.text.Len() > 0 {
			w.add("\n\n")
			c.a.Append(t.agent, p.ID, "\n\n")
		}
	case "item/commandExecution/outputDelta":
		if w := t.works[p.ID]; w != nil && w.out != nil {
			w.out.write(p.Delta)
		}
	case "item/fileChange/patchUpdated":
		var is struct{ Changes []change }
		if w := t.works[p.ID]; w != nil && json.Unmarshal(m.Params, &is) == nil {
			w.item.Changes = is.Changes
			c.look(t, w)
		}
	case "thread/tokenUsage/updated":
		c.spent(t, m.Params)
	case "thread/settings/updated":
		var is struct {
			Settings settings `json:"threadSettings"`
		}
		if json.Unmarshal(m.Params, &is) == nil && t == c.main {
			c.setSettings(is.Settings)
		}
	case "turn/plan/updated":
		c.todos(t, m.Params)
	case "error":
		var is struct{ Error turnError }
		_ = json.Unmarshal(m.Params, &is)
		if p.WillRetry {
			if t == c.main {
				c.retries = true
				c.a.Doing(protocol.DoingThink, agentview.Line(is.Error.Message))
			}
			return
		}
		c.failed(t, is.Error)
	case "warning":
		c.extra(t, protocol.AgentStep{ID: agentview.NewID("w_"), Kind: protocol.StepNotice, State: protocol.AgentDone, At: agentview.Now(), Title: agentview.Line(p.Message)})
	case "hook/completed":
		c.hook(t, m.Params)
	case "thread/reverted":
		t.last, t.extras, t.hidden = "", nil, make(map[string]bool)
		c.a.StartOver(t.agent)
	}
}

type threadInfo struct {
	ID        string          `json:"id"`
	Ephemeral bool            `json:"ephemeral"`
	Parent    string          `json:"parentThreadId"`
	Attached  string          `json:"attachedToThreadId"` // to the one it was begun beside
	For       string          `json:"threadSource"`
	Model     string          `json:"model"`
	Effort    string          `json:"reasoningEffort"`
	Status    status          `json:"status"`
	Source    json.RawMessage `json:"source"`
}

type status struct {
	Type string `json:"type"`
}

type turnInfo struct {
	ID     string     `json:"id"`
	Status string     `json:"status"`
	Error  *turnError `json:"error"`
}

type turnError struct {
	Message string          `json:"message"`
	Info    json.RawMessage `json:"codexErrorInfo"`
	More    string          `json:"additionalDetails"`
}

// limited reports whether the provider would not take more.
func (e turnError) limited() bool {
	var info string
	_ = json.Unmarshal(e.Info, &info)
	return strings.HasSuffix(info, "LimitExceeded")
}

// own reports whether a conversation is one that a user has in a terminal.
// Codex makes others, such as for the title of one. A chat on the side belongs
// to another as well: that one goes on meanwhile, and is what stays.
func (t threadInfo) own() bool {
	return t.ID != "" && !t.Ephemeral && t.Parent == "" && t.Attached == "" && t.For != "thread_title"
}

// started notes a conversation that is new.
func (c *Source) started(t threadInfo) {
	if !t.own() {
		c.other(t.ID)
		return
	}
	c.turnTo(t.ID)
	c.main.open = true
	c.follow(c.main)
	c.is.Model, c.is.Effort = cmp.Or(t.Model, c.is.Model), cmp.Or(t.Effort, c.is.Effort)
	c.show()
}

func (c *Source) other(id string) {
	if len(c.others) >= maxOther {
		clear(c.others)
	}
	c.others[id] = true
}

// perhaps looks at a conversation that something has happened in. When the
// terminal goes back to an older one, this is all there is to tell it by.
func (c *Source) perhaps(id string) {
	t := c.known(id)
	if t != nil && !t.follows {
		c.follow(t)
		select {
		case t.again <- struct{}{}:
		default:
		}
	}
	if t != nil || id == "" || c.others[id] {
		return
	}
	c.other(id) // until it is known
	c.run(func(ctx context.Context, s *conn) {
		var is struct {
			Thread threadInfo `json:"thread"`
		}
		err := s.ask(ctx, "thread/read", object{"threadId": id}, &is)
		c.mu.Lock()
		defer c.mu.Unlock()
		if err != nil || c.closed || c.over {
			return
		}
		if is.Thread.own() {
			c.turnTo(id)
			c.follow(c.main)
		}
	})
}

// turnTo has another conversation be the one of the session.
func (c *Source) turnTo(id string) {
	if c.main != nil && c.main.id == id {
		return
	}
	old := c.main
	for _, t := range c.threads {
		t.drop()
	}
	if old != nil && old.follows {
		c.run(func(ctx context.Context, s *conn) {
			_ = s.call(ctx, "thread/unsubscribe", object{"threadId": old.id}, nil)
		})
	}
	for ask := range c.asks {
		c.settle(ask)
	}
	for _, task := range c.cmds {
		c.closeTask(task, protocol.AgentStopped, nil)
	}
	c.stopAgents()
	if old != nil {
		c.a.End(false)
	}
	delete(c.others, id)
	c.main, c.sent, c.cut = newThread(id, ""), nil, ""
	c.threads = map[string]*thread{id: c.main}
	c.a.Fixed(nil)
	c.a.Converse(id)
	c.show()
}

// drop ends what goes on in a conversation, for all who look at it.
func (t *thread) drop() {
	for id, w := range t.works {
		if w.out != nil {
			w.out.end()
		}
		delete(t.works, id)
	}
}

// How often and how long it is tried to follow a conversation. Codex refuses
// that before the first message is saved.
const (
	followSoon  = 50 * time.Millisecond
	followLate  = time.Second
	followLimit = time.Minute
	// How often it is looked at the most whether the terminal has opened one.
	joinLate = 5 * time.Second
)

// join follows a conversation once the terminal has opened it, which can take
// as long as its user needs to answer what it asks first. Codex opens one with
// the options that it is given then, and later takes no others. So if it was
// opened from here, what the user has set for the terminal would not hold. The
// terminal's sign can fail to come, so it is looked for as well.
func (c *Source) join(t *thread) {
	c.run(func(ctx context.Context, s *conn) {
		for wait := followSoon; ; wait = min(2*wait, joinLate) {
			var is struct {
				Data []string `json:"data"`
			}
			if err := s.ask(ctx, "thread/loaded/list", object{}, &is); err != nil && !refused(err) {
				return // with the next connection it goes on
			}
			c.mu.Lock()
			waits := c.known(t.id) == t && t.awaited && !c.closed && !c.over
			if waits && slices.Contains(is.Data, t.id) {
				c.follow(t)
				waits = false
			}
			c.mu.Unlock()
			if !waits {
				return
			}
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				return
			}
		}
	})
}

// follow has the server tell what happens in a conversation. It begins with
// what goes on, and with the questions that wait.
func (c *Source) follow(t *thread) {
	if t.follows || t.trying {
		return
	}
	t.trying = true
	c.run(func(ctx context.Context, s *conn) {
		defer func() {
			c.mu.Lock()
			t.trying = false
			c.mu.Unlock()
		}()
		end := time.Now().Add(followLimit)
		for wait := followSoon; ; wait = min(2*wait, followLate) {
			var is struct {
				settings
				Thread threadInfo `json:"thread"`
			}
			err := s.call(ctx, "thread/resume", object{"threadId": t.id, "excludeTurns": true}, func(result json.RawMessage) {
				_ = json.Unmarshal(result, &is)
				c.mu.Lock()
				defer c.mu.Unlock()
				if c.known(t.id) != t {
					return
				}
				t.follows, t.awaited = true, false
				if t == c.main {
					c.setSettings(is.settings)
				}
			})
			if err == nil {
				c.present(ctx, s, t)
			}
			// An answer that is no, for a reason that passes.
			if err == nil || !refused(err) || !strings.Contains(err.Error(), "no rollout") {
				return
			}
			c.mu.Lock()
			still := c.known(t.id) == t && !c.over
			c.mu.Unlock()
			if !still || time.Now().After(end) {
				return
			}
			// What happens until then is not told again, so a sign of the first
			// message counts for more than the time.
			select {
			case <-time.After(wait):
			case <-t.again:
				wait = followSoon / 2
			case <-ctx.Done():
				return
			}
		}
	})
}

// present finds out what was there when the server began to tell of a
// conversation: the last items, and how the last turn is. That can have begun
// and ended before.
func (c *Source) present(ctx context.Context, s *conn, t *thread) {
	var items struct {
		Data []entry `json:"data"`
	}
	err := s.call(ctx, "thread/items/list", object{"threadId": t.id, "limit": pageItems, "sortDirection": "desc"}, func(result json.RawMessage) {
		_ = json.Unmarshal(result, &items)
		c.mu.Lock()
		defer c.mu.Unlock()
		replied := c.known(t.id) != t
		for i, e := range items.Data {
			it, ok := readItem(e.Item)
			replied = replied || it.Type == "userMessage"
			if ok && !replied && it.asks() {
				c.askAsync(t, it)
			}
			if i == 0 && ok && t.last == "" {
				// So that what is told from now on comes behind it.
				t.last = it.ID
				for i := range t.extras {
					t.extras[i].after = it.ID // there was no item before
				}
			}
			if it.Type == "userMessage" && t == c.main {
				c.unsent(&it)
			}
		}
	})
	if err != nil && !refused(err) {
		return // the connection is gone, and with it what there was to read
	}
	c.a.StartOver(t.agent) // all that was said before is there to read now
	var is struct {
		Data []turnInfo `json:"data"`
	}
	err = s.call(ctx, "thread/turns/list", object{"threadId": t.id, "limit": 1, "sortDirection": "desc", "itemsView": "notLoaded"}, func(result json.RawMessage) {
		_ = json.Unmarshal(result, &is)
		c.mu.Lock()
		defer c.mu.Unlock()
		if len(is.Data) == 0 || c.known(t.id) != t {
			return
		}
		switch last := is.Data[0]; {
		case last.Status == "inProgress":
			c.begin(t, last.ID)
		case last.ID == t.turn:
			if last.Error != nil {
				c.failed(t, *last.Error)
			}
			c.end(t, last)
		}
		// What runs was told already, before it was known whose turn goes on.
		for _, w := range t.left() {
			if w.turn == t.turn {
				c.does(t, w)
			} else if w.item.Type == "commandExecution" {
				c.background(t, w)
			}
		}
	})
	if err != nil && !refused(err) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.known(t.id) != t || !t.follows {
		return
	}
	// Not before, or a message that waits for the end of a turn would come into
	// one that goes on.
	t.open = true
	if t == c.main {
		c.show()
	}
}

// lost is for when the connection is.
func (c *Source) lost() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.over {
		return
	}
	for ask := range c.asks {
		if c.asks[ask].request != nil {
			c.settle(ask)
		}
	}
	for _, task := range c.cmds {
		c.closeTask(task, protocol.AgentStopped, nil)
	}
	c.stopAgents()
	if c.main != nil {
		c.cut = c.main.turn
	}
	for _, t := range c.threads {
		ids := slices.Collect(maps.Keys(t.works))
		t.drop()
		c.a.Gone(t.agent, ids...)
		t.follows, t.open, t.turn = false, false, ""
	}
	c.a.End(false)
	c.a.Set(func(s *agentview.State) { s.Can = nil })
}

// broken says what the end of the server has cost: the turn that went on, and
// the messages that it had not read. Without a word the turn would look as if
// it was done.
func (c *Source) broken() {
	if c.main == nil {
		return
	}
	if c.cut != "" {
		c.failed(c.main, turnError{Message: "Codex's server has ended, and this turn with it."})
	}
	for _, m := range c.sent {
		c.unread(c.main, m, errGone)
	}
	c.cut = ""
	c.unsent(nil)
}

// gone is for when the server has ended and does not come back. The terminal is
// all that is left then, and clients show it once there is no conversation.
func (c *Source) gone() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.over {
		return
	}
	c.broken()
	for ask := range c.asks {
		c.settle(ask)
	}
	c.over = true
	c.a.Converse("")
}

// back is for when there is another one. anew says that the server is another
// one as well.
func (c *Source) back(anew bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.over || c.main == nil {
		return
	}
	if anew {
		c.broken()
	}
	c.show()
	if c.main.awaited {
		c.join(c.main)
	} else {
		c.follow(c.main)
	}
	// Its subagents may go on as well.
	for _, t := range c.threads {
		if t.agent == "" {
			continue
		}
		c.run(func(ctx context.Context, s *conn) {
			var is struct {
				Thread threadInfo `json:"thread"`
			}
			if s.ask(ctx, "thread/read", object{"threadId": t.id}, &is) == nil && is.Thread.Status.Type == "active" {
				c.mu.Lock()
				c.follow(t)
				c.mu.Unlock()
			}
		})
	}
}

// leave has Codex end the commands that still run, before the server ends.
func (c *Source) leave() {
	s := c.srv.connection()
	c.mu.Lock()
	c.over = true
	var ids []string
	for _, t := range c.threads {
		if len(t.works) > 0 {
			ids = append(ids, t.id)
		}
	}
	c.mu.Unlock()
	if s == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Go(func() { _ = s.call(ctx, "thread/backgroundTerminals/clean", object{"threadId": id}, nil) })
	}
	wg.Wait()
}

// --- Turns and what is in them.

// begin notes that a turn goes on.
func (c *Source) begin(t *thread, id string) {
	if id == "" || t.turn == id {
		return
	}
	t.turn, t.base, t.plan = id, t.total, ""
	if t.agent != "" {
		t.began = cmp.Or(t.began, agentview.Now())
		c.tellAgent(t, protocol.AgentRunning)
		return
	}
	// Whatever could be answered by going on is.
	for id, a := range c.asks {
		if a.request == nil && a.plan {
			c.settle(id)
		}
	}
	c.says, c.retries = "", false
	c.a.Begin(id)
}

// left returns the items that go on in a turn, in their order.
func (t *thread) left() []*work {
	var out []*work
	for _, w := range t.works {
		if w.task == nil {
			out = append(out, w)
		}
	}
	slices.SortFunc(out, func(a, b *work) int { return a.n - b.n })
	return out
}

// end notes that a turn is over.
func (c *Source) end(t *thread, is turnInfo) {
	if is.ID != t.turn && t.turn != "" {
		return
	}
	for _, w := range t.left() {
		if w.item.Type == "commandExecution" {
			c.background(t, w) // it goes on, also after an interrupt
			continue
		}
		c.breakOff(t, w)
	}
	limited := false
	if is.Status == "failed" && is.Error != nil {
		limited = is.Error.limited()
	}
	t.turn = ""
	if t.agent != "" {
		state := protocol.AgentDone
		switch is.Status {
		case "interrupted":
			state = protocol.AgentStopped
		case "failed":
			state = protocol.AgentFailed
		}
		c.tellAgent(t, state)
		return
	}
	for id, a := range c.asks {
		if a.thread == t && a.request != nil {
			c.settle(id)
		}
	}
	// Codex forgets what an interrupted turn has not read. What was said into the
	// turn goes on in the next one, as from the terminal. What began the turn is
	// what its user did not want.
	var next []agentview.Message
	for _, m := range c.sent {
		if m.Now && is.Status == "interrupted" {
			next = append(next, m)
		} else if is.Status == "interrupted" {
			c.unread(t, m, errStopped)
		}
	}
	c.unsent(nil)
	if len(next) > 0 {
		c.sendOn(t, next)
		return
	}
	c.a.End(limited)
	if t.plan != "" && is.Status == "completed" && c.is.plans() {
		c.askPlan(t)
	}
}

// breakOff settles an item that Codex does not go on with. It does not list
// those.
func (c *Source) breakOff(t *thread, w *work) {
	delete(t.works, w.item.ID)
	if w.step.ID == "" {
		return // it was not shown
	}
	w.step.State = protocol.AgentStopped
	if w.text.Len() > 0 {
		w.step.Text = agentview.Cut(w.text.String(), agentview.Limit(w.step.Kind), "")
	}
	c.extra(t, w.step)
}

// start notes an item that has begun.
func (c *Source) start(t *thread, turn string, it item) {
	if t.works[it.ID] != nil || t.hidden[it.ID] {
		return
	}
	if it.Type == "agentMessage" || it.Type == "reasoning" || it.Type == "plan" {
		c.moved(t)
	}
	switch it.Type {
	case "userMessage":
		// It is read in the middle of a turn, and what was being said ends there.
		for _, w := range t.works {
			if w.item.Type == "agentMessage" || w.item.Type == "plan" || w.item.Type == "reasoning" {
				c.breakOff(t, w)
			}
		}
	case "contextCompaction":
		t.compacted[it.ID] = [2]int64{t.size}
	case "subAgentActivity", "collabAgentToolCall":
		c.agents(t, it)
	}
	t.count++
	w := &work{item: it, turn: turn, n: t.count}
	t.works[it.ID] = w
	if it.Type == "commandExecution" {
		w.out = newOutput()
	}
	w.add(it.text(partText, c.in))
	c.look(t, w)
	if t == c.main && it.Type == "userMessage" {
		c.unsent(&it)
	}
	c.does(t, w)
}

// does says what the agent does with an item.
func (c *Source) does(t *thread, w *work) {
	if t != c.main {
		return
	}
	if c.retries {
		// The model answers again. In the terminal it says this as well then.
		c.retries = false
		c.a.Doing(protocol.DoingThink, cmp.Or(c.says, "Working"))
	}
	switch w.item.Type {
	case "userMessage":
	case "agentMessage", "plan":
		c.a.Doing(protocol.DoingWrite, "")
	case "reasoning":
		c.a.Doing(protocol.DoingThink, "")
	case "contextCompaction":
		c.a.Doing(protocol.DoingCompact, "")
	default:
		if w.step.Tool != nil {
			c.a.Doing(protocol.DoingTool, "")
		}
	}
}

// add adds to the text of an item, as far as a step shows it.
func (w *work) add(text string) {
	limit := agentview.MaxText
	if w.item.Type == "agentMessage" {
		limit = agentview.MaxSaid
	}
	text = agentview.Clean(text)
	if w.full = w.full || w.text.Len()+len(text) > limit; !w.full {
		w.text.WriteString(text)
	}
}

// look tells how an item that goes on looks now.
func (c *Source) look(t *thread, w *work) {
	step, ok := c.stepOf(t, w.turn, &w.item)
	if !ok {
		return
	}
	step.State, step.Ms = protocol.AgentRunning, 0
	if w.step.State == protocol.AgentWaiting {
		step.State = protocol.AgentWaiting
	}
	if step.Kind == protocol.StepText || step.Kind == protocol.StepThinking {
		step.Text = agentview.Growing(w.text.String(), agentview.MaxSaid)
		step.Quiet = false
	}
	w.step = step
	c.a.Live(t.agent, step)
}

func settledState(s protocol.AgentState) bool {
	return s != protocol.AgentRunning && s != protocol.AgentWaiting
}

// finish settles an item that has ended.
func (c *Source) finish(t *thread, turn string, it item) {
	w := t.works[it.ID]
	delete(t.works, it.ID)
	if w != nil && w.out != nil {
		w.out.end()
	}
	step, ok := c.stepOf(t, turn, &it)
	switch it.Type {
	case "contextCompaction":
		sizes := t.compacted[it.ID]
		sizes[1] = t.size
		t.compacted[it.ID] = sizes
		c.sizes(t, &step)
	case "reasoning":
		if t == c.main {
			if says := title(it.text(partText, c.in)); says != "" {
				c.says, c.retries = says, false
				c.a.Doing(protocol.DoingThink, says)
			}
		}
	case "plan":
		t.plan = it.Text
	case "subAgentActivity", "collabAgentToolCall":
		c.agents(t, it)
	}
	if w != nil && w.task != nil {
		c.finishTask(t, w, it, step)
		return
	}
	if !ok || t.hidden[it.ID] {
		return
	}
	if t.agent != "" && step.Kind == protocol.StepTool {
		t.tools++
	}
	t.last = it.ID
	if t.watched {
		step.Pos = t.place(it.ID)
		c.a.Settle(t.agent, "", step)
	}
	if it.asks() {
		c.askAsync(t, it)
	}
	if it.Type == "userMessage" && t == c.main {
		c.unsent(&it)
		c.answered()
	}
}

// title returns what Codex says that it does: a line of its thoughts that is
// bold.
func title(text string) string {
	_, rest, ok := strings.Cut(text, "**")
	if !ok {
		return ""
	}
	says, _, ok := strings.Cut(rest, "**")
	if !ok || strings.Contains(says, "\n") {
		return ""
	}
	return agentview.Line(says)
}

// extra settles a step that Codex does not list.
func (c *Source) extra(t *thread, s protocol.AgentStep) {
	if len(t.extras) >= maxExtras {
		// Never the news, which can say why a turn has failed. If Codex lists the
		// old one as well, it is shown from there again.
		delete(t.hidden, t.extras[0].step.ID)
		t.extras = slices.Delete(t.extras, 0, 1)
	}
	e := extra{after: t.last, n: 1, step: s}
	if n := len(t.extras); n > 0 && t.extras[n-1].after == e.after {
		e.n = t.extras[n-1].n + 1
	}
	t.extras = append(t.extras, e)
	if t.watched {
		s.Pos = t.extraPos(e)
		c.a.Settle(t.agent, "", s)
	}
}

// change puts another step in the place of an extra one.
func (c *Source) change(t *thread, s protocol.AgentStep) {
	i := slices.IndexFunc(t.extras, func(e extra) bool { return e.step.ID == s.ID })
	if i < 0 {
		return
	}
	t.extras[i].step = s
	if t.watched {
		s.Pos = t.extraPos(t.extras[i])
		c.a.Settle(t.agent, "", s)
	}
}

func (c *Source) failed(t *thread, e turnError) {
	text := e.Message
	if e.More != "" {
		text += "\n" + e.More
	}
	c.extra(t, protocol.AgentStep{
		ID: agentview.NewID("e_"), Kind: protocol.StepError, State: protocol.AgentFailed, At: agentview.Now(), Text: agentview.Cut(text, agentview.MaxText, ""),
	})
}

func (c *Source) todos(t *thread, params json.RawMessage) {
	var is struct {
		Plan []struct {
			Step   string `json:"step"`
			Status string `json:"status"`
		} `json:"plan"`
	}
	if json.Unmarshal(params, &is) != nil || len(is.Plan) == 0 {
		return
	}
	tool := &protocol.AgentTool{Name: "Update Todos", Type: protocol.ToolTodos}
	for _, p := range is.Plan {
		state := protocol.AgentTodoOpen
		switch p.Status {
		case "completed":
			state = protocol.AgentTodoDone
		case "inProgress":
			state = protocol.AgentTodoDoing
			tool.What = agentview.Line(p.Step)
		}
		tool.Todos = append(tool.Todos, protocol.AgentTodo{Text: agentview.Line(p.Step), State: state})
	}
	c.extra(t, protocol.AgentStep{ID: agentview.NewID("p_"), Kind: protocol.StepTool, State: protocol.AgentDone, At: agentview.Now(), Tool: tool})
}

// hook tells of the user's hooks that had something to say.
func (c *Source) hook(t *thread, params json.RawMessage) {
	var is struct {
		Run struct {
			Event   string     `json:"eventName"`
			Status  string     `json:"status"`
			Message string     `json:"statusMessage"`
			Took    int64      `json:"durationMs"`
			Entries []fragment `json:"entries"`
		} `json:"run"`
	}
	if json.Unmarshal(params, &is) != nil {
		return
	}
	var said []string
	for _, e := range is.Run.Entries {
		said = append(said, e.Text)
	}
	if len(said) == 0 && is.Run.Status == "completed" {
		return
	}
	s := protocol.AgentStep{
		ID: agentview.NewID("h_"), Kind: protocol.StepTool, State: protocol.AgentDone, At: agentview.Now(), Ms: is.Run.Took,
		Tool: &protocol.AgentTool{Name: "Hook", Type: protocol.ToolHook, What: agentview.Line(spaced(is.Run.Event) + " " + is.Run.Message)},
	}
	if is.Run.Status == "failed" || is.Run.Status == "blocked" {
		s.State = protocol.AgentFailed
	}
	if len(said) > 0 {
		s.Tool.Output = agentview.Cut(strings.Join(said, "\n"), agentview.MaxInOut, "")
	}
	c.extra(t, s)
}

// spent takes a new count of tokens, which comes when the model has answered
// and its tools have.
func (c *Source) spent(t *thread, params json.RawMessage) {
	var is struct {
		Usage struct {
			Total  usage `json:"total"`
			Last   usage `json:"last"`
			Window int64 `json:"modelContextWindow"`
		} `json:"tokenUsage"`
	}
	if json.Unmarshal(params, &is) != nil {
		return
	}
	if t.total == (usage{}) {
		t.base = usage{Input: is.Usage.Total.Input - is.Usage.Last.Input, Output: is.Usage.Total.Output - is.Usage.Last.Output}
	}
	t.total, t.size = is.Usage.Total, is.Usage.Last.Total
	for _, w := range t.works {
		w.spent = true
	}
	if t.agent != "" {
		// The start of its turn can have come before anything named the agent.
		if t.turn != "" || slices.ContainsFunc(c.a.Tasks(), func(o protocol.AgentTask) bool { return o.ID == t.agent && !settledState(o.State) }) {
			c.tellAgent(t, protocol.AgentRunning)
		}
		return
	}
	c.a.Used(max(0, t.total.Input-t.base.Input), max(0, t.total.Output-t.base.Output))
	if window := is.Usage.Window; window > 0 {
		c.a.Set(func(s *agentview.State) {
			s.Context = &protocol.AgentContext{Tokens: t.size, UsedPercent: min(100, float64(t.size)*100/float64(window)), Window: window}
		})
	}
}

// sizes puts the size of the conversation to a step that made it shorter.
func (c *Source) sizes(t *thread, s *protocol.AgentStep) {
	if sizes, ok := t.compacted[s.ID]; ok && s.Kind == protocol.StepCompaction && sizes[1] < sizes[0] {
		s.TokensBefore, s.TokensAfter = sizes[0], sizes[1]
	}
}

// --- Subagents and commands in the background.

// task is a command that goes on in the background.
type task struct {
	thread *thread
	work   *work
	info   protocol.AgentTask
	stop   bool // it was ended from here
}

// agents notes the subagents that an item is about.
func (c *Source) agents(t *thread, it item) {
	name, ids, prompt := taskName(it.AgentPath), []string{it.AgentThread}, ""
	switch {
	case it.Type == "collabAgentToolCall":
		if it.Tool != "spawnAgent" {
			return
		}
		name, ids, prompt = "agent", it.Receivers, it.Prompt
	case it.Kind != "started" && it.Kind != "interacted":
		// One that is done or was stopped may not be known here, when it began
		// before this conversation was followed. It has no turn that would end.
		return
	}
	for _, id := range ids {
		if id == "" || c.known(id) != nil {
			continue
		}
		child := newThread(id, agentID(id))
		child.name, child.follows, child.began = name, true, agentview.Now()
		c.threads[id] = child
		delete(c.others, id)
		task := protocol.AgentTask{
			ID: child.agent, Type: protocol.TaskAgent, Title: agentview.Line(cmp.Or(prompt, name)), State: protocol.AgentRunning, StartedAt: child.began,
		}
		if prompt != "" {
			task.Input = agentview.Cut(prompt, agentview.MaxInOut, "")
		}
		if t.agent == "" {
			task.StepID = it.ID
		}
		child.turn = "" // which comes
		c.a.Task(kindOf(name), task)
	}
}

func kindOf(name string) string { return strings.ReplaceAll(name, " ", "-") }

// tellAgent tells how far a subagent is.
func (c *Source) tellAgent(t *thread, state protocol.AgentState) {
	tasks := c.a.Tasks()
	i := slices.IndexFunc(tasks, func(o protocol.AgentTask) bool { return o.ID == t.agent })
	if i < 0 {
		return
	}
	now := tasks[i]
	if state == protocol.AgentRunning && now.State == protocol.AgentWaiting {
		state = now.State
	}
	now.State, now.EndedAt, now.Tools, now.Tokens = state, "", t.tools, t.total.Input+t.total.Output
	c.a.Task(kindOf(t.name), now)
}

// stopAgents has all subagents be over that run, also one whose turn was never
// told.
func (c *Source) stopAgents() {
	for _, k := range c.a.Tasks() {
		if t := c.shownThread(k.ID); k.Type == protocol.TaskAgent && t != nil && !settledState(k.State) {
			c.tellAgent(t, protocol.AgentStopped)
		}
	}
}

// moved has the commands go on in the background that the model does not wait
// for any more: it was asked since they began, and says something again.
func (c *Source) moved(t *thread) {
	var gone []*work
	for _, w := range t.works {
		if w.item.Type == "commandExecution" && w.spent && w.task == nil {
			gone = append(gone, w)
		}
	}
	slices.SortFunc(gone, func(a, b *work) int { return a.n - b.n })
	for _, w := range gone {
		c.background(t, w)
	}
}

func (c *Source) background(t *thread, w *work) {
	id := "task-" + w.item.ID
	w.task = &task{thread: t, work: w, info: protocol.AgentTask{
		ID: id, Type: protocol.TaskCommand, Title: agentview.Line(w.item.script()), Input: agentview.Cut(w.item.script(), agentview.MaxInOut, ""),
		State: protocol.AgentRunning, StartedAt: w.step.At,
	}}
	if t.agent == "" {
		w.task.info.StepID = w.item.ID
	}
	c.cmds[id] = w.task
	t.hidden[w.item.ID] = true // Codex lists it where it ends
	w.step.State = protocol.AgentDone
	if w.step.Tool != nil {
		tool := *w.step.Tool
		tool.TaskID = id
		w.step.Tool = &tool
	}
	c.extra(t, w.step)
	c.a.Task("", w.task.info)
}

func (c *Source) finishTask(t *thread, w *work, it item, step protocol.AgentStep) {
	state := step.State
	if state == protocol.AgentFailed && (it.ExitCode == nil || *it.ExitCode < 0) {
		state = protocol.AgentStopped
	}
	if step.Tool != nil {
		step.Tool.TaskID = w.task.info.ID
	}
	step.State = state
	c.change(t, step)
	c.closeTask(w.task, state, it.ExitCode)
}

func (c *Source) closeTask(k *task, state protocol.AgentState, code *int) {
	if !settledState(k.info.State) {
		k.info.State, k.info.ExitCode, k.info.EndedAt = state, code, agentview.Now()
		c.a.Task("", k.info)
	}
	c.forgetTasks()
}

// forgetTasks drops the commands that nobody can ask for any more.
func (c *Source) forgetTasks() {
	if len(c.cmds) < 100 {
		return
	}
	kept := c.a.Tasks()
	for id := range c.cmds {
		if !slices.ContainsFunc(kept, func(t protocol.AgentTask) bool { return t.ID == id }) {
			delete(c.cmds, id)
		}
	}
}

// unsent tells the messages that Codex has and has not read. it is one that
// is in the conversation now, or nil when the turn is over.
func (c *Source) unsent(it *item) {
	if it == nil {
		c.sent = nil
	} else {
		c.sent = slices.DeleteFunc(slices.Clone(c.sent), func(m agentview.Message) bool { return m.ID == it.Client })
	}
	c.tellSent()
}

func (c *Source) tellSent() {
	var fixed []protocol.AgentMessage
	for _, m := range c.sent {
		fixed = append(fixed, protocol.AgentMessage{ID: m.ID, Text: m.Text, Files: len(m.Files), Fixed: true})
	}
	c.a.Fixed(fixed)
}

// show tells what holds for the agent.
func (c *Source) show() {
	if c.main == nil {
		return
	}
	mode, is, open := c.is.mode(), c.is, c.main.open
	c.a.Set(func(s *agentview.State) {
		s.Mode, s.Modes, s.Model, s.Effort, s.Shown, s.Can = mode, modes, is.Model, is.Effort, true, nil
		if open {
			s.Can = abilities
		}
	})
	if is.Model != "" {
		c.sess.Report(protocol.Report{Model: &is.Model})
	}
}

var abilities = []protocol.AgentAbility{
	protocol.CanSend, protocol.CanSendNow, protocol.CanSendFiles, protocol.CanInterrupt, protocol.CanSetMode, protocol.CanSetModel, protocol.CanCommands,
}

// cutter returns what cuts the texts of an item, so that Read finds the rest.
func (c *Source) cutter(t *thread, turn, id string) cutter {
	return func(part, text string, limit int) *protocol.AgentText {
		return agentview.Cut(text, limit, ref{kind: refItem, thread: t.id, turn: turn, item: id, part: part}.String())
	}
}

var errNoConnection = errors.New("Codex does not answer")

func (c *Source) connected() (*conn, error) {
	if s := c.srv.connection(); s != nil {
		return s, nil
	}
	return nil, errNoConnection
}
