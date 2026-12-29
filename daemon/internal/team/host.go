package team

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"slices"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/guard"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

const (
	// Connections that have not said yet who they are.
	maxStrangers = 16
	// Whole lists on their way at a time. When a host comes back, all its
	// members come at once.
	maxWhole = 2
	// The least time between two notes of when a member was seen, each of
	// which is a change to the list.
	seenGap = 10 * time.Minute

	inviteFor = 7 * 24 * time.Hour
)

// guest is a member's connection to the host. Nothing is queued for it: it
// remembers what the member has, and what is missing is worked out when the
// connection can take it. So a slow member costs the host no more than others.
type guest struct {
	*link
	id     string
	wake   chan struct{}
	gone   chan struct{} // closed once the reading has ended
	reply  *reply        // under the team's mu
	online int64         // the version of who is online that was sent
	epoch  int64
	rev    int64
	// written says that the reply has been sent, for the next command.
	written chan struct{}
}

func (g *guest) stir() {
	select {
	case g.wake <- struct{}{}:
	default:
	}
}

// accept serves members until the listener is closed.
func (m *Manager) accept(ln net.Listener) error {
	for {
		raw, err := ln.Accept()
		if err != nil {
			if ne, ok := errors.AsType[net.Error](err); ok && ne.Timeout() {
				continue
			}
			return err
		}
		select {
		case m.strangers <- struct{}{}:
		default:
			raw.Close()
			continue
		}
		m.start(func() {
			guard.Do("a team member's connection", func() { m.receive(raw) })
		})
	}
}

// receive finds out who has connected, and serves that member.
func (m *Manager) receive(raw net.Conn) {
	known := false
	let := func() {
		if !known {
			known = true
			<-m.strangers
		}
	}
	defer let()
	defer raw.Close()
	defer context.AfterFunc(m.ctx, func() { raw.Close() })()

	id := m.self()
	if id == nil {
		return
	}
	conn := tls.Server(raw, id.tlsConfig(""))
	_ = raw.SetDeadline(time.Now().Add(greeting))
	if conn.HandshakeContext(m.ctx) != nil {
		return
	}
	_ = raw.SetDeadline(time.Time{})
	l := newLink(conn)
	first, err := l.read(maxGreeting, greeting)
	if err != nil || first.Hello == nil {
		return
	}
	hi := *first.Hello
	refuse := func(perr *protocol.Error) { _ = l.write(frame{Refused: perr}) }
	if hi.Version != wireVersion {
		refuse(protocol.Errorf(protocol.ErrUnsupportedProtocol, "the host speaks version %d", wireVersion))
		return
	}
	t := m.find(hi.Team)
	if t == nil {
		refuse(protocol.Errorf(protocol.ErrNotFound, "no such team here"))
		return
	}
	g := &guest{
		link: l, id: peer(conn), epoch: hi.Epoch, rev: hi.Rev,
		wake: make(chan struct{}, 1), gone: make(chan struct{}), written: make(chan struct{}, 1),
	}
	if perr := t.admit(g, hi); perr != nil {
		slog.Info("a team member was not let in", "team", t.id, "remote", raw.RemoteAddr().String(), "why", perr.Message)
		refuse(perr)
		return
	}
	let()
	t.serve(g)
}

// admit lets a member in, or someone with the secret of the invitation.
func (t *team) admit(g *guest, hi hello) *protocol.Error {
	defer t.changed()
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.meta.Host || t.closed {
		return protocol.Errorf(protocol.ErrNotFound, "no such team here")
	}
	if t.store == nil {
		return protocol.Errorf(protocol.ErrUnavailable, "the host cannot read the list")
	}
	now := time.Now()
	name := cleanName(hi.Name)
	member := t.store.members[g.id]
	switch {
	case member == nil:
		if hi.Secret == "" || !equal(hi.Secret, t.meta.Secret) || now.After(t.meta.SecretUntil) {
			return protocol.Errorf(protocol.ErrUnauthorized, "not a member, and no valid invitation")
		}
		if len(t.store.members) >= maxMembers {
			return protocol.Errorf(protocol.ErrLimit, "the team has %d members, which is the most", maxMembers)
		}
		if name == "" {
			name = "?"
		}
		if perr := t.setMember(protocol.TeamMember{ID: g.id, Name: name, JoinedAt: stamp(now), SeenAt: stamp(now)}); perr != nil {
			return perr
		}
	case name != "" && name != member.Name:
		next := *member
		next.Name = name
		if perr := t.setMember(next); perr != nil {
			return perr
		}
	}
	// A member that comes back over another network leaves a dead connection
	// behind.
	if old := t.guests[g.id]; old != nil {
		old.Close()
	}
	t.guests[g.id] = g
	t.presence++
	t.stirAll()
	return nil
}

// setMember adds or replaces a member. The caller holds t.mu.
func (t *team) setMember(member protocol.TeamMember) *protocol.Error {
	d := t.store.change()
	member.Rev = d.Rev
	d.Members = append(d.Members, member)
	d, perr := t.store.fit(d)
	if perr != nil {
		return perr
	}
	return t.commit(d)
}

// commit makes a change to a list that is kept here, and has everyone told.
// The caller holds t.mu.
func (t *team) commit(d *protocol.TeamDelta) *protocol.Error {
	if d == nil {
		return nil
	}
	if err := t.store.commit(d); err != nil {
		slog.Error("a change to a team's list could not be written", "team", t.id, "err", err)
		return protocol.Errorf(protocol.ErrIO, "the host could not save it")
	}
	t.stirAll()
	return nil
}

func (t *team) stirAll() {
	for _, g := range t.guests {
		g.stir()
	}
}

// serve talks to a member until the connection ends.
func (t *team) serve(g *guest) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer g.Close() // ends the reading too
		guard.Do("telling a team member", func() { t.tell(g) })
	}()
	t.listen(g)
	close(g.gone)
	g.Close()
	<-done

	t.mu.Lock()
	if t.guests[g.id] == g {
		delete(t.guests, g.id)
		t.presence++
		t.seen(g.id)
		t.stirAll()
	}
	t.mu.Unlock()
	t.changed()
}

// seen notes that a member was here until now. The caller holds t.mu.
func (t *team) seen(id string) {
	if t.store == nil || t.closed || !t.meta.Host || t.m.ctx.Err() != nil {
		return
	}
	member := t.store.members[id]
	if member == nil {
		return
	}
	if last, err := time.Parse(time.RFC3339, member.SeenAt); err == nil && time.Since(last) < seenGap {
		return
	}
	next := *member
	next.SeenAt = stamp(time.Now())
	_ = t.setMember(next)
}

// listen takes a member's commands, one at a time: the next is read when the
// answer to the one before is on its way.
func (t *team) listen(g *guest) {
	for {
		f, err := g.read(maxCommand, silence)
		if err != nil {
			return
		}
		switch {
		case f.Command != nil:
			perr := t.run(*f.Command, g.id)
			t.mu.Lock()
			g.reply = &reply{ID: f.Command.ID, Error: perr}
			t.mu.Unlock()
			g.stir()
			select {
			case <-g.written:
			case <-t.m.ctx.Done():
				return
			case <-time.After(writeLimit):
				return
			}
		case f.Leave:
			t.mu.Lock()
			if t.meta.Host && t.store != nil {
				_ = t.commit(t.store.leave(g.id, time.Now()))
			}
			t.mu.Unlock()
			t.changed()
			return
		default: // a ping
			if g.write(frame{}) != nil {
				return
			}
		}
	}
}

// run carries out a command on a list that is kept here.
func (t *team) run(c protocol.TeamCommand, by string) *protocol.Error {
	defer t.changed()
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.runLocked(c, by)
}

func (t *team) runLocked(c protocol.TeamCommand, by string) *protocol.Error {
	if !t.meta.Host || t.closed {
		return protocol.Errorf(protocol.ErrNotFound, "no such team here")
	}
	if t.store == nil {
		return protocol.Errorf(protocol.ErrUnavailable, "the list cannot be read")
	}
	if t.store.members[by] == nil {
		return protocol.Errorf(protocol.ErrUnauthorized, "not a member any more")
	}
	d, perr := t.store.plan(c, by, time.Now())
	if perr != nil {
		return perr
	}
	return t.commit(d)
}

// tell sends a member what it does not have, until the connection ends.
func (t *team) tell(g *guest) {
	first := frame{Welcome: &welcome{Name: t.meta.Name, Repo: t.repo(), Routes: t.m.routes()}}
	if g.write(first) != nil {
		return
	}
	greeted := false
	for {
		t.mu.Lock()
		if t.guests[g.id] != g || t.store == nil {
			t.mu.Unlock()
			return
		}
		if t.store.members[g.id] == nil {
			t.mu.Unlock()
			_ = g.write(frame{Refused: protocol.Errorf(protocol.ErrUnauthorized, "not a member any more")})
			return
		}
		whole := g.epoch != t.store.epoch || g.rev > t.store.rev || g.rev < t.store.floor
		var f frame
		if g.online != t.presence {
			g.online, f.Online = t.presence, t.onlineLocked()
		}
		if !whole && (!greeted || g.rev != t.store.rev) {
			f.Delta = t.store.since(g.epoch, g.rev)
		}
		f.Reply, g.reply = g.reply, nil
		t.mu.Unlock()

		if whole {
			// Made when it is this one's turn, so that only a few of them take
			// up memory.
			select {
			case t.m.whole <- struct{}{}:
			case <-g.gone:
				return
			}
			t.mu.Lock()
			if t.store != nil {
				f.Delta = t.store.since(g.epoch, g.rev)
			}
			t.mu.Unlock()
		}
		if f.Delta != nil {
			g.epoch, g.rev = f.Delta.Epoch, f.Delta.Rev
		}
		var err error
		if f.Delta != nil || f.Online != nil || f.Reply != nil {
			err = g.write(f)
			greeted = true
		}
		if whole {
			<-t.m.whole
		}
		if err != nil {
			return
		}
		if f.Reply != nil {
			select {
			case g.written <- struct{}{}:
			default:
			}
		}
		select {
		case <-g.wake:
		case <-g.gone:
			return
		}
	}
}

// onlineLocked returns the members that are connected, the host among them.
func (t *team) onlineLocked() []string {
	online := []string{t.m.me()}
	for id := range t.guests {
		online = append(online, id)
	}
	slices.Sort(online)
	return online
}
