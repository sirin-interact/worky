package agentview

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

const (
	defaultSteps = 60
	maxSteps     = 200
	// MaxPage is about how much the steps of a page weigh at most.
	MaxPage = 256 << 10

	// How much of the output of a command waits for a client. What is more is
	// skipped.
	maxPending = 32 << 10
	// With this many messages before it, a view waits longer to send more.
	longQueue = 32
)

// How long a view collects changes before it sends them. Tests change these.
var (
	flushSoon  = 15 * time.Millisecond
	flushEvery = 100 * time.Millisecond
	flushLate  = time.Second
)

// Weight is about how large a step is in a message.
func Weight(s protocol.AgentStep) int {
	n := 300 + textWeight(s.Text)
	if t := s.Tool; t != nil {
		n += 300 + textWeight(t.Input) + textWeight(t.Output) + textWeight(t.Patch)
		for _, todo := range t.Todos {
			n += 40 + len(todo.Text)
		}
	}
	return n
}

func textWeight(t *protocol.AgentText) int {
	if t == nil {
		return 0
	}
	return 60 + len(t.Text) + len(t.Text)/8
}

// View is what one client has open of a conversation. Agent.mu guards what is
// not said to be guarded otherwise.
type View struct {
	// ID is what the client knows it by.
	ID uint32

	a     *Agent
	agent string
	limit int
	// send passes a message to the client. It does not wait, and returns how
	// many are before the next one.
	send func(event string, data any) (waiting int)
	// sendMu is held while messages are made and sent, so that they keep their
	// order. It is taken before Agent.mu.
	sendMu sync.Mutex

	answers bool // can accept asks for this session
	started bool // the client knows ID
	over    bool
	timer   *time.Timer
	sentAt  time.Time

	// What the client has not been told.
	reset   *Page
	status  bool
	steps   map[string]protocol.AgentStep
	appends []protocol.AgentAppend
	tasks   map[string]bool
	goneIDs []string
	follows map[string]*following
}

// following is the output of a command that a view shows.
type following struct {
	stop    func()
	started bool // the client has the first piece
	dirty   bool
	next    Output
}

func (v *View) clear() {
	v.reset, v.status = nil, false
	v.steps, v.appends, v.tasks, v.goneIDs = nil, nil, nil, nil
}

func (v *View) step(s protocol.AgentStep) {
	if v.steps == nil {
		v.steps = make(map[string]protocol.AgentStep)
	}
	v.steps[s.ID] = s
	v.appends = slices.DeleteFunc(v.appends, func(a protocol.AgentAppend) bool { return a.ID == s.ID })
	v.soon()
}

func (v *View) append(id, text string) {
	if s, ok := v.steps[id]; ok {
		now := protocol.AgentText{}
		if s.Text != nil {
			now = *s.Text
		}
		now.Text += text
		now.Lines = Cut(now.Text, len(now.Text), "").Lines
		s.Text = &now
		v.steps[id] = s
	} else if n := len(v.appends); n > 0 && v.appends[n-1].ID == id {
		v.appends[n-1].Text += text
	} else {
		v.appends = append(v.appends, protocol.AgentAppend{ID: id, Text: text})
	}
	v.soon()
}

func (v *View) gone(id string) {
	delete(v.steps, id)
	v.appends = slices.DeleteFunc(v.appends, func(a protocol.AgentAppend) bool { return a.ID == id })
	v.goneIDs = append(v.goneIDs, id)
	v.soon()
}

func (v *View) task(id string, gone []string) {
	if v.tasks == nil {
		v.tasks = make(map[string]bool)
	}
	v.tasks[id] = true
	for _, id := range gone {
		delete(v.tasks, id)
		v.goneIDs = append(v.goneIDs, id)
	}
	v.soon()
}

// soon has the client told, with what comes until then.
func (v *View) soon() {
	if !v.started || v.over || v.timer != nil {
		return
	}
	v.timer = time.AfterFunc(max(flushSoon, flushEvery-time.Since(v.sentAt)), v.flush)
}

// Start lets the messages of a view through. The client has its ID now.
func (v *View) Start() {
	v.a.mu.Lock()
	defer v.a.mu.Unlock()
	v.started = true
	if v.reset != nil || v.status || len(v.steps) > 0 || len(v.appends) > 0 || len(v.tasks) > 0 || len(v.goneIDs) > 0 {
		v.soon()
	}
}

func (v *View) flush() {
	v.sendMu.Lock()
	defer v.sendMu.Unlock()
	v.a.mu.Lock()
	v.timer, v.sentAt = nil, time.Now()
	if v.over {
		v.a.mu.Unlock()
		return
	}
	changes, outputs := v.take()
	v.a.mu.Unlock()

	waiting := 0
	for _, c := range changes {
		waiting = v.send(protocol.EventAgentChanged, c)
	}
	for _, o := range outputs {
		waiting = v.send(protocol.EventAgentOutput, o)
	}
	if waiting > longQueue {
		v.a.mu.Lock()
		v.sentAt = time.Now().Add(flushLate)
		if v.timer != nil {
			v.timer.Reset(flushLate)
		}
		v.a.mu.Unlock()
	}
}

// take returns what to tell the client. The caller holds Agent.mu.
func (v *View) take() (changes []protocol.AgentChanged, outputs []protocol.AgentOutput) {
	a := v.a
	steps := make([]protocol.AgentStep, 0, len(v.steps))
	for _, s := range v.steps {
		steps = append(steps, s)
	}
	sortSteps(steps)
	now := protocol.AgentChanged{View: v.ID}
	if v.reset != nil {
		// What came since is newer than the page.
		page := slices.DeleteFunc(slices.Clone(v.reset.Steps), func(s protocol.AgentStep) bool {
			_, newer := v.steps[s.ID]
			return newer
		})
		steps = append(page, steps...)
		sortSteps(steps)
		now.Reset, now.Before = true, v.reset.Before
		if v.agent == "" {
			now.Tasks = a.taskList()
		}
		v.status, v.tasks, v.goneIDs = true, nil, nil
	}
	if v.agent == "" {
		if v.status {
			now.Status = a.status()
		}
		for _, t := range a.tasks {
			if v.tasks[t.ID] {
				now.Tasks = append(now.Tasks, *t)
			}
		}
	}
	now.Gone = v.goneIDs
	weight := 0
	for _, s := range steps {
		if w := Weight(s); weight > 0 && weight+w > 2*MaxPage {
			changes = append(changes, now)
			now, weight = protocol.AgentChanged{View: v.ID}, 0
		}
		weight += Weight(s)
		now.Steps = append(now.Steps, s)
	}
	now.Append = v.appends
	if now.Reset || now.Status != nil || len(now.Steps)+len(now.Append)+len(now.Tasks)+len(now.Gone) > 0 {
		changes = append(changes, now)
	}
	v.clear()

	for id, f := range v.follows {
		if !f.started || !f.dirty {
			continue
		}
		outputs = append(outputs, protocol.AgentOutput{View: v.ID, ID: id, Text: Clean(f.next.Text), Skipped: f.next.Skipped, Ended: f.next.Ended})
		ended := f.next.Ended
		f.next, f.dirty = Output{}, false
		if ended {
			delete(v.follows, id)
		}
	}
	return changes, outputs
}

// Open opens a view of a conversation. Nothing is sent before Start.
func (a *Agent) Open(ctx context.Context, id uint32, agent string, limit int, send func(event string, data any) int) (*View, *protocol.AgentOpenResult, *protocol.Error) {
	if limit <= 0 {
		limit = defaultSteps
	}
	v := &View{ID: id, a: a, agent: agent, limit: min(limit, maxSteps), send: send, follows: make(map[string]*following)}
	a.openMu.Lock()
	defer a.openMu.Unlock()

	a.mu.Lock()
	src := a.src
	if a.closed || src == nil || a.conversation == "" {
		a.mu.Unlock()
		return nil, nil, protocol.Errorf(protocol.ErrNotFound, "the session has no conversation that can be shown")
	}
	f := a.feeds[agent]
	at := ""
	if f == nil {
		f = newFeed()
		a.feeds[agent] = f
	} else {
		at = f.at
	}
	f.views = append(f.views, v)
	begun := f.begun
	a.mu.Unlock()
	a.sess.Shown(1)

	var err error
	if !begun {
		var stop func()
		if at, stop, err = src.Watch(agent); err == nil {
			a.mu.Lock()
			f.stop = stop
			a.mu.Unlock()
		}
	}
	var page Page
	if err == nil {
		page, err = src.History(ctx, agent, at, v.limit)
	}
	if err != nil {
		v.Close()
		return nil, nil, failure(err)
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if !begun {
		f.begin(at, page)
	}
	// What came while the page was read is newer than the page.
	f.arrange(page.Steps)
	steps := slices.DeleteFunc(slices.Clone(page.Steps), func(s protocol.AgentStep) bool {
		_, newer := v.steps[s.ID]
		return newer || f.lives[s.ID] != nil
	})
	steps = append(steps, f.liveSteps()...)
	for id, s := range v.steps {
		if f.lives[id] == nil {
			steps = append(steps, s)
		}
	}
	v.steps, v.appends = nil, nil
	sortSteps(steps)
	out := &protocol.AgentOpenResult{View: id, Steps: steps, Before: page.Before}
	if out.Steps == nil {
		out.Steps = []protocol.AgentStep{}
	}
	if agent == "" {
		out.Status, out.Tasks = a.status(), a.taskList()
		v.status, v.tasks = false, nil
	}
	return v, out, nil
}

// failure is what a client is told when a source fails.
func failure(err error) *protocol.Error {
	switch {
	case errors.Is(err, ErrNotFound):
		return protocol.Errorf(protocol.ErrNotFound, "%v", err)
	case errors.Is(err, ErrOver), errors.Is(err, ErrDraft):
		return protocol.Errorf(protocol.ErrConflict, "%v", err)
	case errors.Is(err, ErrDialog):
		return protocol.Errorf(protocol.ErrBusy, "%v", err)
	}
	return protocol.Errorf(protocol.ErrUnavailable, "the agent: %v", err)
}

// restart has the views of a feed begin anew.
func (a *Agent) restart(agent string, f *feed) {
	a.openMu.Lock()
	defer a.openMu.Unlock()
	a.mu.Lock()
	if a.feeds[agent] != f || a.closed || a.src == nil { // begin does it, once there is a source
		a.mu.Unlock()
		return
	}
	src, stop, conversation := a.src, f.stop, a.conversation
	f.clear()
	limit := 0
	for _, v := range f.views {
		limit = max(limit, v.limit)
	}
	a.mu.Unlock()
	if stop != nil {
		stop()
	}

	var at string
	var page Page
	var err error
	if conversation != "" {
		if at, stop, err = src.Watch(agent); err == nil {
			a.mu.Lock()
			shown := a.feeds[agent] == f
			if shown {
				f.stop = stop
			}
			a.mu.Unlock()
			if !shown {
				stop()
				return
			}
			page, err = src.History(a.hub.ctx, agent, at, limit)
		}
	}
	if err != nil {
		page = Page{} // the client sees an empty one, and the terminal is there
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, v := range f.views {
		v.clear()
		v.reset = &page
		v.soon()
	}
	f.begin(at, page)
}

// More returns the steps before the ones a view has.
func (v *View) More(ctx context.Context, before string, limit int) (protocol.AgentMoreResult, *protocol.Error) {
	if before == "" {
		return protocol.AgentMoreResult{}, protocol.Errorf(protocol.ErrInvalidRequest, "before is missing")
	}
	if limit <= 0 {
		limit = defaultSteps
	}
	src := v.a.source()
	if src == nil {
		return protocol.AgentMoreResult{}, failure(ErrNotFound) // the program was just started again
	}
	page, err := src.History(ctx, v.agent, before, min(limit, maxSteps))
	if err != nil {
		return protocol.AgentMoreResult{}, failure(err)
	}
	v.a.mu.Lock()
	if f := v.a.feeds[v.agent]; f != nil {
		f.arrange(page.Steps)
	}
	v.a.mu.Unlock()
	if page.Steps == nil {
		page.Steps = []protocol.AgentStep{}
	}
	return protocol.AgentMoreResult{Steps: page.Steps, Before: page.Before}, nil
}

// Follow gives the output of a command. Pieces come after started is called.
func (v *View) Follow(id string) (out protocol.AgentOutput, started func(), perr *protocol.Error) {
	src, ok := v.a.source().(Follower)
	if !ok {
		return out, nil, protocol.Errorf(protocol.ErrNotFound, "no output of %q", id)
	}
	v.Unfollow(id)
	f := &following{}
	v.a.mu.Lock()
	if v.over || len(v.follows) >= maxTasks {
		v.a.mu.Unlock()
		return out, nil, protocol.Errorf(protocol.ErrNotFound, "no such view")
	}
	v.follows[id] = f
	v.a.mu.Unlock()
	now, stop, err := src.Follow(id, func(o Output) { v.output(f, o) })
	v.a.mu.Lock()
	if err != nil || now.Ended {
		if v.follows[id] == f {
			delete(v.follows, id)
		}
	} else {
		f.stop = stop
	}
	over := v.follows[id] != f
	v.a.mu.Unlock()
	if err != nil {
		return out, nil, failure(err)
	}
	if over && stop != nil {
		stop()
	}
	out = protocol.AgentOutput{View: v.ID, ID: id, Text: Clean(now.Text), Skipped: now.Skipped, Ended: now.Ended, More: now.More}
	return out, func() {
		v.a.mu.Lock()
		defer v.a.mu.Unlock()
		if f.started = true; f.dirty {
			v.soon()
		}
	}, nil
}

func (v *View) output(f *following, o Output) {
	v.a.mu.Lock()
	defer v.a.mu.Unlock()
	f.next.Text += o.Text
	f.next.Skipped = f.next.Skipped || o.Skipped
	f.next.Ended = f.next.Ended || o.Ended
	if text, cut := Tail(f.next.Text, maxPending); cut {
		f.next.Text, f.next.Skipped = text, true
	}
	if f.dirty = true; f.started {
		v.soon()
	}
}

// Unfollow ends Follow.
func (v *View) Unfollow(id string) {
	v.a.mu.Lock()
	f := v.follows[id]
	delete(v.follows, id)
	v.a.mu.Unlock()
	if f != nil && f.stop != nil {
		f.stop()
	}
}

// Close ends the view. A conversation without a view is not read any more.
func (v *View) Close() {
	a := v.a
	a.mu.Lock()
	was, answering := v.over, v.answers
	v.over = true
	if v.timer != nil {
		v.timer.Stop()
	}
	var stops []func()
	for _, f := range v.follows {
		if f.stop != nil {
			stops = append(stops, f.stop)
		}
	}
	clear(v.follows)
	if f := a.feeds[v.agent]; f != nil {
		f.views = slices.DeleteFunc(f.views, func(o *View) bool { return o == v })
		if len(f.views) == 0 {
			delete(a.feeds, v.agent)
			if f.stop != nil {
				stops = append(stops, f.stop)
			}
		}
	}
	a.mu.Unlock()
	if !was {
		if answering {
			_ = a.handBack("", true)
		}
		a.sess.Shown(-1)
	}
	for _, stop := range stops {
		stop()
	}
}

// SubscribeAnswers holds asks for this session only, until the view closes.
func (v *View) SubscribeAnswers() {
	v.a.mu.Lock()
	defer v.a.mu.Unlock()
	if !v.over && v.agent == "" {
		v.answers = true
	}
}

// The caller holds a.mu.
func (a *Agent) answering() bool {
	if f := a.feeds[""]; f != nil {
		for _, v := range f.views {
			if v.answers && !v.over {
				return true
			}
		}
	}
	return a.hub.answering()
}
