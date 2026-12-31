package agentview

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// These are for a client. They may wait for the agent.

// How long the agent gets to take a message.
const sendLimit = 10 * time.Second

func refuse(what string) *protocol.Error {
	return protocol.Errorf(protocol.ErrInvalidRequest, "%s does not work in this session", what)
}

// Answer passes on an answer. It reaches the ask that it names, or nothing.
func (a *Agent) Answer(ctx context.Context, p protocol.AgentAnswerParams) *protocol.Error {
	print, _ := json.Marshal(p)
	// One at a time: of two clients that answer the same, one is late.
	a.answerMu.Lock()
	defer a.answerMu.Unlock()
	a.mu.Lock()
	i := slices.IndexFunc(a.asks, func(o *protocol.AgentAsk) bool { return o.ID == p.AskID })
	if i < 0 {
		was, ok := find(a.answers, p.AskID)
		a.mu.Unlock()
		if ok && was.what == string(print) {
			return nil
		}
		return protocol.Errorf(protocol.ErrConflict, "nobody waits for this answer any more")
	}
	ask, src := *a.asks[i], a.src
	a.mu.Unlock()
	answerer, ok := src.(Answerer)
	if !ask.Here || !ok {
		return protocol.Errorf(protocol.ErrConflict, "only the terminal can answer this")
	}
	if perr := fits(ask, p); perr != nil {
		return perr
	}
	if err := answerer.Answer(ctx, ask, p); err != nil {
		if errors.Is(err, ErrOver) {
			a.Settled(ask.ID)
		}
		return failure(err)
	}
	a.mu.Lock()
	a.answers = remember(a.answers, done{p.AskID, string(print)})
	a.mu.Unlock()
	a.Settled(ask.ID)
	return nil
}

// fits checks an answer against what was asked.
func fits(ask protocol.AgentAsk, p protocol.AgentAnswerParams) *protocol.Error {
	wrong := func(what string) *protocol.Error { return protocol.Errorf(protocol.ErrInvalidRequest, "%s", what) }
	size := len(p.Text)
	for _, answer := range p.Answers {
		size += len(answer.Text)
	}
	if size > protocol.MaxAgentMessage {
		return wrong("the answer is too long")
	}
	if ask.Kind != protocol.AskQuestion {
		i := slices.IndexFunc(ask.Choices, func(c protocol.AgentChoice) bool { return c.ID == p.Choice })
		switch {
		case i < 0 || len(p.Answers) > 0:
			return wrong("no such choice")
		case p.Text != "" && !ask.Choices[i].Reply:
			return wrong("this choice takes no text")
		}
		return nil
	}
	if p.Choice != "" || p.Text != "" || len(p.Answers) != len(ask.Questions) {
		return wrong("answer every question once")
	}
	for _, q := range ask.Questions {
		i := slices.IndexFunc(p.Answers, func(o protocol.AgentAnswer) bool { return o.QuestionID == q.ID })
		if i < 0 {
			return wrong("answer every question once")
		}
		answer := p.Answers[i]
		text := strings.TrimSpace(answer.Text) != ""
		n := len(answer.Options)
		if text {
			if !q.Other {
				return wrong("this question takes no text")
			}
			n++
		}
		if n == 0 || n > 1 && !q.Many {
			return wrong("choose one option for a question, or more where that is possible")
		}
		for j, id := range answer.Options {
			known := slices.ContainsFunc(q.Options, func(o protocol.AgentOption) bool { return o.ID == id })
			if !known || slices.Contains(answer.Options[:j], id) {
				return wrong("no such option")
			}
		}
	}
	return nil
}

// HandBack leaves an ask, or all with "", to the terminal.
func (a *Agent) HandBack(id string) *protocol.Error {
	a.mu.Lock()
	var back []string
	found := id == ""
	for i, ask := range a.asks {
		if id != "" && ask.ID != id {
			continue
		}
		found = true
		if ask.Here && !a.state.Shown {
			back = append(back, ask.ID)
			now := *ask
			now.Here = false
			a.asks[i] = &now
		}
	}
	src := a.src
	a.mu.Unlock()
	if !found {
		return protocol.Errorf(protocol.ErrNotFound, "nobody waits for this answer any more")
	}
	if answerer, ok := src.(Answerer); ok {
		for _, id := range back {
			answerer.HandBack(id)
		}
	}
	if len(back) > 0 {
		a.changed()
	}
	return nil
}

func validID(id string) bool {
	return len(id) >= 8 && len(id) <= 64 && strings.IndexFunc(id, func(r rune) bool {
		return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '-' || r == '_')
	}) < 0
}

// Send passes a message to the agent, or puts it in the queue until its turn
// is over.
func (a *Agent) Send(ctx context.Context, p protocol.AgentSendParams) (queued bool, perr *protocol.Error) {
	switch {
	case !validID(p.ID):
		return false, protocol.Errorf(protocol.ErrInvalidRequest, "the id takes 8 to 64 letters, digits, - and _")
	case len(p.Text) > protocol.MaxAgentMessage || len(p.Files) > 20:
		return false, protocol.Errorf(protocol.ErrInvalidRequest, "the message is too long")
	case strings.TrimSpace(p.Text) == "" && len(p.Files) == 0:
		return false, protocol.Errorf(protocol.ErrInvalidRequest, "the message is empty")
	}
	for _, path := range p.Files {
		if info, err := os.Stat(path); err != nil || !filepath.IsAbs(path) || !info.Mode().IsRegular() {
			return false, protocol.Errorf(protocol.ErrNotFound, "no file %q", path)
		}
	}
	a.pumpMu.Lock()
	defer a.pumpMu.Unlock()
	a.mu.Lock()
	if was, ok := find(a.sent, p.ID); ok {
		waits := slices.ContainsFunc(a.queue, func(m *Message) bool { return m.ID == p.ID })
		a.mu.Unlock()
		if was.what != p.Text {
			return false, protocol.Errorf(protocol.ErrConflict, "another message had this id")
		}
		return waits, nil
	}
	src := a.src
	sender, ok := src.(Sender)
	working := a.turn != nil
	switch {
	case !ok || !a.can(protocol.CanSend):
		perr = refuse("sending messages")
	case len(p.Files) > 0 && !a.can(protocol.CanSendFiles):
		perr = refuse("sending files")
	case p.Now && working && !a.can(protocol.CanSendNow):
		perr = refuse("sending a message while the agent works")
	case a.blocked():
		perr = protocol.Errorf(protocol.ErrBusy, "the agent waits for an answer")
	case len(a.queue) >= maxQueue:
		perr = protocol.Errorf(protocol.ErrLimit, "%d messages wait already", len(a.queue))
	}
	a.mu.Unlock()
	if perr != nil {
		return false, perr
	}
	if r, ok := src.(Refuser); ok {
		if err := r.Refuses(Message{ID: p.ID, Text: p.Text, Files: p.Files}); err != nil {
			return false, failure(err)
		}
	}
	// Once it is on its way it goes to an end, also when who sent it is gone. They
	// send it again under its id, which has to be known then.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sendLimit)
	defer cancel()
	if err := a.free(ctx, src, p.Clear); err != nil {
		return false, failure(err)
	}

	m := &Message{ID: p.ID, Text: p.Text, Files: p.Files, Now: p.Now && working}
	a.mu.Lock()
	if queued = working && !p.Now || !working && len(a.queue) > 0; queued {
		a.queue = append(a.queue, m)
		a.sent = remember(a.sent, done{p.ID, p.Text})
		over := a.turn == nil // it ended just now
		a.mu.Unlock()
		a.changed()
		if over {
			a.pump()
		}
		return true, nil
	}
	a.mu.Unlock()
	if err := sender.Send(ctx, *m); err != nil {
		return false, failure(err)
	}
	a.mu.Lock()
	a.sent = remember(a.sent, done{p.ID, p.Text})
	a.mu.Unlock()
	return false, nil
}

// free sees to it that no text in the terminal is in the way of a message.
func (a *Agent) free(ctx context.Context, src Source, clear bool) error {
	a.mu.Lock()
	draft := a.state.Draft
	a.mu.Unlock()
	d, ok := src.(Discarder)
	if !draft || !ok {
		return nil
	}
	if drafted, err := d.Drafted(ctx); err != nil || !drafted {
		return err
	}
	if !clear {
		return ErrDraft
	}
	return d.Discard(ctx)
}

// How long a message that could not be passed on waits before the next try.
// Tests change this.
var (
	retryFirst = 2 * time.Second
	retryLast  = time.Minute
)

// pump passes on the messages whose time has come.
func (a *Agent) pump() {
	a.mu.Lock()
	idle := len(a.queue) == 0 || a.pumping
	a.pumping = a.pumping || !idle
	a.wait = retryFirst
	a.mu.Unlock()
	if !idle {
		go a.deliver()
	}
}

func (a *Agent) deliver() {
	a.pumpMu.Lock()
	defer a.pumpMu.Unlock()
	for {
		a.mu.Lock()
		a.pumping = false
		sender, ok := a.src.(Sender)
		if !ok || len(a.queue) == 0 || a.turn != nil || a.blocked() || !a.can(protocol.CanSend) {
			a.mu.Unlock()
			return
		}
		m, src := a.queue[0], a.src
		a.mu.Unlock()
		ctx, cancel := context.WithTimeout(a.hub.ctx, sendLimit)
		err := a.free(ctx, src, false)
		if err == nil {
			err = sender.Send(ctx, *m)
		}
		cancel()
		if r, ok := src.(Refuser); ok && errors.Is(err, ErrRefused) && m.refusedAgain() {
			a.mu.Lock()
			a.drop(m.ID)
			a.wait = retryFirst // the next one begins anew
			a.mu.Unlock()
			r.Unsent(*m, err)
			a.changed()
			continue
		}
		if err != nil {
			// It stays, and can be taken back.
			a.mu.Lock()
			wait := a.wait
			a.wait = min(2*wait, retryLast)
			if a.retry != nil {
				a.retry.Stop()
			}
			a.retry = time.AfterFunc(wait, a.deliver)
			a.mu.Unlock()
			return
		}
		a.mu.Lock()
		if len(a.queue) > 0 && a.queue[0] == m {
			a.queue = slices.Delete(a.queue, 0, 1)
		}
		a.mu.Unlock()
		a.changed()
	}
}

// mostRefused is how often the agent can say no to a message before it leaves
// the queue.
const mostRefused = 4

// refusedAgain counts that the agent said no, and reports whether that was
// often enough. Tries at almost the same time are one: each message that joins
// the queue has the first one tried.
func (m *Message) refusedAgain() bool {
	if time.Since(m.refusedAt) >= retryFirst/2 {
		m.refused, m.refusedAt = m.refused+1, time.Now()
	}
	return m.refused >= mostRefused
}

// drop takes a message out of the queue, and returns it. It can be sent again
// under the same ID. The caller holds a.mu.
func (a *Agent) drop(id string) *Message {
	i := slices.IndexFunc(a.queue, func(m *Message) bool { return m.ID == id })
	if i < 0 {
		return nil
	}
	m := a.queue[i]
	a.queue = slices.Delete(a.queue, i, i+1)
	a.sent = slices.DeleteFunc(a.sent, func(d done) bool { return d.id == id })
	return m
}

// TakeBack takes a message out of the queue.
func (a *Agent) TakeBack(id string) (out protocol.AgentTakeBackResult, perr *protocol.Error) {
	a.pumpMu.Lock() // it may be on its way
	defer a.pumpMu.Unlock()
	a.mu.Lock()
	m := a.drop(id)
	if m == nil {
		_, sent := find(a.sent, id)
		sent = sent || slices.ContainsFunc(a.fixed, func(m protocol.AgentMessage) bool { return m.ID == id })
		a.mu.Unlock()
		if sent {
			return out, protocol.Errorf(protocol.ErrConflict, "the agent has the message already")
		}
		return out, protocol.Errorf(protocol.ErrNotFound, "no message %q waits", id)
	}
	a.mu.Unlock()
	a.changed()
	a.pump() // it can have been in the way of the others
	out.Text, out.Files = m.Text, m.Files
	if out.Files == nil {
		out.Files = []string{}
	}
	return out, nil
}

// Interrupt ends a turn.
func (a *Agent) Interrupt(ctx context.Context, turn string) *protocol.Error {
	a.mu.Lock()
	interrupter, ok := a.src.(Interrupter)
	var perr *protocol.Error
	switch {
	case !ok || !a.can(protocol.CanInterrupt):
		perr = refuse("ending a turn")
	case a.turn == nil || a.turn.id != turn || turn == "":
		perr = protocol.Errorf(protocol.ErrConflict, "that turn is over")
	case a.blocked(): // whether the terminal asks for a subagent is for the source to see
		perr = protocol.Errorf(protocol.ErrBusy, "the agent waits for an answer")
	}
	a.mu.Unlock()
	if perr != nil {
		return perr
	}
	if err := interrupter.Interrupt(ctx, turn); err != nil {
		return failure(err)
	}
	return nil
}

// SetMode changes the mode of the agent.
func (a *Agent) SetMode(ctx context.Context, mode protocol.AgentMode) *protocol.Error {
	a.mu.Lock()
	setter, ok := a.src.(ModeSetter)
	ok = ok && a.can(protocol.CanSetMode) && slices.Contains(a.state.Modes, mode)
	a.mu.Unlock()
	if !ok {
		return refuse("this mode")
	}
	if err := setter.SetMode(ctx, mode); err != nil {
		return failure(err)
	}
	return nil
}

// SetModel changes the model of the agent.
func (a *Agent) SetModel(ctx context.Context, model, effort string) *protocol.Error {
	a.mu.Lock()
	setter, ok := a.src.(ModelSetter)
	ok = ok && a.can(protocol.CanSetModel)
	a.mu.Unlock()
	if !ok || model == "" {
		return refuse("changing the model")
	}
	if err := setter.SetModel(ctx, model, effort); err != nil {
		return failure(err)
	}
	return nil
}

// Context returns what fills the context of the agent.
func (a *Agent) Context(ctx context.Context) (protocol.AgentContextResult, *protocol.Error) {
	a.mu.Lock()
	reader, ok := a.src.(ContextReader)
	ok = ok && a.can(protocol.CanContext)
	a.mu.Unlock()
	if !ok {
		return protocol.AgentContextResult{}, refuse("reading the context")
	}
	out, err := reader.Context(ctx)
	if err != nil {
		return protocol.AgentContextResult{}, failure(err)
	}
	return out, nil
}

// Commands returns the commands of the agent's program.
func (a *Agent) Commands(ctx context.Context) ([]protocol.AgentCommand, *protocol.Error) {
	a.mu.Lock()
	commander, ok := a.src.(Commander)
	ok = ok && a.can(protocol.CanCommands)
	a.mu.Unlock()
	if !ok {
		return nil, refuse("listing commands")
	}
	list, err := commander.Commands(ctx)
	if err != nil {
		return nil, failure(err)
	}
	if list == nil {
		list = []protocol.AgentCommand{}
	}
	return list, nil
}

// Read returns a part of a text that was cut.
func (a *Agent) Read(ctx context.Context, ref string) (protocol.AgentReadResult, *protocol.Error) {
	src := a.source()
	if src == nil {
		return protocol.AgentReadResult{}, failure(ErrNotFound)
	}
	text, next, err := src.Read(ctx, ref)
	if err != nil {
		return protocol.AgentReadResult{}, failure(err)
	}
	return protocol.AgentReadResult{Text: text, Next: next}, nil
}

// Files returns the directory for what is sent to the agent, and makes it. It is
// told once, when a view opens. An agent that is not ready then can be soon.
func (a *Agent) Files() string {
	if _, ok := a.source().(Sender); !ok {
		return ""
	}
	return a.folder()
}

// folder returns the directory of the session, and makes it. It is removed with
// the session.
func (a *Agent) folder() string {
	if a.hub.dir == "" {
		return ""
	}
	dir := filepath.Join(a.hub.dir, a.sess.Info().ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ""
	}
	return dir
}
