package agentview

import (
	"cmp"
	"reflect"
	"slices"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// These are for a source, to tell what it knows. None of them waits for a
// client or for the source.

// Converse says which conversation the session is in. With "" there is none
// that can be read. Another one than before has the views start over.
func (a *Agent) Converse(id string) {
	a.mu.Lock()
	if id == a.conversation {
		a.mu.Unlock()
		return
	}
	a.conversation = id
	a.fixed, a.answers = nil, nil
	a.mu.Unlock()
	a.StartOver("")
	a.changed()
}

// Set changes what holds for the agent. The fields are replaced, not changed
// in place, and the same again is no news.
func (a *Agent) Set(change func(s *State)) {
	a.mu.Lock()
	was := a.state
	change(&a.state)
	same := reflect.DeepEqual(was, a.state)
	// What kept messages back is gone.
	sends := slices.Contains(a.state.Can, protocol.CanSend)
	free := was.Draft && !a.state.Draft || sends && !slices.Contains(was.Can, protocol.CanSend)
	a.mu.Unlock()
	if same {
		return
	}
	a.changed()
	if free {
		a.pump()
	}
}

// Model returns the model that was told of, or "".
func (a *Agent) Model() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state.Model
}

// Begin says that a turn has begun. id is what Interrupter gets.
func (a *Agent) Begin(id string) {
	a.mu.Lock()
	if a.turn != nil && a.turn.id == id {
		a.mu.Unlock()
		return
	}
	a.turn, a.said, a.limited = &turn{id: id, began: Now(), doing: protocol.DoingThink}, true, false
	a.state.Settled = false
	a.mu.Unlock()
	a.changed()
}

// Doing says what the agent does in its turn. text is in the agent's words, or
// "" to leave what there is.
func (a *Agent) Doing(what protocol.AgentDoing, text string) {
	a.mu.Lock()
	t := a.turn
	same := t == nil || t.doing == what && (text == "" || text == t.text)
	if !same {
		t.doing, t.text = what, cmp.Or(text, t.text)
	}
	a.mu.Unlock()
	if !same {
		a.changed()
	}
}

// Used says how many tokens the turn has taken in and put out so far.
func (a *Agent) Used(in, out int64) {
	a.mu.Lock()
	t := a.turn
	same := t == nil || t.in == in && t.out == out
	if !same {
		t.in, t.out = in, out
	}
	a.mu.Unlock()
	if !same {
		a.changed()
	}
}

// End says that the turn is over, and with it what the agent waited for in it.
// limited is set when it ended because the provider would not take more.
func (a *Agent) End(limited bool) {
	a.mu.Lock()
	a.turn, a.said, a.limited = nil, true, limited
	a.asks = slices.DeleteFunc(a.asks, func(ask *protocol.AgentAsk) bool { return ask.TaskID == "" && !ask.Optional })
	a.mu.Unlock()
	a.changed()
	a.pump()
}

// Working reports whether there is a turn, and which.
func (a *Agent) Working() (id string, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.turn == nil {
		return "", false
	}
	return a.turn.id, true
}

// Task tells of a task, new or changed. Its Name is made here, from kind.
func (a *Agent) Task(kind string, t protocol.AgentTask) {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	if t.Type == protocol.TaskAgent {
		t.Name = a.name(kind, t.ID)
	}
	t.StartedAt = cmp.Or(t.StartedAt, Now())
	if !running(t.State) {
		t.EndedAt = cmp.Or(t.EndedAt, Now())
	}
	i := slices.IndexFunc(a.tasks, func(o *protocol.AgentTask) bool { return o.ID == t.ID })
	switch {
	case i >= 0:
		a.tasks[i] = &t
	case len(a.tasks) >= maxTasks:
		a.mu.Unlock()
		return
	default:
		a.tasks = append(a.tasks, &t)
	}
	if !running(t.State) {
		// Nobody waits for an answer any more.
		a.asks = slices.DeleteFunc(a.asks, func(ask *protocol.AgentAsk) bool { return ask.TaskID == t.ID })
	}
	gone := a.forgetTasks()
	for _, v := range a.views("") {
		v.task(t.ID, gone)
	}
	a.mu.Unlock()
	a.changed()
}

// forgetTasks drops the tasks that ended first, when there are many. The
// caller holds a.mu.
func (a *Agent) forgetTasks() (gone []string) {
	ended := 0
	for _, t := range a.tasks {
		if !running(t.State) {
			ended++
		}
	}
	for ; ended > endedTasks; ended-- {
		first := -1
		for i, t := range a.tasks {
			if !running(t.State) && (first < 0 || t.EndedAt < a.tasks[first].EndedAt) {
				first = i
			}
		}
		gone = append(gone, a.tasks[first].ID)
		a.tasks = slices.Delete(a.tasks, first, first+1)
	}
	return gone
}

// Tasks returns the tasks there are.
func (a *Agent) Tasks() []protocol.AgentTask {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.taskList()
}

func (a *Agent) taskList() []protocol.AgentTask {
	out := make([]protocol.AgentTask, len(a.tasks))
	for i, t := range a.tasks {
		out[i] = *t
	}
	return out
}

// Ask tells that the agent waits for an answer. Here says that the source can
// carry one. held reports whether it should: without a client that can answer
// the agent's terminal has to ask, and then Here is taken back.
func (a *Agent) Ask(ask protocol.AgentAsk) (held bool) {
	a.mu.Lock()
	if a.closed || len(a.asks) >= maxAsks || slices.ContainsFunc(a.asks, func(o *protocol.AgentAsk) bool { return o.ID == ask.ID }) {
		a.mu.Unlock()
		return false
	}
	// Under a.mu, so that an ask either sees the last client go or is there
	// for it to be handed back.
	ask.Here = ask.Here && (a.state.Shown || a.hub.answering())
	ask.At = cmp.Or(ask.At, Now())
	a.asks = append(a.asks, &ask)
	a.waits(ask.TaskID)
	a.mu.Unlock()
	a.changed()
	return ask.Here
}

// Settled says that an ask is over, whoever answered it.
func (a *Agent) Settled(id string) {
	a.mu.Lock()
	i := slices.IndexFunc(a.asks, func(o *protocol.AgentAsk) bool { return o.ID == id })
	if i < 0 {
		a.mu.Unlock()
		return
	}
	task := a.asks[i].TaskID
	a.asks = slices.Delete(a.asks, i, i+1)
	a.waits(task)
	free := !a.blocked()
	a.mu.Unlock()
	a.changed()
	if free {
		a.pump()
	}
}

// waits puts down whether a subagent waits for an answer. The caller holds
// a.mu.
func (a *Agent) waits(task string) {
	for i, t := range a.tasks {
		if t.ID != task || !running(t.State) {
			continue
		}
		now := *t
		now.State = protocol.AgentRunning
		if slices.ContainsFunc(a.asks, func(ask *protocol.AgentAsk) bool { return ask.TaskID == task && !ask.Optional }) {
			now.State = protocol.AgentWaiting
		}
		if now.State != t.State {
			a.tasks[i] = &now
			for _, v := range a.views("") {
				v.task(task, nil)
			}
		}
	}
}

// Asks returns what the agent waits for.
func (a *Agent) Asks() []protocol.AgentAsk {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]protocol.AgentAsk, len(a.asks))
	for i, ask := range a.asks {
		out[i] = *ask
	}
	return out
}

// Fixed tells the messages that the agent has and has not read. A message that
// came from here has the ID that it was sent with.
func (a *Agent) Fixed(messages []protocol.AgentMessage) {
	a.mu.Lock()
	same := slices.Equal(messages, a.fixed)
	a.fixed = slices.Clone(messages)
	a.mu.Unlock()
	if !same {
		a.changed()
	}
}

// Live tells a step that the conversation does not have yet, or changes one
// that it told before. Its Pos does not matter.
func (a *Agent) Live(agent string, step protocol.AgentStep) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if f := a.feeds[agent]; f != nil {
		f.live(step)
	}
}

// Append adds to the text of a step that Live told.
func (a *Agent) Append(agent, id, text string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if f := a.feeds[agent]; f != nil {
		f.append(id, text)
	}
}

// Settle tells steps as they are in the conversation, in their order there and
// with the Pos that History gives them. A step that was told by Live has the
// same ID. at is the place behind them.
func (a *Agent) Settle(agent, at string, steps ...protocol.AgentStep) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if f := a.feeds[agent]; f != nil {
		f.settle(at, steps)
	}
}

// Gone takes steps back that Live told and that did not come to be.
func (a *Agent) Gone(agent string, ids ...string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if f := a.feeds[agent]; f != nil {
		f.gone(ids)
	}
}

// StartOver has the views of a conversation begin anew, because it went on from
// another place.
func (a *Agent) StartOver(agent string) {
	a.mu.Lock()
	f := a.feeds[agent]
	a.mu.Unlock()
	if f != nil {
		go a.restart(agent, f)
	}
}

// Since is how long ago a time of the protocol was, in milliseconds.
func Since(at string) int64 {
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return 0
	}
	return max(0, time.Since(t).Milliseconds())
}
