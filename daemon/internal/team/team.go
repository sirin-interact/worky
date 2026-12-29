// Package team keeps lists of things to do that several people share.
//
// One member's daemon, the host's, keeps the list. The daemons of the others
// connect to it, have a copy, and hand in what their users want changed. The
// app only ever talks to its own daemon.
//
// The host must stay light, and must come back from anything: see store for
// what is on disk, state for what a list may hold, guest for what a connected
// member costs, and Manager.Host for a host that does not come back.
package team

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/share"
	"github.com/sirin-interact/worky/daemon/internal/statefile"
)

const (
	metaName     = "team.json"
	identityName = "identity.json"

	maxTeams    = 16
	defaultPort = 7434
	// How long joining waits for the host.
	joinLimit = dialLimit + 5*time.Second
)

var (
	errClosed     = errors.New("the team is gone")
	errOutOfOrder = errors.New("the host skipped a revision")
	errTooMuch    = errors.New("the host's list is larger than any should be")
)

// Projects is what teams need to know about the projects.
type Projects interface {
	List() []protocol.Project
}

// Options configures a Manager.
type Options struct {
	// Dir has a directory for each team, and this daemon's key.
	Dir      string
	Projects Projects
	// Origin returns the address of a project's repository, or "". UserName
	// returns what git calls the user there, or "".
	Origin, UserName func(path string) string
	// Share has the network interfaces lists are served on, or "all" for
	// every one with a private address. Without any it is this machine only.
	Share []string
}

// Manager owns the teams this daemon is in.
type Manager struct {
	Options
	ctx    context.Context
	cancel context.CancelFunc
	work   sync.WaitGroup

	id        atomic.Pointer[identity]
	strangers map[string]int // by address, under mu
	whole     chan struct{}

	// emitMu is held while an event is sent, so subscribers get events in the
	// order things happened.
	emitMu sync.Mutex

	// setupMu is held while teams are made, joined or left.
	setupMu sync.Mutex

	mu      sync.Mutex
	closed  bool
	teams   []*team
	subs    map[uint64]func(event string, data any)
	nextSub uint64

	netMu  sync.Mutex
	ln     net.Listener
	sharer *share.Sharer
}

// meta is what is kept of a team besides its list.
type meta struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Repo      string `json:"repo,omitempty"`
	ProjectID string `json:"projectId,omitempty"`
	Host      bool   `json:"host,omitempty"`

	// Of a list that is kept here: what an invitation has to show.
	Secret      string    `json:"secret,omitempty"`
	SecretUntil time.Time `json:"secretUntil,omitzero"`

	// Of a copy.
	HostKey    string                 `json:"hostKey,omitempty"`
	Routes     []string               `json:"routes,omitempty"`
	As         string                 `json:"as,omitempty"`
	JoinSecret string                 `json:"joinSecret,omitempty"`
	HostSeenAt string                 `json:"hostSeenAt,omitempty"`
	Pending    []protocol.TeamPending `json:"pending,omitempty"`
}

type team struct {
	m  *Manager
	id string

	mu     sync.Mutex
	meta   meta
	store  *store // nil when it cannot be read
	closed bool

	// Of a list that is kept here.
	guests   map[string]*guest
	presence int64 // changes with who is connected
	recent   []string

	// Of a copy.
	follower *follower
	status   protocol.TeamStatus
	refusal  *protocol.Error
	online   []string
	conn     *link         // while the host takes commands
	lost     chan struct{} // closed when conn is gone
	calls    map[string]chan *protocol.Error
	sending  bool
}

// Open returns a Manager with the teams in the options' directory. A daemon
// that is in none opens no port and starts nothing.
func Open(o Options) (*Manager, error) {
	id, err := loadIdentity(filepath.Join(o.Dir, identityName))
	if err != nil {
		return nil, err
	}
	m := &Manager{
		Options: o, strangers: make(map[string]int), whole: make(chan struct{}, maxWhole),
		subs: make(map[uint64]func(string, any)),
	}
	m.ctx, m.cancel = context.WithCancel(context.Background())
	if id == nil {
		return m, nil
	}
	m.id.Store(id)
	entries, err := os.ReadDir(o.Dir)
	if err != nil {
		return nil, err
	}
	serving := false
	for _, entry := range entries {
		if !entry.IsDir() || !teamPattern.MatchString(entry.Name()) {
			continue
		}
		t := m.newTeam(entry.Name())
		if err := statefile.Read(filepath.Join(t.dir(), metaName), &t.meta); err != nil || t.meta.ID != t.id {
			// One that was not made or removed to its end has no such file.
			slog.Warn("a team is left out", "team", t.id, "err", err)
			continue
		}
		if t.store, err = openStore(t.dir(), t.meta.Host); err != nil {
			slog.Error("a team's list cannot be read", "team", t.id, "err", err)
			t.store = nil
			if !t.meta.Host {
				// The host has it.
				t.store, err = createStore(t.dir(), blank(), false)
				if err != nil {
					t.store = nil
				}
			}
		}
		m.teams = append(m.teams, t)
		serving = serving || t.meta.Host
	}
	if serving {
		if err := m.listen(); err != nil {
			slog.Error("the lists kept here are not served", "err", err)
		}
	}
	for _, t := range m.teams {
		t.mu.Lock()
		switch {
		case t.store == nil:
		case t.meta.Host:
			t.runPending() // of a list that was taken over just before the end
		default:
			t.follow()
		}
		t.mu.Unlock()
	}
	return m, nil
}

// blank returns the list of a copy that has nothing yet.
func blank() *state {
	s := newState()
	s.epoch = newEpoch()
	return s
}

func (m *Manager) newTeam(id string) *team {
	return &team{m: m, id: id, guests: make(map[string]*guest), calls: make(map[string]chan *protocol.Error), status: protocol.TeamConnecting}
}

func (t *team) dir() string { return filepath.Join(t.m.Dir, t.id) }

// save replaces what is kept of the team. The caller holds t.mu.
func (t *team) save(next meta) error {
	if t.closed {
		return errClosed
	}
	if err := statefile.Write(filepath.Join(t.dir(), metaName), next); err != nil {
		return err
	}
	t.meta = next
	return syncDir(t.dir())
}

func (t *team) repo() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.meta.Repo
}

// Close ends the connections. What is on disk is complete at any time.
func (m *Manager) Close() {
	m.cancel()
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	m.netMu.Lock()
	if m.sharer != nil {
		m.sharer.Close()
	}
	if m.ln != nil {
		m.ln.Close()
	}
	m.netMu.Unlock()
	m.setupMu.Lock()
	defer m.setupMu.Unlock()
	m.work.Wait()
	for _, t := range m.all() {
		t.mu.Lock()
		t.closed = true
		if t.store != nil {
			t.store.close()
		}
		t.mu.Unlock()
	}
}

// start runs fn beside everything else, unless the Manager is being closed.
func (m *Manager) start(fn func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.closed {
		m.work.Go(fn)
	}
}

func (m *Manager) self() *identity { return m.id.Load() }

func (m *Manager) me() string {
	if id := m.self(); id != nil {
		return id.id
	}
	return ""
}

func (m *Manager) all() []*team {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.teams)
}

func (m *Manager) find(id string) *team {
	for _, t := range m.all() {
		if t.id == id {
			return t
		}
	}
	return nil
}

func (m *Manager) need(id string) (*team, *protocol.Error) {
	if t := m.find(id); t != nil {
		return t, nil
	}
	return nil, protocol.Errorf(protocol.ErrNotFound, "no team %q", id)
}

// Busy reports whether others may need this daemon, though its own user does
// not: it keeps a list for them.
func (m *Manager) Busy() bool {
	for _, t := range m.all() {
		t.mu.Lock()
		busy := t.meta.Host && t.store != nil && (len(t.store.members) > 1 || time.Now().Before(t.meta.SecretUntil))
		t.mu.Unlock()
		if busy {
			return true
		}
	}
	return false
}

// Subscribe calls fn for every event until the returned function is called.
// fn must not block.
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

func (m *Manager) emit(event string, data func() any) {
	m.emitMu.Lock()
	defer m.emitMu.Unlock()
	m.mu.Lock()
	subs := make([]func(string, any), 0, len(m.subs))
	for _, fn := range m.subs {
		subs = append(subs, fn)
	}
	m.mu.Unlock()
	if len(subs) == 0 {
		return
	}
	value := data()
	if value == nil {
		return
	}
	for _, fn := range subs {
		fn(event, value)
	}
}

// changed tells the clients about the team. It does not carry the list, which
// they get with team.get. The caller does not hold t.mu.
func (t *team) changed() {
	t.m.emit(protocol.EventTeamChanged, func() any {
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.closed {
			return nil
		}
		return protocol.TeamResult{Team: t.info()}
	})
}

// info describes the team. The caller holds t.mu.
func (t *team) info() protocol.Team {
	info := protocol.Team{
		ID: t.id, Name: t.meta.Name, Repo: t.meta.Repo, ProjectID: t.meta.ProjectID, Host: t.meta.Host, Status: t.status,
		Me: t.m.me(), HostSeenAt: t.meta.HostSeenAt, Online: slices.Clone(t.online), Pending: slices.Clone(t.meta.Pending), Limit: maxSize,
	}
	if t.meta.Host {
		info.Status, info.Online = protocol.TeamOpen, t.onlineLocked()
	}
	if t.store == nil {
		info.Status = protocol.TeamDamaged
	} else {
		info.Epoch, info.Rev, info.Size = t.store.epoch, t.store.rev, t.store.size
	}
	if info.Online == nil {
		info.Online = []string{}
	}
	if info.Pending == nil {
		info.Pending = []protocol.TeamPending{}
	}
	return info
}

func (t *team) result() protocol.TeamResult {
	t.mu.Lock()
	defer t.mu.Unlock()
	return protocol.TeamResult{Team: t.info()}
}

// List returns the teams.
func (m *Manager) List(p protocol.TeamListParams) protocol.TeamListResult {
	res := protocol.TeamListResult{Teams: []protocol.Team{}}
	for _, t := range m.all() {
		if p.Check {
			t.retryNow()
		}
		res.Teams = append(res.Teams, t.result().Team)
	}
	return res
}

// Get returns what has changed in a list since the client last asked.
func (m *Manager) Get(p protocol.TeamGetParams) (protocol.TeamDelta, *protocol.Error) {
	t, perr := m.need(p.TeamID)
	if perr != nil {
		return protocol.TeamDelta{}, perr
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.store == nil {
		return protocol.TeamDelta{}, protocol.Errorf(protocol.ErrUnavailable, "the list cannot be read")
	}
	return *t.store.since(p.Epoch, p.Since), nil
}

// identify makes this daemon's key when there is none.
func (m *Manager) identify() *protocol.Error {
	if m.self() != nil {
		return nil
	}
	id, err := createIdentity(filepath.Join(m.Dir, identityName), 0)
	if err != nil {
		return protocol.Errorf(protocol.ErrIO, "%v", err)
	}
	m.id.Store(id)
	return nil
}

func newSecret() string { return rand.Text() }

func (m *Manager) userName(given, path string) string {
	name := cleanName(given)
	if name == "" && m.UserName != nil {
		name = cleanName(m.UserName(path))
	}
	if name == "" {
		name, _ = os.Hostname()
	}
	return cmp.Or(cleanName(name), "?")
}

func (m *Manager) projectPath(id string) string {
	for _, p := range m.Projects.List() {
		if p.ID == id {
			return p.Path
		}
	}
	return ""
}

func (m *Manager) origin(path string) string {
	if m.Origin == nil || path == "" {
		return ""
	}
	return m.Origin(path)
}

// Create starts a list that is kept here.
func (m *Manager) Create(p protocol.TeamCreateParams) (protocol.TeamResult, *protocol.Error) {
	m.setupMu.Lock()
	defer m.setupMu.Unlock()
	var none protocol.TeamResult
	name := cleanName(p.Name)
	if name == "" {
		return none, protocol.Errorf(protocol.ErrInvalidRequest, "a team needs a name")
	}
	path := m.projectPath(p.ProjectID)
	if p.ProjectID != "" && path == "" {
		return none, protocol.Errorf(protocol.ErrNotFound, "no project %q", p.ProjectID)
	}
	if len(m.all()) >= maxTeams {
		return none, protocol.Errorf(protocol.ErrLimit, "%d teams are the most", maxTeams)
	}
	if perr := m.identify(); perr != nil {
		return none, perr
	}
	if err := m.listen(); err != nil {
		return none, protocol.Errorf(protocol.ErrIO, "%v", err)
	}

	t := m.newTeam("t_" + rand.Text()[:16])
	now := time.Now()
	s := blank()
	s.rev = 1
	me := protocol.TeamMember{ID: m.me(), Name: m.userName(p.As, path), Host: true, JoinedAt: stamp(now), SeenAt: stamp(now), Rev: 1}
	s.members[me.ID] = &me
	s.size = sizeOf(&me)
	return m.add(t, s, meta{
		ID: t.id, Name: name, Repo: m.origin(path), ProjectID: p.ProjectID, Host: true, As: me.Name,
		Secret: newSecret(), SecretUntil: now.Add(inviteFor),
	})
}

// add writes a new team to disk. What tells that it is there comes last.
func (m *Manager) add(t *team, s *state, about meta) (protocol.TeamResult, *protocol.Error) {
	var err error
	if t.store, err = createStore(t.dir(), s, about.Host); err == nil {
		if err = t.save(about); err != nil {
			t.store.close()
		}
	}
	if err != nil {
		_ = os.RemoveAll(t.dir())
		m.rest()
		return protocol.TeamResult{}, protocol.Errorf(protocol.ErrIO, "%v", err)
	}
	m.mu.Lock()
	m.teams = append(m.teams, t)
	m.mu.Unlock()
	t.changed()
	return t.result(), nil
}

// Invite returns the link with which others can join.
func (m *Manager) Invite(p protocol.TeamInviteParams) (protocol.TeamInviteResult, *protocol.Error) {
	var none protocol.TeamInviteResult
	t, perr := m.need(p.TeamID)
	if perr != nil {
		return none, perr
	}
	routes := m.routes()
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.meta.Host {
		return none, protocol.Errorf(protocol.ErrPermissionDenied, "only the host can invite")
	}
	// One that ends today is of little use to someone who reads it tomorrow.
	if p.Renew || time.Until(t.meta.SecretUntil) < 24*time.Hour {
		next := t.meta
		next.Secret, next.SecretUntil = newSecret(), time.Now().Add(inviteFor)
		if err := t.save(next); err != nil {
			return none, protocol.Errorf(protocol.ErrIO, "%v", err)
		}
	}
	link := invitation{Version: 1, Team: t.id, Name: t.meta.Name, Host: m.me(), Secret: t.meta.Secret, Routes: routes}.link()
	return protocol.TeamInviteResult{Link: link, ExpiresAt: stamp(t.meta.SecretUntil)}, nil
}

// Join becomes a member of the team a link is for. With the link of a new
// host, a team this daemon is in already goes on with that one.
func (m *Manager) Join(p protocol.TeamJoinParams) (protocol.TeamResult, *protocol.Error) {
	m.setupMu.Lock()
	defer m.setupMu.Unlock()
	var none protocol.TeamResult
	inv, perr := parseLink(p.Link)
	if perr != nil {
		return none, perr
	}
	if perr := m.identify(); perr != nil {
		return none, perr
	}
	if inv.Host == m.me() {
		return none, protocol.Errorf(protocol.ErrAlreadyExists, "this device keeps the list itself")
	}

	t := m.find(inv.Team)
	fresh := t == nil
	if fresh {
		if len(m.all()) >= maxTeams {
			return none, protocol.Errorf(protocol.ErrLimit, "%d teams are the most", maxTeams)
		}
		t = m.newTeam(inv.Team)
		about := meta{ID: t.id, Name: inv.Name, HostKey: inv.Host, Routes: inv.Routes, JoinSecret: inv.Secret, As: m.userName(p.As, "")}
		if _, perr := m.add(t, blank(), about); perr != nil {
			return none, perr
		}
	} else if perr := t.moveTo(inv, p); perr != nil {
		return none, perr
	}

	t.mu.Lock()
	t.follow()
	settled := t.follower.settled
	t.mu.Unlock()
	select {
	case <-settled:
	case <-time.After(joinLimit):
	case <-m.ctx.Done():
	}
	t.mu.Lock()
	status, refusal := t.status, t.refusal
	t.mu.Unlock()
	if status != protocol.TeamOpen && fresh {
		m.drop(t)
		if refusal != nil {
			return none, refusal
		}
		return none, protocol.Errorf(protocol.ErrUnavailable, "the host does not answer")
	}
	m.start(func() { m.match(t) })
	t.changed()
	return t.result(), nil
}

// moveTo has a team go on with the host of a link.
func (t *team) moveTo(inv invitation, p protocol.TeamJoinParams) *protocol.Error {
	t.mu.Lock()
	host := t.meta.Host
	t.mu.Unlock()
	if host && !p.Force {
		return protocol.Errorf(protocol.ErrInUse, "this device keeps the list of this team itself")
	}
	t.unfollow()
	defer t.m.rest()
	t.mu.Lock()
	defer t.mu.Unlock()
	next := t.meta
	next.Host, next.Secret, next.SecretUntil = false, "", time.Time{}
	next.HostKey, next.Routes, next.JoinSecret = inv.Host, inv.Routes, inv.Secret
	if name := cleanName(p.As); name != "" {
		next.As = name
	}
	if err := t.save(next); err != nil {
		if !t.meta.Host && t.store != nil {
			t.follow() // the one there was
		}
		return protocol.Errorf(protocol.ErrIO, "%v", err)
	}
	// After it is said that the list is somewhere else: a blank one here must
	// not be taken for it.
	if t.store == nil {
		fresh, err := createStore(t.dir(), blank(), false)
		if err != nil {
			return protocol.Errorf(protocol.ErrIO, "%v", err)
		}
		t.store = fresh
	}
	t.store.durable = false
	for _, g := range t.guests {
		g.cut()
	}
	return nil
}

// match finds the project a team is about.
func (m *Manager) match(t *team) {
	t.mu.Lock()
	repo, known := t.meta.Repo, t.meta.ProjectID
	t.mu.Unlock()
	if repo == "" || known != "" && m.projectPath(known) != "" {
		return
	}
	for _, p := range m.Projects.List() {
		if m.ctx.Err() != nil {
			return
		}
		if strings.EqualFold(m.origin(p.Path), repo) {
			_ = m.Link(protocol.TeamLinkParams{TeamID: t.id, ProjectID: p.ID})
			return
		}
	}
}

// Link says which of this daemon's projects a team is about.
func (m *Manager) Link(p protocol.TeamLinkParams) *protocol.Error {
	t, perr := m.need(p.TeamID)
	if perr != nil {
		return perr
	}
	path := m.projectPath(p.ProjectID)
	if p.ProjectID != "" && path == "" {
		return protocol.Errorf(protocol.ErrNotFound, "no project %q", p.ProjectID)
	}
	defer t.changed()
	t.mu.Lock()
	defer t.mu.Unlock()
	next := t.meta
	next.ProjectID = p.ProjectID
	if err := t.save(next); err != nil {
		return protocol.Errorf(protocol.ErrIO, "%v", err)
	}
	return nil
}

// Do changes a list.
func (m *Manager) Do(p protocol.TeamDoParams) (protocol.TeamDoResult, *protocol.Error) {
	t, perr := m.need(p.TeamID)
	if perr != nil {
		return protocol.TeamDoResult{}, perr
	}
	t.mu.Lock()
	host := t.meta.Host
	t.mu.Unlock()
	if host {
		return protocol.TeamDoResult{}, t.run(p.Command, m.me())
	}
	queued, perr := t.ask(p.Command)
	return protocol.TeamDoResult{Queued: queued}, perr
}

// Discard forgets a command that waits, or was refused.
func (m *Manager) Discard(p protocol.TeamDiscardParams) *protocol.Error {
	t, perr := m.need(p.TeamID)
	if perr != nil {
		return perr
	}
	defer t.changed()
	t.mu.Lock()
	defer t.mu.Unlock()
	t.settle(p.CommandID, nil)
	if err := t.save(t.meta); err != nil {
		return protocol.Errorf(protocol.ErrIO, "%v", err)
	}
	return nil
}

// RemoveMember takes someone out of a team whose list is kept here. The
// invitation ends with it: it is what they came in with.
func (m *Manager) RemoveMember(p protocol.TeamMemberParams) *protocol.Error {
	t, perr := m.need(p.TeamID)
	if perr != nil {
		return perr
	}
	defer t.changed()
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case !t.meta.Host:
		return protocol.Errorf(protocol.ErrPermissionDenied, "only the host can remove a member")
	case t.store == nil:
		return protocol.Errorf(protocol.ErrUnavailable, "the list cannot be read")
	case p.MemberID == m.me():
		return protocol.Errorf(protocol.ErrInvalidRequest, "the host cannot be removed")
	}
	next := t.meta
	next.Secret, next.SecretUntil = "", time.Time{}
	if err := t.save(next); err != nil {
		return protocol.Errorf(protocol.ErrIO, "%v", err)
	}
	return t.commit(t.store.leave(p.MemberID, time.Now()))
}

// Leave ends a membership. A team whose list is kept here ends altogether.
func (m *Manager) Leave(p protocol.TeamIDParams) *protocol.Error {
	m.setupMu.Lock()
	defer m.setupMu.Unlock()
	t, perr := m.need(p.TeamID)
	if perr != nil {
		return perr
	}
	t.mu.Lock()
	conn, lost := t.conn, t.lost
	t.mu.Unlock()
	if conn != nil && conn.write(frame{said: said{Leave: true}}) == nil {
		select {
		case <-lost: // the host has heard it
		case <-time.After(3 * time.Second):
		}
	}
	return m.drop(t)
}

// drop forgets a team, on disk too.
func (m *Manager) drop(t *team) *protocol.Error {
	t.unfollow()
	m.mu.Lock()
	m.teams = slices.DeleteFunc(m.teams, func(other *team) bool { return other == t })
	m.mu.Unlock()
	t.mu.Lock()
	t.closed = true
	if t.store != nil {
		t.store.close()
	}
	for _, g := range t.guests {
		g.cut()
	}
	t.mu.Unlock()
	m.rest()
	m.emit(protocol.EventTeamRemoved, func() any { return protocol.TeamIDParams{TeamID: t.id} })
	// Without this file it is no team, should the rest be in use.
	err := statefile.Remove(filepath.Join(t.dir(), metaName))
	if err == nil || errors.Is(err, os.ErrNotExist) {
		err = os.RemoveAll(t.dir())
	}
	if err != nil {
		return protocol.Errorf(protocol.ErrIO, "%v", err)
	}
	return nil
}

// Host has this daemon keep the list from its copy, for a host that does not
// come back. The members are known by their keys, and come over with a new
// link. Nothing does this by itself: two hosts would be two lists.
func (m *Manager) Host(p protocol.TeamIDParams) (protocol.TeamResult, *protocol.Error) {
	m.setupMu.Lock()
	defer m.setupMu.Unlock()
	var none protocol.TeamResult
	t, perr := m.need(p.TeamID)
	if perr != nil {
		return none, perr
	}
	refuse := func() *protocol.Error {
		t.mu.Lock()
		defer t.mu.Unlock()
		switch {
		case t.meta.Host:
			return protocol.Errorf(protocol.ErrAlreadyExists, "this device keeps the list already")
		case t.conn != nil:
			return protocol.Errorf(protocol.ErrConflict, "the host is connected")
		case t.store == nil || t.store.members[m.me()] == nil:
			return protocol.Errorf(protocol.ErrUnavailable, "this device has no copy of the list")
		}
		return nil
	}
	if perr := refuse(); perr != nil {
		return none, perr
	}
	if err := m.listen(); err != nil {
		return none, protocol.Errorf(protocol.ErrIO, "%v", err)
	}
	t.unfollow()
	if perr := t.takeOver(); perr != nil {
		t.mu.Lock()
		t.follow()
		t.mu.Unlock()
		m.rest()
		return none, perr
	}
	t.changed()
	return t.result(), nil
}

// takeOver makes the copy the list. The caller has ended the following.
func (t *team) takeOver() *protocol.Error {
	t.mu.Lock()
	defer t.mu.Unlock()
	d := t.store.since(0, 0)
	d.Rev++
	d.Epoch = newEpoch()
	for i := range d.Members {
		if host := d.Members[i].ID == t.m.me(); host != d.Members[i].Host {
			d.Members[i].Host, d.Members[i].Rev = host, d.Rev
		}
	}
	t.store.durable = true
	// An addition whose answer was lost must not bring back what is gone.
	if err := t.store.replace(d, slices.Clone(t.store.tombs)); err != nil {
		t.store.durable = false
		return protocol.Errorf(protocol.ErrIO, "%v", err)
	}
	next := t.meta
	next.Host, next.HostKey, next.Routes, next.JoinSecret, next.HostSeenAt = true, "", nil, "", ""
	next.Secret, next.SecretUntil = newSecret(), time.Now().Add(inviteFor)
	if err := t.save(next); err != nil {
		t.store.durable = false
		return protocol.Errorf(protocol.ErrIO, "%v", err)
	}
	t.runPending()
	return nil
}

// runPending carries out what waited for a host, now that the list is kept
// here. What was refused before stays refused. The caller holds t.mu.
func (t *team) runPending() {
	if t.unsent() < 0 {
		return
	}
	next := t.meta
	next.Pending = nil
	for _, p := range t.meta.Pending {
		if p.Error == "" {
			perr := t.runLocked(p.Command, t.m.me())
			if perr == nil {
				continue
			}
			p.Error = perr.Message
		}
		next.Pending = append(next.Pending, p)
	}
	if err := t.save(next); err != nil {
		slog.Warn("a team's waiting changes could not be saved", "team", t.id, "err", err)
	}
}

// rest closes the port when no list is kept here any more. The caller holds
// setupMu, and no team's mu.
func (m *Manager) rest() {
	for _, t := range m.all() {
		t.mu.Lock()
		host := t.meta.Host
		t.mu.Unlock()
		if host {
			return
		}
	}
	m.netMu.Lock()
	defer m.netMu.Unlock()
	if m.sharer != nil {
		m.sharer.Close()
	}
	if m.ln != nil {
		m.ln.Close()
	}
	m.sharer, m.ln = nil, nil
}

// listen serves the lists kept here to other machines, and to nobody but
// members. It is not the port the app
// uses, and nothing but lists can be reached through it.
func (m *Manager) listen() error {
	m.netMu.Lock()
	defer m.netMu.Unlock()
	if m.ln != nil {
		return nil
	}
	if m.ctx.Err() != nil {
		return net.ErrClosed
	}
	id := m.self()
	port := id.port
	if port == 0 && len(m.Share) > 0 {
		port = defaultPort
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		slog.Warn("the port for teams is taken; members do not find it by themselves", "port", port, "err", err)
		if ln, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
			return err
		}
	}
	addr, err := netip.ParseAddrPort(ln.Addr().String())
	if err != nil {
		ln.Close()
		return err
	}
	if id.port == 0 {
		// Links and members count on it from now on.
		file := filepath.Join(m.Dir, identityName)
		var saved storedIdentity
		if err = statefile.Read(file, &saved); err == nil {
			saved.Port = addr.Port()
			err = statefile.Write(file, saved)
		}
		if err != nil {
			ln.Close()
			return err
		}
		next := *id
		next.port = addr.Port()
		m.id.Store(&next)
	}
	if len(m.Share) > 0 {
		all := slices.Contains(m.Share, "all")
		if m.sharer, err = share.New(share.Options{All: all, Pick: m.Share, Addr: addr}); err != nil {
			ln.Close()
			return err
		}
		m.sharer.Start(m.accept)
	}
	m.ln = ln
	m.start(func() { _ = m.accept(ln) })
	slog.Info("serving team lists", "port", addr.Port())
	return nil
}

// routes returns the ways others can reach this daemon.
func (m *Manager) routes() []string {
	m.netMu.Lock()
	ln, sharer := m.ln, m.sharer
	m.netMu.Unlock()
	routes := []string{}
	if ln == nil {
		return routes
	}
	if sharer == nil {
		return append(routes, "tcp://"+ln.Addr().String())
	}
	status, perr := sharer.Status()
	if perr != nil {
		return routes
	}
	// There is room for some only, and nobody else can reach those that
	// connect containers and machines within this one.
	slices.SortStableFunc(status.Interfaces, func(a, b protocol.NetworkInterface) int { return inner(a.Name) - inner(b.Name) })
	for _, i := range status.Interfaces {
		if !i.Shared {
			continue
		}
		for _, addr := range i.Addresses {
			routes = append(routes, "tcp://"+net.JoinHostPort(addr, fmt.Sprint(status.Port)))
		}
	}
	return routes[:min(len(routes), maxRoutes)]
}

func inner(name string) int {
	for _, prefix := range []string{"br-", "docker", "veth", "virbr", "vEthernet"} {
		if strings.HasPrefix(name, prefix) {
			return 1
		}
	}
	return 0
}
