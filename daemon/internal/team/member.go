package team

import (
	"cmp"
	"context"
	"log/slog"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/guard"
	"github.com/sirin-interact/worky/daemon/internal/peer"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

const (
	// Commands that wait for the host.
	maxPending = 32
	// How long the host may take to answer one.
	answerLimit = 20 * time.Second
	// A host that no longer knows this member is asked again this often, in
	// case it was a mistake.
	refusedWait = 30 * time.Minute
)

// How long to wait before the host is tried again: longer each time, up to the
// second value. Tests lower them.
var retryFirst, retryMost = time.Second, time.Minute

// follower keeps a copy up to date with its host.
type follower struct {
	cancel context.CancelFunc
	done   chan struct{}
	kick   chan struct{}
	// settled is closed once the host has answered, or has not.
	settled chan struct{}
}

// follow starts to keep up with the host. The caller holds t.mu.
func (t *team) follow() {
	ctx, cancel := context.WithCancel(t.m.ctx)
	f := &follower{cancel: cancel, done: make(chan struct{}), kick: make(chan struct{}, 1), settled: make(chan struct{})}
	t.follower = f
	t.status, t.refusal = protocol.TeamConnecting, nil
	if t.m.ctx.Err() != nil {
		close(f.done)
		close(f.settled)
		return
	}
	t.m.start(func() {
		defer close(f.done)
		defer cancel()
		t.keepUp(ctx, f)
	})
}

// unfollow ends that, and waits until it has ended. The caller does not hold
// t.mu.
func (t *team) unfollow() {
	t.mu.Lock()
	f := t.follower
	t.follower = nil
	t.mu.Unlock()
	if f != nil {
		f.cancel()
		<-f.done
	}
}

// retryNow has a host that did not answer tried at once.
func (t *team) retryNow() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.follower != nil && t.conn == nil {
		select {
		case t.follower.kick <- struct{}{}:
		default:
		}
	}
}

func (t *team) keepUp(ctx context.Context, f *follower) {
	settled := false
	for tries := 0; ; tries++ {
		began := time.Now()
		var refusal *protocol.Error
		guard.Do("following a team's host", func() {
			refusal = t.session(ctx, func() {
				if !settled {
					settled = true
					close(f.settled)
				}
			})
		})
		if ctx.Err() != nil {
			return
		}
		if time.Since(began) > 30*time.Second {
			tries = 0
		}
		wait := min(retryFirst<<min(tries, 10), retryMost)
		wait += time.Duration(rand.Int64N(int64(wait)/2 + 1)) // not all members at once

		t.mu.Lock()
		t.status, t.refusal = protocol.TeamOffline, refusal
		if refusal != nil && (refusal.Code == protocol.ErrUnauthorized || refusal.Code == protocol.ErrNotFound) {
			t.status, wait = protocol.TeamRemoved, refusedWait
		}
		t.mu.Unlock()
		if !settled {
			settled = true
			close(f.settled)
		}
		t.changed()

		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-f.kick:
			tries = -1
		case <-ctx.Done():
		}
		timer.Stop()
		if ctx.Err() != nil {
			return
		}
	}
}

// session is one connection to the host. It returns what the host had against
// it, if that is why it ended.
func (t *team) session(ctx context.Context, ready func()) *protocol.Error {
	t.mu.Lock()
	host, routes := t.meta.HostKey, slices.Clone(t.meta.Routes)
	hi := hello{Version: wireVersion, Team: t.id, Name: t.meta.As, Secret: t.meta.JoinSecret, Epoch: t.store.epoch, Rev: t.store.rev}
	t.mu.Unlock()

	conn, err := t.m.Port.Self().Dial(ctx, host, routes)
	if err != nil {
		slog.Debug("a team's host does not answer", "team", t.id, "err", err)
		return nil
	}
	l := &link{conn}
	defer l.Close()
	defer context.AfterFunc(ctx, func() { l.Close() })()
	if l.write(frame{said: said{Hello: &hi}}) != nil {
		return nil
	}

	over := make(chan struct{})
	defer close(over)
	go func() {
		ticker := time.NewTicker(pingEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				if l.write(frame{}) != nil {
					l.Close()
					return
				}
			case <-over:
				return
			}
		}
	}()
	defer t.disconnected(l)

	for {
		f, err := l.read(maxFrame, silence)
		if err != nil {
			return nil
		}
		if f.Refused != nil {
			return brief(f.Refused)
		}
		if f.Welcome != nil {
			t.welcomed(f.Welcome)
		}
		news := false
		if f.Delta != nil {
			if err := t.copy(f.Delta); err != nil {
				slog.Error("a team's list could not be copied", "team", t.id, "err", err)
				return protocol.Errorf(protocol.ErrIO, "%v", err)
			}
			if t.connected(l) {
				ready()
				t.send()
			}
			news = true
		}
		if f.Online != nil {
			f.Online = slices.DeleteFunc(f.Online, func(id string) bool { return !known(id) })
			f.Online = f.Online[:min(len(f.Online), 2*maxMembers)]
			t.mu.Lock()
			t.online = f.Online
			t.mu.Unlock()
			news = true
		}
		if news {
			t.changed()
		}
		// Last, so that whoever asked finds the change in the copy.
		if f.Reply != nil {
			t.mu.Lock()
			call := t.calls[f.Reply.ID]
			delete(t.calls, f.Reply.ID)
			t.mu.Unlock()
			if call != nil {
				call <- brief(f.Reply.Error)
			}
		}
	}
}

// brief shortens what a host says is wrong, which is shown and can be kept.
func brief(perr *protocol.Error) *protocol.Error {
	if perr == nil {
		return nil
	}
	// Never without words: a command that waits counts as refused by them.
	return protocol.Errorf(protocol.ErrorCode(peer.Shorten(string(perr.Code), 40)), "%s", cmp.Or(peer.Shorten(perr.Message, 300), "refused"))
}

// connected notes that the copy is complete and the host takes commands. It
// reports whether that is new.
func (t *team) connected(l *link) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.conn == l {
		return false
	}
	t.conn, t.lost, t.status, t.refusal = l, make(chan struct{}), protocol.TeamOpen, nil
	return true
}

func (t *team) disconnected(l *link) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.conn != l {
		return
	}
	close(t.lost)
	t.conn, t.online, t.calls = nil, nil, make(map[string]chan *protocol.Error)
	// The copy cannot tell when the host was there last.
	next := t.meta
	next.HostSeenAt = stamp(time.Now())
	if err := t.save(next); err != nil && !t.closed {
		slog.Warn("when a team's host was seen could not be saved", "team", t.id, "err", err)
	}
}

// welcomed keeps what the host says about itself. It may be found elsewhere
// the next time.
func (t *team) welcomed(w *welcome) {
	t.mu.Lock()
	defer t.mu.Unlock()
	next := t.meta
	next.JoinSecret = ""
	if name := cleanName(w.Name); name != "" {
		next.Name = name
	}
	if repo := peer.OneLine(w.Repo); len(repo) <= 300 {
		next.Repo = repo
	}
	if routes := peer.CleanRoutes(w.Routes); len(routes) > 0 {
		next.Routes = routes
	}
	if next.JoinSecret == t.meta.JoinSecret && next.Name == t.meta.Name && next.Repo == t.meta.Repo && slices.Equal(next.Routes, t.meta.Routes) {
		return
	}
	if err := t.save(next); err != nil {
		slog.Warn("where a team's host is could not be saved", "team", t.id, "err", err)
	}
}

// copy applies what the host sent.
func (t *team) copy(d *protocol.TeamDelta) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !d.Reset && (d.Epoch != t.store.epoch || d.Rev < t.store.rev) {
		return errOutOfOrder
	}
	if empty(d) && d.Rev == t.store.rev {
		return nil
	}
	if err := t.store.admit(d); err != nil {
		return err
	}
	return t.store.commit(d)
}

// waits says that a command can be handed in later. For the others it matters
// what the list looks like at that moment, or who is first.
func waits(c protocol.TeamCommand) bool {
	switch c.Kind {
	case protocol.TeamAdd, protocol.TeamNoteAdd, protocol.TeamDone, protocol.TeamRelease:
		return !c.Force
	}
	return false
}

// ask has the host carry out a command, or keeps it until the host is there.
func (t *team) ask(c protocol.TeamCommand) (queued bool, perr *protocol.Error) {
	if perr := check(&c); perr != nil {
		return false, perr
	}
	t.mu.Lock()
	if t.status == protocol.TeamRemoved {
		t.mu.Unlock()
		return false, protocol.Errorf(protocol.ErrUnauthorized, "this device is not a member any more")
	}
	// What was asked for before goes first.
	if t.conn == nil || t.unsent() >= 0 {
		defer t.changed()
		defer t.send()
		defer t.mu.Unlock()
		return t.queue(c)
	}
	t.mu.Unlock()
	answered, perr := t.call(c)
	if answered {
		return false, perr
	}
	if !waits(c) {
		return false, protocol.Errorf(protocol.ErrUnavailable, "the connection was lost before the host answered")
	}
	defer t.changed()
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.queue(c)
}

// call sends a command and waits for its answer. It may have been carried out
// even when there is none.
func (t *team) call(c protocol.TeamCommand) (answered bool, perr *protocol.Error) {
	t.mu.Lock()
	l, lost := t.conn, t.lost
	if l == nil {
		t.mu.Unlock()
		return false, nil
	}
	if t.calls[c.ID] != nil {
		t.mu.Unlock()
		return true, protocol.Errorf(protocol.ErrBusy, "the command is on its way")
	}
	answer := make(chan *protocol.Error, 1)
	t.calls[c.ID] = answer
	t.mu.Unlock()

	if l.write(frame{said: said{Command: &c}}) != nil {
		l.Close()
	}
	timer := time.NewTimer(answerLimit)
	defer timer.Stop()
	select {
	case perr := <-answer:
		return true, perr
	case <-lost:
	case <-timer.C:
		l.Close() // it is not worth much
	}
	// The answer can have come together with the end.
	select {
	case perr := <-answer:
		return true, perr
	default:
		return false, nil
	}
}

// queue keeps a command for later, on disk. The caller holds t.mu.
func (t *team) queue(c protocol.TeamCommand) (bool, *protocol.Error) {
	if !waits(c) {
		return false, protocol.Errorf(protocol.ErrUnavailable, "the host is not connected")
	}
	if slices.ContainsFunc(t.meta.Pending, func(p protocol.TeamPending) bool { return p.Command.ID == c.ID }) {
		return true, nil
	}
	if len(t.meta.Pending) >= maxPending {
		return false, protocol.Errorf(protocol.ErrLimit, "%d changes wait for the host, which is the most", maxPending)
	}
	next := t.meta
	next.Pending = append(slices.Clone(next.Pending), protocol.TeamPending{Command: c, At: stamp(time.Now())})
	if err := t.save(next); err != nil {
		return false, protocol.Errorf(protocol.ErrIO, "%v", err)
	}
	return true, nil
}

// unsent returns the place of the first command the host has not had, or -1.
// The caller holds t.mu.
func (t *team) unsent() int {
	return slices.IndexFunc(t.meta.Pending, func(p protocol.TeamPending) bool { return p.Error == "" })
}

// send hands the host what waited for it, in its order.
func (t *team) send() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.sending || t.conn == nil || t.unsent() < 0 {
		return
	}
	t.sending = true
	t.m.start(func() {
		for t.sendOne() {
			t.changed()
		}
		// Once for all of them. Should this machine go down before, they are
		// handed in once more, which changes nothing.
		t.mu.Lock()
		defer t.mu.Unlock()
		if err := t.save(t.meta); err != nil && !t.closed {
			slog.Warn("a team's waiting changes could not be saved", "team", t.id, "err", err)
		}
	})
}

func (t *team) sendOne() (more bool) {
	t.mu.Lock()
	at := t.unsent()
	if at < 0 || t.conn == nil {
		t.sending = false
		t.mu.Unlock()
		return false
	}
	c := t.meta.Pending[at].Command
	t.mu.Unlock()

	answered, perr := t.call(c)

	t.mu.Lock()
	defer t.mu.Unlock()
	if !answered || perr != nil && (perr.Code == protocol.ErrIO || perr.Code == protocol.ErrUnavailable || perr.Code == protocol.ErrBusy) {
		t.sending = false // the next connection tries again
		return false
	}
	t.settle(c.ID, perr)
	return true
}

// settle takes a command off the list of those that wait, or notes why it was
// refused, for the user to see. The caller holds t.mu, and saves it.
func (t *team) settle(id string, perr *protocol.Error) {
	next := t.meta
	next.Pending = slices.Clone(next.Pending)
	at := slices.IndexFunc(next.Pending, func(p protocol.TeamPending) bool { return p.Command.ID == id })
	if at < 0 {
		return
	}
	if perr != nil {
		next.Pending[at].Error = perr.Message
	} else {
		next.Pending = slices.Delete(next.Pending, at, at+1)
	}
	t.meta = next
}
