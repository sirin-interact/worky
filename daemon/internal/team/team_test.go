package team

import (
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

const waitLimit = 20 * time.Second

func TestMain(m *testing.M) {
	retryFirst, retryMost = 20*time.Millisecond, 200*time.Millisecond
	os.Exit(m.Run())
}

type noProjects struct{}

func (noProjects) List() []protocol.Project {
	return []protocol.Project{{ID: "p_1", Path: "one"}, {ID: "p_2", Path: "two"}}
}

// daemon is the part of a member's daemon that has to do with teams.
type daemon struct {
	*Manager
	t    *testing.T
	dir  string
	name string
}

func startDaemon(t *testing.T, name string) *daemon {
	t.Helper()
	d := &daemon{t: t, dir: t.TempDir(), name: name}
	d.open()
	t.Cleanup(func() { d.Close() })
	return d
}

func (d *daemon) open() {
	d.t.Helper()
	m, err := Open(Options{
		Dir: d.dir, Projects: noProjects{},
		Origin:   func(path string) string { return "github.com/worky/" + path },
		UserName: func(string) string { return d.name },
	})
	if err != nil {
		d.t.Fatal(err)
	}
	d.Manager = m
}

func (d *daemon) restart() {
	d.t.Helper()
	d.Close()
	d.open()
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(waitLimit); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never happened: " + what)
		}
	}
}

func (d *daemon) team(id string) protocol.Team {
	d.t.Helper()
	for _, team := range d.List(protocol.TeamListParams{}).Teams {
		if team.ID == id {
			return team
		}
	}
	d.t.Fatalf("%s is not in the team", d.name)
	return protocol.Team{}
}

func (d *daemon) items(id string) map[string]protocol.TeamItem {
	d.t.Helper()
	delta, perr := d.Get(protocol.TeamGetParams{TeamID: id})
	if perr != nil {
		d.t.Fatal(perr)
	}
	items := make(map[string]protocol.TeamItem)
	for _, item := range delta.Items {
		items[item.ID] = item
	}
	return items
}

func (d *daemon) do(id string, c protocol.TeamCommand) (bool, *protocol.Error) {
	res, perr := d.Do(protocol.TeamDoParams{TeamID: id, Command: c})
	return res.Queued, perr
}

func (d *daemon) must(id string, c protocol.TeamCommand) (queued bool) {
	d.t.Helper()
	queued, perr := d.do(id, c)
	if perr != nil {
		d.t.Fatalf("%s cannot %s: %v", d.name, c.Kind, perr)
	}
	return queued
}

func (d *daemon) link(id string) string {
	d.t.Helper()
	res, perr := d.Invite(protocol.TeamInviteParams{TeamID: id})
	if perr != nil {
		d.t.Fatal(perr)
	}
	return res.Link
}

func (d *daemon) join(link string) {
	d.t.Helper()
	if _, perr := d.Join(protocol.TeamJoinParams{Link: link}); perr != nil {
		d.t.Fatalf("%s cannot join: %v", d.name, perr)
	}
}

func create(t *testing.T, host *daemon) string {
	t.Helper()
	res, perr := host.Create(protocol.TeamCreateParams{Name: "Worky", ProjectID: "p_2"})
	if perr != nil {
		t.Fatal(perr)
	}
	return res.Team.ID
}

func (d *daemon) level(id string, with *daemon) func() bool {
	return func() bool {
		a, b := d.team(id), with.team(id)
		return a.Epoch == b.Epoch && a.Rev == b.Rev
	}
}

func TestTeam(t *testing.T) {
	t.Parallel()
	host, bob := startDaemon(t, "Ann"), startDaemon(t, "Bob")
	id := create(t, host)
	host.must(id, command(protocol.TeamAdd, "item-one", ""))
	bob.join(host.link(id))

	if got := bob.items(id); got["item-one"].Title == "" {
		t.Fatalf("Bob has %v", got)
	}
	eventually(t, "the project is found by its repository", func() bool { return bob.team(id).ProjectID == "p_2" })
	eventually(t, "each sees the other online", func() bool { return len(bob.team(id).Online) == 2 && len(host.team(id).Online) == 2 })
	delta, _ := host.Get(protocol.TeamGetParams{TeamID: id})
	names := []string{}
	for _, m := range delta.Members {
		names = append(names, fmt.Sprint(m.Name, m.Host))
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"Anntrue", "Bobfalse"}) {
		t.Errorf("members: %v", names)
	}

	// The change is in the copy when the answer is there.
	if bob.must(id, command(protocol.TeamClaim, "claim-01", "item-one")) || bob.items(id)["item-one"].Owner != bob.me() {
		t.Error("Bob does not see what he took")
	}
	if host.items(id)["item-one"].Owner != bob.me() {
		t.Error("the host does not know")
	}
	if _, perr := host.do(id, command(protocol.TeamClaim, "claim-02", "item-one")); perr == nil || perr.Code != protocol.ErrConflict || !strings.Contains(perr.Message, "Bob") {
		t.Errorf("Ann takes it as well: %v", perr)
	}
	host.must(id, command(protocol.TeamNoteAdd, "note-001", "item-one"))
	eventually(t, "Bob sees the note", func() bool { return len(bob.items(id)["item-one"].Notes) == 1 })
}

func TestManyClaimAtOnce(t *testing.T) {
	t.Parallel()
	host := startDaemon(t, "Host")
	id := create(t, host)
	link := host.link(id)
	members := []*daemon{host}
	for i := range 5 {
		d := startDaemon(t, fmt.Sprint("Member ", i))
		d.join(link)
		members = append(members, d)
	}
	for round := range 20 {
		item := fmt.Sprintf("item-%04d", round)
		host.must(id, command(protocol.TeamAdd, item, ""))
		for _, d := range members {
			eventually(t, "the item is everywhere", func() bool { return d.items(id)[item].ID != "" })
		}
		var won atomic.Int32
		var all sync.WaitGroup
		for i, d := range members {
			all.Go(func() {
				_, perr := d.do(id, command(protocol.TeamClaim, fmt.Sprintf("claim-%d-%d", round, i), item))
				if perr == nil {
					won.Add(1)
				} else if perr.Code != protocol.ErrConflict {
					t.Errorf("%s: %v", d.name, perr)
				}
			})
		}
		all.Wait()
		if won.Load() != 1 {
			t.Fatalf("%d members have taken %s", won.Load(), item)
		}
	}
	for _, d := range members {
		eventually(t, "all copies are the same", d.level(id, host))
	}
}

// proxy stands for the network between a member and the host.
type proxy struct {
	net.Listener
	to    string
	mu    sync.Mutex
	conns []net.Conn
	down  bool
	bytes atomic.Int64
}

func startProxy(t *testing.T, to string) *proxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &proxy{Listener: ln, to: to}
	t.Cleanup(func() { ln.Close(); p.cut(true) })
	go func() {
		for {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", to)
			p.mu.Lock()
			if err != nil || p.down {
				in.Close()
				if out != nil {
					out.Close()
				}
				p.mu.Unlock()
				continue
			}
			p.conns = append(p.conns, in, out)
			p.mu.Unlock()
			go func() { _, _ = io.Copy(out, in); out.Close() }()
			go func() { n, _ := io.Copy(in, out); p.bytes.Add(n); in.Close() }()
		}
	}()
	return p
}

func (p *proxy) cut(down bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.down = down
	for _, c := range p.conns {
		c.Close()
	}
	p.conns = nil
}

// through returns a link that leads through the proxy, and has the host say
// the same about itself.
func through(t *testing.T, host *daemon, id string) (*proxy, string) {
	t.Helper()
	inv, perr := parseLink(host.link(id))
	if perr != nil {
		t.Fatal(perr)
	}
	p := startProxy(t, strings.TrimPrefix(inv.Routes[0], "tcp://"))
	inv.Routes = []string{"relay://somewhere/else", "tcp://" + p.Addr().String()}
	return p, inv.link()
}

// only keeps a member from finding another way than the proxy.
func (d *daemon) only(id string, p *proxy) {
	member := d.find(id)
	member.mu.Lock()
	defer member.mu.Unlock()
	member.meta.Routes = []string{"tcp://" + p.Addr().String()}
}

func TestConnectionLost(t *testing.T) {
	t.Parallel()
	host, bob := startDaemon(t, "Ann"), startDaemon(t, "Bob")
	id := create(t, host)
	for i := range 200 {
		host.must(id, command(protocol.TeamAdd, fmt.Sprintf("item-%04d", i), ""))
	}
	p, link := through(t, host, id)
	bob.join(link)
	bob.only(id, p)
	bob.must(id, command(protocol.TeamClaim, "claim-01", "item-0001"))

	p.cut(true)
	eventually(t, "Bob notices", func() bool { return bob.team(id).Status == protocol.TeamOffline })
	eventually(t, "the host notices", func() bool { return len(host.team(id).Online) == 1 })
	if len(bob.items(id)) != 200 {
		t.Error("the list is gone together with the host")
	}
	// What needs the host is refused, and what does not is kept.
	if _, perr := bob.do(id, command(protocol.TeamClaim, "claim-02", "item-0002")); perr == nil || perr.Code != protocol.ErrUnavailable {
		t.Errorf("a claim without the host: %v", perr)
	}
	if !bob.must(id, command(protocol.TeamDone, "done-001", "item-0001")) || !bob.must(id, command(protocol.TeamAdd, "item-new", "")) ||
		!bob.must(id, command(protocol.TeamNoteAdd, "note-001", "item-new")) {
		t.Error("they are not said to wait")
	}
	host.must(id, command(protocol.TeamRemove, "remove-1", "item-0003"))
	bob.restart() // with its changes still waiting
	bob.only(id, p)
	if got := bob.team(id); len(got.Pending) != 3 {
		t.Fatalf("%d changes wait after a restart", len(got.Pending))
	}

	before := p.bytes.Load()
	p.cut(false)
	bob.List(protocol.TeamListParams{Check: true})
	eventually(t, "the changes arrive", func() bool {
		items := host.items(id)
		return items["item-0001"].State == protocol.TeamItemDone && len(items["item-new"].Notes) == 1 && len(bob.team(id).Pending) == 0
	})
	eventually(t, "the copy is level", bob.level(id, host))
	if items := bob.items(id); items["item-0003"].ID != "" || len(items) != 200 {
		t.Errorf("Bob has %d items", len(items))
	}
	p.cut(true)
	eventually(t, "it is counted", func() bool { return p.bytes.Load() > before })
	whole := len(encode(host.find(id).store.since(0, 0)))
	if sent := p.bytes.Load() - before; sent > int64(whole)/4 {
		t.Errorf("coming back took %d bytes, with %d for the whole list", sent, whole)
	}
}

// The host is killed: its files are as they are at that moment, and nothing
// is said to anyone.
func TestHostKilled(t *testing.T) {
	t.Parallel()
	host, bob := startDaemon(t, "Ann"), startDaemon(t, "Bob")
	id := create(t, host)
	bob.join(host.link(id))
	for i := range 30 {
		bob.must(id, command(protocol.TeamAdd, fmt.Sprintf("item-%04d", i), ""))
	}
	killed := t.TempDir()
	if err := os.CopyFS(killed, os.DirFS(host.dir)); err != nil {
		t.Fatal(err)
	}
	host.Close()
	eventually(t, "Bob notices", func() bool { return bob.team(id).Status == protocol.TeamOffline })
	epoch := bob.team(id).Epoch
	bob.must(id, command(protocol.TeamNoteAdd, "note-001", "item-0007"))

	host.dir = killed
	host.open()
	if got := len(host.items(id)); got != 30 {
		t.Fatalf("the host has %d of 30 items after it came back", got)
	}
	eventually(t, "Bob is back", func() bool {
		return bob.team(id).Status == protocol.TeamOpen && len(host.items(id)["item-0007"].Notes) == 1
	})
	eventually(t, "the copy is level", bob.level(id, host))
	if bob.team(id).Epoch != epoch {
		t.Error("the whole list was sent again")
	}
}

func TestRefusedLater(t *testing.T) {
	t.Parallel()
	host, bob := startDaemon(t, "Ann"), startDaemon(t, "Bob")
	id := create(t, host)
	host.must(id, command(protocol.TeamAdd, "item-one", ""))
	p, link := through(t, host, id)
	bob.join(link)
	bob.only(id, p)
	bob.must(id, command(protocol.TeamClaim, "claim-01", "item-one"))
	p.cut(true)
	eventually(t, "Bob notices", func() bool { return bob.team(id).Status == protocol.TeamOffline })
	take := command(protocol.TeamClaim, "claim-02", "item-one")
	take.Force = true
	host.must(id, take)
	bob.must(id, command(protocol.TeamDone, "done-001", "item-one"))
	bob.must(id, command(protocol.TeamAdd, "item-two", ""))
	p.cut(false)
	eventually(t, "the refusal is shown and the rest goes on", func() bool {
		pending := bob.team(id).Pending
		return len(pending) == 1 && strings.Contains(pending[0].Error, "Ann") && host.items(id)["item-two"].ID != ""
	})
	if perr := bob.Discard(protocol.TeamDiscardParams{TeamID: id, CommandID: "done-001"}); perr != nil || len(bob.team(id).Pending) != 0 {
		t.Errorf("it cannot be put away: %v", perr)
	}
}

// The host's machine is gone for good. A member goes on with the list, the
// others follow, and even the old host can come back as a member.
func TestNewHost(t *testing.T) {
	t.Parallel()
	host, bob, cho := startDaemon(t, "Ann"), startDaemon(t, "Bob"), startDaemon(t, "Cho")
	id := create(t, host)
	bob.join(host.link(id))
	cho.join(host.link(id))
	host.must(id, command(protocol.TeamAdd, "item-one", ""))
	cho.must(id, command(protocol.TeamClaim, "claim-01", "item-one"))
	eventually(t, "Bob has it", bob.level(id, host))
	if _, perr := bob.Host(protocol.TeamIDParams{TeamID: id}); perr == nil || perr.Code != protocol.ErrConflict {
		t.Errorf("while the host is there: %v", perr)
	}

	host.Close()
	eventually(t, "both notice", func() bool {
		return bob.team(id).Status == protocol.TeamOffline && cho.team(id).Status == protocol.TeamOffline
	})
	bob.must(id, command(protocol.TeamAdd, "item-two", ""))
	cho.must(id, command(protocol.TeamDone, "done-001", "item-one"))
	if _, perr := bob.Host(protocol.TeamIDParams{TeamID: id}); perr != nil {
		t.Fatal(perr)
	}
	if got := bob.team(id); !got.Host || got.Status != protocol.TeamOpen || len(got.Pending) != 0 || len(bob.items(id)) != 2 {
		t.Errorf("the new host: %+v", got)
	}
	cho.join(bob.link(id))
	eventually(t, "what Cho did meanwhile arrives", func() bool { return bob.items(id)["item-one"].State == protocol.TeamItemDone })
	eventually(t, "the copy is level", cho.level(id, bob))
	if len(bob.find(id).store.members) != 3 {
		t.Error("Cho counts as someone new")
	}

	host.open()
	if _, perr := host.Join(protocol.TeamJoinParams{Link: bob.link(id)}); perr == nil || perr.Code != protocol.ErrInUse {
		t.Errorf("the old host gives up its list without being asked: %v", perr)
	}
	if _, perr := host.Join(protocol.TeamJoinParams{Link: bob.link(id), Force: true}); perr != nil {
		t.Fatal(perr)
	}
	eventually(t, "the old host has the new list", host.level(id, bob))
	if _, err := os.Stat(filepath.Join(host.dir, id, beforeName)); err != nil {
		t.Errorf("its own list was not kept: %v", err)
	}
	host.must(id, command(protocol.TeamNoteAdd, "note-001", "item-two"))
	bob.restart()
	eventually(t, "all come back after a restart", func() bool {
		return host.team(id).Status == protocol.TeamOpen && cho.team(id).Status == protocol.TeamOpen && len(bob.team(id).Online) == 3
	})
}

// What waits is carried out by whoever takes over, and only that.
func TestTakeOverWithWaitingChanges(t *testing.T) {
	t.Parallel()
	host, bob := startDaemon(t, "Ann"), startDaemon(t, "Bob")
	id := create(t, host)
	bob.join(host.link(id))
	for _, item := range []string{"item-one", "item-two", "item-gone"} {
		host.must(id, command(protocol.TeamAdd, item, ""))
	}
	host.must(id, command(protocol.TeamRemove, "remove-1", "item-gone"))
	eventually(t, "Bob has it", bob.level(id, host))
	host.Close()
	eventually(t, "Bob notices", func() bool { return bob.team(id).Status == protocol.TeamOffline })
	if seen, err := time.Parse(time.RFC3339, bob.team(id).HostSeenAt); err != nil || time.Since(seen) > time.Minute {
		t.Errorf("the host was seen at %q", bob.team(id).HostSeenAt)
	}
	b := bob.find(id)
	b.mu.Lock()
	next := b.meta
	next.Pending = []protocol.TeamPending{
		{Command: command(protocol.TeamDone, "done-001", "item-one"), Error: "Ann works on it"},
		{Command: command(protocol.TeamAdd, "item-gone", "")}, // its answer was lost
		{Command: command(protocol.TeamDone, "done-002", "item-two")},
	}
	if err := b.save(next); err != nil {
		t.Fatal(err)
	}
	b.mu.Unlock()
	if _, perr := bob.Host(protocol.TeamIDParams{TeamID: id}); perr != nil {
		t.Fatal(perr)
	}
	check := func(when string) {
		t.Helper()
		items, pending := bob.items(id), bob.team(id).Pending
		if len(items) != 2 || items["item-one"].State != protocol.TeamItemOpen || items["item-two"].State != protocol.TeamItemDone || len(pending) != 1 || pending[0].Error == "" {
			t.Errorf("%s: %+v, waiting %+v", when, items, pending)
		}
	}
	check("after taking over")

	// The machine went down before it was through with them.
	b.mu.Lock()
	next = b.meta
	next.Pending = append(slices.Clone(next.Pending), protocol.TeamPending{Command: command(protocol.TeamNoteAdd, "note-001", "item-one")})
	if err := b.save(next); err != nil {
		t.Fatal(err)
	}
	b.mu.Unlock()
	bob.restart()
	check("after a restart")
	if len(bob.items(id)["item-one"].Notes) != 1 {
		t.Error("what still waited is lost")
	}
}

func TestDoneOnlyOnce(t *testing.T) {
	t.Parallel()
	host := startDaemon(t, "Ann")
	id := create(t, host)
	host.must(id, command(protocol.TeamAdd, "item-one", ""))
	host.must(id, command(protocol.TeamDone, "done-001", "item-one"))
	host.must(id, command(protocol.TeamReopen, "reopen-1", "item-one"))
	host.must(id, command(protocol.TeamDone, "done-001", "item-one")) // once more, late
	if got := host.items(id)["item-one"].State; got != protocol.TeamItemOpen {
		t.Errorf("it is %s though someone opened it again", got)
	}
}

// One that asks for nonsense, and fast, does not keep the host's app busy.
func TestRefusedQuietly(t *testing.T) {
	t.Parallel()
	host, bob := startDaemon(t, "Ann"), startDaemon(t, "Bob")
	id := create(t, host)
	bob.join(host.link(id))
	eventually(t, "Bob is in", func() bool { return len(host.team(id).Online) == 2 })
	time.Sleep(50 * time.Millisecond)
	var events atomic.Int64
	defer host.Subscribe(func(string, any) { events.Add(1) })()
	for i := range 20 {
		if _, perr := bob.do(id, command(protocol.TeamNoteAdd, fmt.Sprintf("note-%04d", i), "no-such-item")); perr == nil {
			t.Fatal("a note for nothing")
		}
	}
	if n := events.Load(); n != 0 {
		t.Errorf("%d events for nothing", n)
	}

	g := &guest{}
	began := time.Now()
	for range burst {
		g.pace(t.Context())
	}
	if took := time.Since(began); took > interval {
		t.Errorf("what waited is held up for %v", took)
	}
	for range 3 {
		g.pace(t.Context())
	}
	if took := time.Since(began); took < 2*interval {
		t.Errorf("three more took only %v", took)
	}
}

// A disk that fails while a team moves to a new host leaves it with the old.
func TestMoveFails(t *testing.T) {
	t.Parallel()
	host, bob := startDaemon(t, "Ann"), startDaemon(t, "Bob")
	id := create(t, host)
	bob.join(host.link(id))
	blocked := filepath.Join(bob.dir, id, metaName+".tmp")
	// The file is there for a moment while Bob still saves something himself.
	eventually(t, "the disk is in the way", func() bool { return os.MkdirAll(filepath.Join(blocked, "x"), 0o700) == nil })
	if _, perr := bob.Join(protocol.TeamJoinParams{Link: host.link(id)}); perr == nil || perr.Code != protocol.ErrIO {
		t.Fatalf("the disk did not fail: %v", perr)
	}
	if err := os.RemoveAll(blocked); err != nil {
		t.Fatal(err)
	}
	host.must(id, command(protocol.TeamAdd, "item-one", ""))
	eventually(t, "Bob still follows", func() bool { return bob.items(id)["item-one"].ID != "" })
}

func TestPortClosesWithTheLastList(t *testing.T) {
	t.Parallel()
	host := startDaemon(t, "Ann")
	id, other := create(t, host), create(t, host)
	inv, _ := parseLink(host.link(id))
	address := strings.TrimPrefix(inv.Routes[0], "tcp://")
	open := func() bool {
		c, err := net.Dial("tcp", address)
		if err == nil {
			c.Close()
		}
		return err == nil
	}
	for _, team := range []string{id, other} {
		if !open() {
			t.Error("the port closed with a list still there")
		}
		if perr := host.Leave(protocol.TeamIDParams{TeamID: team}); perr != nil {
			t.Fatal(perr)
		}
	}
	if open() {
		t.Error("the port is open for nothing")
	}
	bob := startDaemon(t, "Bob")
	bob.join(host.link(create(t, host)))
}

type caller struct {
	net.Conn
	from string
}

func (c caller) RemoteAddr() net.Addr { a, _ := net.ResolveTCPAddr("tcp", c.from+":1"); return a }

func TestSilentStrangersLeaveRoom(t *testing.T) {
	m := &Manager{strangers: make(map[string]int)}
	in := 0
	for range maxStrangers {
		if m.greet(caller{from: "10.0.0.1"}) {
			in++
		}
	}
	if in != maxFromOne || !m.greet(caller{from: "10.0.0.2"}) {
		t.Errorf("%d from one address, and nobody else", in)
	}
	for range in {
		m.met(caller{from: "10.0.0.1"})
	}
	if len(m.strangers) != 1 {
		t.Errorf("still counted: %v", m.strangers)
	}
}

func TestMembership(t *testing.T) {
	t.Parallel()
	host, bob, eve := startDaemon(t, "Ann"), startDaemon(t, "Bob"), startDaemon(t, "Eve")
	id := create(t, host)
	link := host.link(id)
	bob.join(link)
	host.must(id, command(protocol.TeamAdd, "item-one", ""))
	bob.must(id, command(protocol.TeamClaim, "claim-01", "item-one"))

	fails := func(what, link string, code protocol.ErrorCode) {
		t.Helper()
		if _, perr := eve.Join(protocol.TeamJoinParams{Link: link}); perr == nil || perr.Code != code {
			t.Errorf("%s: %v", what, perr)
		}
		if len(eve.List(protocol.TeamListParams{}).Teams) != 0 {
			t.Errorf("%s: something is left of it", what)
		}
	}
	inv, _ := parseLink(link)
	guess := inv
	guess.Secret = newSecret()
	fails("a guessed secret", guess.link(), protocol.ErrUnauthorized)
	pretend := inv
	pretend.Host = strings.Repeat("A", 43)
	fails("a host with another key", pretend.link(), protocol.ErrUnavailable)
	fails("nonsense", "https://example.com", protocol.ErrInvalidRequest)
	evil := inv
	evil.Team = "../../../evil"
	fails("a path for an id", evil.link(), protocol.ErrInvalidRequest)

	if perr := bob.RemoveMember(protocol.TeamMemberParams{TeamID: id, MemberID: host.me()}); perr == nil || perr.Code != protocol.ErrPermissionDenied {
		t.Errorf("a member removes the host: %v", perr)
	}
	if perr := host.RemoveMember(protocol.TeamMemberParams{TeamID: id, MemberID: bob.me()}); perr != nil {
		t.Fatal(perr)
	}
	eventually(t, "Bob is out", func() bool { return bob.team(id).Status == protocol.TeamRemoved })
	if host.items(id)["item-one"].State != protocol.TeamItemOpen {
		t.Error("nobody else can take what Bob worked on")
	}
	fails("the link of before", link, protocol.ErrUnauthorized)
	eve.join(host.link(id))
	if perr := eve.Leave(protocol.TeamIDParams{TeamID: id}); perr != nil {
		t.Fatal(perr)
	}
	if _, err := os.Stat(filepath.Join(eve.dir, id)); !os.IsNotExist(err) {
		t.Errorf("the files are still there: %v", err)
	}
	eventually(t, "the host knows that Eve left", func() bool { return len(host.team(id).Online) == 1 && host.find(id).store.members[eve.me()] == nil })
}

// Whatever connects must not cost the host anything, or bring it down.
func TestStrangers(t *testing.T) {
	t.Parallel()
	host := startDaemon(t, "Ann")
	id := create(t, host)
	inv, _ := parseLink(host.link(id))
	address := strings.TrimPrefix(inv.Routes[0], "tcp://")
	for range 3 * maxStrangers {
		c, err := net.Dial("tcp", address)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		_, _ = c.Write([]byte("GET / HTTP/1.1\r\n\r\n"))
	}
	bob := startDaemon(t, "Bob")
	eventually(t, "Bob gets in", func() bool {
		_, perr := bob.Join(protocol.TeamJoinParams{Link: inv.link()})
		return perr == nil
	})
	conn, err := bob.self().dial(t.Context(), inv.Host, inv.Routes)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	l := newLink(conn)
	if _, err := conn.Write([]byte{0xff, 0xff, 0xff, 0xff}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.read(maxFrame, waitLimit); err == nil {
		t.Error("a frame of 4 GB is waited for")
	}
}

// What the host needs with everything at its limit: all members connected, and
// a full list.
func TestHostStaysLight(t *testing.T) {
	host := startDaemon(t, "Host")
	id := create(t, host)
	for i := 0; ; i++ {
		c := command(protocol.TeamAdd, fmt.Sprintf("item-%06d", i), "")
		c.Body = strings.Repeat("x", maxBody/2)
		if _, perr := host.do(id, c); perr != nil {
			break
		}
	}
	link := host.link(id)
	heap := func() uint64 {
		runtime.GC()
		runtime.GC()
		var s runtime.MemStats
		runtime.ReadMemStats(&s)
		return s.HeapInuse + s.StackInuse
	}
	host.must(id, command(protocol.TeamRemove, "remove-1", "item-000000"))
	inv, _ := parseLink(link)
	before, routines := heap(), runtime.NumGoroutine()

	// Members that take the list and then do not read any more.
	var links []*wire
	for i := range maxMembers - 1 {
		key, err := createIdentity(filepath.Join(t.TempDir(), identityName), 0)
		if err != nil {
			t.Fatal(err)
		}
		conn, err := key.dial(t.Context(), inv.Host, inv.Routes)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		l := newLink(conn)
		if err := l.write(frame{said: said{Hello: &hello{Version: wireVersion, Team: id, Name: fmt.Sprint("m", i), Secret: inv.Secret}}}); err != nil {
			t.Fatal(err)
		}
		for {
			f, err := l.read(maxFrame, waitLimit)
			if err != nil || f.Refused != nil {
				t.Fatalf("member %d: %v %v", i, err, f.Refused)
			}
			if f.Delta != nil {
				break
			}
		}
		links = append(links, l)
	}
	for i := range 2000 {
		kind := []protocol.TeamCommandKind{protocol.TeamClaim, protocol.TeamRelease}[i%2]
		host.must(id, command(kind, fmt.Sprintf("change-%d", i), "item-000001"))
	}
	eventually(t, "it settles", func() bool { return len(host.team(id).Online) == maxMembers })
	used := heap()
	grown := max(int64(used)-int64(before), 0)
	t.Logf("a list of %d bytes; %d members add %d KiB and %d goroutines (both ends)", host.team(id).Size, len(links), grown>>10, runtime.NumGoroutine()-routines)
	if grown > 16<<20 {
		t.Errorf("%d connected members take %d MiB", len(links), grown>>20)
	}
	if disk := diskUse(t, filepath.Join(host.dir, id)); disk > 2<<20 {
		t.Errorf("%d bytes on disk", disk)
	}
}

type wire = link

func TestNothingWithoutTeams(t *testing.T) {
	t.Parallel()
	d := startDaemon(t, "Ann")
	entries, err := os.ReadDir(d.dir)
	if err != nil || len(entries) != 0 || d.ln != nil || d.Busy() {
		t.Errorf("files %v, listening %v, busy %v", entries, d.ln != nil, d.Busy())
	}
	id := create(t, d)
	if !d.Busy() {
		t.Error("a daemon with an open invitation may leave")
	}
	if perr := d.Leave(protocol.TeamIDParams{TeamID: id}); perr != nil || d.Busy() {
		t.Errorf("after the team has ended: %v, busy %v", perr, d.Busy())
	}
}

// The way it is outside tests: over the machine's own network address.
func TestOverTheNetwork(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the firewall asks whoever sits there")
	}
	t.Parallel()
	open := func(name string, share ...string) *daemon {
		d := &daemon{t: t, dir: t.TempDir(), name: name}
		m, err := Open(Options{Dir: d.dir, Projects: noProjects{}, Share: share})
		if err != nil {
			t.Fatal(err)
		}
		d.Manager = m
		t.Cleanup(m.Close)
		return d
	}
	host, bob := open("Ann", "all"), open("Bob")
	res, perr := host.Create(protocol.TeamCreateParams{Name: "Worky"})
	if perr != nil {
		t.Fatal(perr)
	}
	id := res.Team.ID
	inv, _ := parseLink(host.link(id))
	if len(inv.Routes) == 0 {
		t.Skip("this machine has no private address")
	}
	for _, route := range inv.Routes {
		if strings.Contains(route, "127.0.0.1") {
			t.Errorf("the link leads to the reader's own machine: %v", inv.Routes)
		}
	}
	t.Log(len(inv.Routes), "ways to the host")
	bob.join(inv.link())
	bob.must(id, command(protocol.TeamAdd, "item-one", ""))
	if len(host.items(id)) != 1 {
		t.Error("the host does not have it")
	}
	if closed := open("Cho", "no-such-interface"); true {
		if _, perr := closed.Create(protocol.TeamCreateParams{Name: "Closed"}); perr != nil {
			t.Fatal(perr)
		}
		if routes := closed.routes(); len(routes) != 0 {
			t.Errorf("it is served on %v", routes)
		}
	}
}

func TestDamagedHost(t *testing.T) {
	t.Parallel()
	host, bob := startDaemon(t, "Ann"), startDaemon(t, "Bob")
	id := create(t, host)
	bob.join(host.link(id))
	bob.must(id, command(protocol.TeamAdd, "item-one", ""))
	host.Close()
	if err := os.WriteFile(filepath.Join(host.dir, id, snapshotName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	host.open()
	if got := host.team(id).Status; got != protocol.TeamDamaged {
		t.Errorf("status %q", got)
	}
	bob.List(protocol.TeamListParams{Check: true})
	eventually(t, "Bob is told", func() bool { return bob.team(id).Status == protocol.TeamOffline })
	if len(bob.items(id)) != 1 {
		t.Fatal("the damage has reached Bob's copy")
	}
	if _, perr := bob.Host(protocol.TeamIDParams{TeamID: id}); perr != nil {
		t.Fatal(perr)
	}
	if _, perr := host.Join(protocol.TeamJoinParams{Link: bob.link(id), Force: true}); perr != nil {
		t.Fatal(perr)
	}
	eventually(t, "the list is back", func() bool { return len(host.items(id)) == 1 })
}
