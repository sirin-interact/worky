package agentview

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/session"
)

const (
	// The tasks that are kept after their end, for each session.
	endedTasks = 20
	// The most of anything a source can pile up here. A program that says it
	// started more is not believed.
	maxTasks = 500
	maxAsks  = 100
	maxQueue = 50
	// The IDs of messages and answers that are remembered, so that a client can
	// send one again.
	maxDone = 64
)

// State is what a source says of its agent, besides what there are methods for.
type State struct {
	Mode    *protocol.AgentMode
	Modes   []protocol.AgentMode
	Model   string
	Effort  string
	Context *protocol.AgentContext
	Can     []protocol.AgentAbility
	// Draft says that there is text in the terminal that a message would become
	// part of. Such a message waits, or is refused.
	Draft bool
	// Shown says that the terminal shows every ask as well as the clients, so
	// that none has to be handed back to it.
	Shown bool
	// Settled says that the agent, when its last turn ended, had nothing left
	// that goes on by itself: nothing in the background, and nothing scheduled.
	Settled bool
}

// Agent is what is known of the agent in one session.
//
// Nothing is asked of the source while mu is held, so a source may hold a lock
// of its own when it tells something.
type Agent struct {
	hub  *Hub
	sess *session.Session
	src  Source

	// openMu is held while a view is opened or starts over, which takes reading.
	// It is taken before mu.
	openMu sync.Mutex

	// publishMu is held while the session is told, so that the last word is the
	// newest.
	publishMu sync.Mutex
	published published

	// pumpMu is held while a message goes to the agent, so that they keep their
	// order.
	pumpMu sync.Mutex

	// answerMu is held while an answer is passed on.
	answerMu sync.Mutex

	mu           sync.Mutex
	key          string // of the run of the program that src is for
	runs         bool   // the program does
	closed       bool
	conversation string
	state        State
	turn         *turn
	said         bool // that it has had a turn
	limited      bool
	asks         []*protocol.AgentAsk
	answers      []done // the last ones, by ask
	tasks        []*protocol.AgentTask
	names        map[string]string // of the subagents, by ID
	fixed        []protocol.AgentMessage
	queue        []*Message
	retry        *time.Timer // tries again to pass a message on
	wait         time.Duration
	pumping      bool   // pump has begun one that is still to look at the queue
	sent         []done // the last messages, by ID
	feeds        map[string]*feed
}

// turn is what the agent works on.
type turn struct {
	id      string
	began   string
	doing   protocol.AgentDoing
	text    string
	in, out int64
}

// done remembers something that a client can ask for twice.
type done struct {
	id   string
	what string
}

func find(list []done, id string) (done, bool) {
	i := slices.IndexFunc(list, func(d done) bool { return d.id == id })
	if i < 0 {
		return done{}, false
	}
	return list[i], true
}

func remember(list []done, d done) []done {
	list = append(list, d)
	if len(list) > maxDone {
		list = slices.Delete(list, 0, len(list)-maxDone)
	}
	return list
}

// published is what the session was told last.
type published struct {
	readable bool
	agents   []protocol.SessionAgent
	state    protocol.State
	limited  bool
	settled  bool // and no message waits
}

func newAgent(hub *Hub, sess *session.Session) *Agent {
	return &Agent{hub: hub, sess: sess, names: make(map[string]string), feeds: make(map[string]*feed)}
}

// NewID returns an ID for something that has none of its own.
func NewID(prefix string) string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err) // the system's random source is broken
	}
	return prefix + hex.EncodeToString(b[:])
}

// Now is the time as the protocol has it.
func Now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

// can reports whether the source says that something works. The caller holds
// a.mu.
func (a *Agent) can(what protocol.AgentAbility) bool {
	return !a.closed && slices.Contains(a.state.Can, what)
}

// status returns what holds now. The caller holds a.mu.
func (a *Agent) status() *protocol.AgentStatus {
	s := &protocol.AgentStatus{
		Conversation: a.conversation, Mode: a.state.Mode, Modes: slices.Clone(a.state.Modes), Model: a.state.Model,
		Effort: a.state.Effort, Context: a.state.Context, Now: a.now(), Draft: a.state.Draft,
		Asks: make([]protocol.AgentAsk, 0, len(a.asks)), Queue: slices.Clone(a.fixed), Can: slices.Clone(a.state.Can),
	}
	for _, ask := range a.asks {
		s.Asks = append(s.Asks, *ask)
	}
	for _, m := range a.queue {
		s.Queue = append(s.Queue, protocol.AgentMessage{ID: m.ID, Text: m.Text, Files: len(m.Files)})
	}
	if s.Modes == nil {
		s.Modes = []protocol.AgentMode{}
	}
	if s.Queue == nil {
		s.Queue = []protocol.AgentMessage{}
	}
	if s.Can == nil || a.closed {
		s.Can = []protocol.AgentAbility{}
	}
	return s
}

// asking reports whether the agent or a subagent waits for an answer, and
// blocked whether the agent itself does. A message gets through beside a
// subagent that waits, unless the source finds the terminal taken. The caller
// holds a.mu.
func (a *Agent) asking() bool {
	return slices.ContainsFunc(a.asks, func(ask *protocol.AgentAsk) bool { return !ask.Optional })
}

func (a *Agent) blocked() bool {
	return slices.ContainsFunc(a.asks, func(ask *protocol.AgentAsk) bool { return ask.TaskID == "" && !ask.Optional })
}

// now returns what goes on. The caller holds a.mu.
func (a *Agent) now() *protocol.AgentNow {
	if t := a.turn; t != nil {
		n := &protocol.AgentNow{Turn: t.id, Doing: t.doing, Text: t.text, StartedAt: t.began, TokensIn: t.in, TokensOut: t.out}
		if a.blocked() {
			n.Doing = protocol.DoingAsk
		}
		return n
	}
	var first *protocol.AgentTask
	for _, t := range a.tasks {
		if t.Type == protocol.TaskAgent && running(t.State) && (first == nil || t.StartedAt < first.StartedAt) {
			first = t
		}
	}
	if first == nil {
		return nil
	}
	return &protocol.AgentNow{Doing: protocol.DoingAgents, StartedAt: first.StartedAt}
}

func running(s protocol.AgentState) bool {
	return s == protocol.AgentRunning || s == protocol.AgentWaiting
}

// name returns what a subagent is called: its kind and as much of its ID as
// tells it from the others. The caller holds a.mu.
func (a *Agent) name(kind, id string) string {
	if name := a.names[id]; name != "" {
		return name
	}
	kind = strings.ToLower(strings.Map(func(r rune) rune {
		if r == '-' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
			return r
		}
		return '-'
	}, cmp.Or(kind, "agent")))
	name := kind + "-" + id
	for n := 4; n < len(id); n++ {
		short := kind + "-" + id[:n]
		taken := false
		for _, other := range a.names {
			taken = taken || other == short
		}
		if !taken {
			name = short
			break
		}
	}
	a.names[id] = name
	return name
}

// publish tells the session what a list of sessions shows of the agent.
func (a *Agent) publish() {
	a.publishMu.Lock()
	defer a.publishMu.Unlock()
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	p := published{readable: a.conversation != "", limited: a.limited}
	for _, t := range a.tasks {
		if t.Type != protocol.TaskAgent || !running(t.State) {
			continue
		}
		p.agents = append(p.agents, protocol.SessionAgent{
			ID: t.ID, Name: t.Name, Title: t.Title, StartedAt: t.StartedAt, Waiting: t.State == protocol.AgentWaiting,
		})
	}
	switch {
	case a.asking(), len(a.asks) > 0 && a.turn == nil:
		p.state = protocol.StateWaiting
	case a.turn != nil || len(p.agents) > 0:
		p.state = protocol.StateWorking
	case a.said:
		p.state = protocol.StateDone
		p.settled = a.state.Settled && len(a.queue)+len(a.fixed) == 0
	}
	a.mu.Unlock()

	was := a.published
	a.published = p
	if p.readable != was.readable || !slices.Equal(p.agents, was.agents) {
		a.sess.ShowAgent(p.readable, p.agents)
	}
	news := p.state != was.state || p.limited != was.limited
	if news {
		var r protocol.Report
		if p.state != "" {
			r.State = &p.state
		}
		r.Limited = &p.limited
		a.sess.Report(r)
	}
	if news || p.settled != was.settled {
		a.sess.Settle(p.settled) // which the report has taken back
	}
}

// changed has the views get the status, and the session what it shows. The
// caller does not hold a.mu.
func (a *Agent) changed() {
	a.mu.Lock()
	for _, v := range a.views("") {
		v.status = true
		v.soon()
	}
	a.mu.Unlock()
	a.publish()
}

// views returns those of a conversation. The caller holds a.mu.
func (a *Agent) views(agent string) []*View {
	if f := a.feeds[agent]; f != nil {
		return f.views
	}
	return nil
}

// Session returns the session that the agent runs in.
func (a *Agent) Session() *session.Session { return a.sess }

func (a *Agent) source() Source {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.src
}

// begin gives the agent a source for the program that the session runs now, or
// has run last.
func (a *Agent) begin(key string, runs bool, make Factory) {
	a.mu.Lock()
	old := a.src
	a.src = nil
	a.mu.Unlock()
	if old != nil {
		old.Close()
	}
	a.publishMu.Lock()
	a.published = published{} // the session has forgotten it as well
	a.publishMu.Unlock()
	goesOn := a.sess.Info().Conversation
	a.mu.Lock()
	a.key, a.runs = key, runs
	had := a.conversation != ""
	if goesOn == "" || goesOn != a.conversation {
		a.queue = nil // what waits was not for another conversation
	}
	a.conversation, a.state, a.said, a.limited = "", State{}, false, false
	a.over()
	a.mu.Unlock()
	src := make(a.sess, a)
	a.mu.Lock()
	a.src = src
	had = had || a.conversation != "" // it can have told that already
	a.mu.Unlock()
	if had {
		a.StartOver("")
	}
	a.changed()
}

// ended is for when the program has ended. Its conversation can still be read.
func (a *Agent) ended() {
	a.mu.Lock()
	a.runs = false
	a.state.Can, a.state.Draft = nil, false
	a.over()
	a.mu.Unlock()
	a.changed()
}

// over ends all that needs a program. The messages that wait here do not: their
// user can take them back, or have the conversation go on. The caller holds a.mu.
func (a *Agent) over() {
	a.turn, a.asks, a.fixed = nil, nil, nil
	for i, t := range a.tasks {
		if running(t.State) {
			now := *t
			now.State, now.EndedAt = protocol.AgentStopped, Now()
			a.tasks[i] = &now
			for _, v := range a.views("") {
				v.task(t.ID, nil)
			}
		}
	}
}

// close ends the agent, when the session is gone or the daemon stops.
func (a *Agent) close() {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	a.closed = true
	if a.retry != nil {
		a.retry.Stop()
	}
	src := a.src
	var stops []func()
	for name, f := range a.feeds {
		if f.stop != nil {
			stops = append(stops, f.stop)
		}
		for _, v := range f.views {
			v.over = true
			for _, following := range v.follows {
				if following.stop != nil {
					stops = append(stops, following.stop)
				}
			}
		}
		delete(a.feeds, name)
	}
	a.mu.Unlock()
	for _, stop := range stops {
		stop()
	}
	if src != nil {
		src.Close()
	}
}
