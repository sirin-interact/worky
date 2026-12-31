package peer

import (
	"cmp"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/guard"
	"github.com/sirin-interact/worky/daemon/internal/share"
	"github.com/sirin-interact/worky/daemon/internal/statefile"
)

const (
	defaultPort = 7434

	// Connections that have not said yet who they are.
	maxStrangers = 16
	// So many of them from one address, for others to get in as well.
	maxFromOne = 6
	// So many of them through relays, where they can come from anywhere.
	maxRelayed = 8
	// The most that is read from someone who is not known yet.
	maxGreeting = 4 << 10
	// How long each step may take until someone is known.
	greeting = 10 * time.Second
)

// Kind is what a connection is for. The first message on it is an object with
// one field, and the kind is its name. A daemon that does not know the kind
// closes the connection.
type Kind string

const (
	// Teams is for the members of a team. It is called hello because there was
	// no other kind once.
	Teams Kind = "hello"
	// Devices is for the other devices of this daemon's user.
	Devices Kind = "device"
)

// Guest is a connection whose other end has proved which key it has, and not
// that it may come in.
type Guest struct {
	*Link
	// ID is the fingerprint of the key.
	ID string
	// Hello is what it said first.
	Hello json.RawMessage
	// Welcome says that it may come in. Until then it counts as a stranger, of
	// whom there is room for a few.
	Welcome func()
}

// Options configures a Port.
type Options struct {
	// File has this daemon's key. It is made when it is first needed.
	File string
	// Share has the network interfaces the port is open on, or "all" for every
	// one with a private address. Without any it is this machine only.
	Share []string
	// Relays has the names of the relays through which others reach this
	// daemon when they are in no network with it.
	Relays []string
	// RelayFile keeps whether the user wants them. Without a file they are used,
	// and stay so.
	RelayFile string
}

// Port is where other daemons reach this one. It is not the port the app uses.
// It is open only while something here needs it, and takes nobody without a
// key. All kinds of connections come in through it.
type Port struct {
	Options
	ctx    context.Context
	cancel context.CancelFunc
	work   sync.WaitGroup
	id     atomic.Pointer[Identity]
	idMu   sync.Mutex // held while the identity is made or changed

	mu        sync.Mutex
	closed    bool
	serve     map[Kind]func(*Guest)
	strangers map[string]int // by address
	// direct ends for those who came in directly when they have to come again,
	// and far for those who came through a relay.
	direct, far stay

	netMu  sync.Mutex
	users  map[Kind]bool // who needs the port to be open
	ln     net.Listener
	sharer *share.Sharer
	alone  bool     // without the relays
	relays []*relay // while the port is open
	told   func()   // hears when it begins or ceases to wait at a relay
}

// stay is how long those who came in may be there.
type stay struct {
	context.Context
	end context.CancelFunc
}

func (p *Port) stay() stay {
	ctx, end := context.WithCancel(p.ctx)
	return stay{ctx, end}
}

// New returns a Port with the identity in the options' file. It is closed.
func New(o Options) (*Port, error) {
	if err := CheckRelays(o.Relays); err != nil {
		return nil, err
	}
	id, err := LoadIdentity(o.File)
	if err != nil {
		return nil, err
	}
	p := &Port{Options: o, serve: make(map[Kind]func(*Guest)), strangers: make(map[string]int), users: make(map[Kind]bool), alone: savedAlone(o.RelayFile)}
	p.ctx, p.cancel = context.WithCancel(context.Background())
	p.direct, p.far = p.stay(), p.stay()
	if p.alone {
		p.far.end()
	}
	if id != nil {
		p.id.Store(id)
	}
	return p, nil
}

// Serve says who takes the connections of a kind. fn returns when it is done
// with one, which is then closed.
func (p *Port) Serve(kind Kind, fn func(*Guest)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.serve[kind] = fn
}

// Close ends the listening and every connection, and waits for them.
func (p *Port) Close() {
	p.cancel()
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	p.netMu.Lock()
	p.shut()
	p.netMu.Unlock()
	p.work.Wait()
}

// Self returns this daemon's identity, or nil when it has not needed one.
func (p *Port) Self() *Identity { return p.id.Load() }

// ID returns the fingerprint of this daemon's key, or "" without one.
func (p *Port) ID() string {
	if id := p.Self(); id != nil {
		return id.ID
	}
	return ""
}

// Identify makes this daemon's key when there is none.
func (p *Port) Identify() error {
	p.idMu.Lock()
	defer p.idMu.Unlock()
	if p.Self() != nil {
		return nil
	}
	id, err := CreateIdentity(p.File)
	if err != nil {
		return err
	}
	p.id.Store(id)
	return nil
}

// Open has the port open for one kind of connections until Rest.
func (p *Port) Open(kind Kind) error {
	if err := p.Identify(); err != nil {
		return err
	}
	p.netMu.Lock()
	defer p.netMu.Unlock()
	if err := p.listen(); err != nil {
		return err
	}
	p.users[kind] = true
	return nil
}

// Rest says that one kind does not need the port any more. It closes when no
// other does.
func (p *Port) Rest(kind Kind) {
	p.netMu.Lock()
	defer p.netMu.Unlock()
	delete(p.users, kind)
	if len(p.users) == 0 {
		p.shut()
	}
}

// Listening reports whether the port is open.
func (p *Port) Listening() bool {
	p.netMu.Lock()
	defer p.netMu.Unlock()
	return p.ln != nil
}

// shut closes the port. The caller holds netMu.
func (p *Port) shut() {
	if p.sharer != nil {
		p.sharer.Close()
	}
	if p.ln != nil {
		p.ln.Close()
	}
	p.sharer, p.ln = nil, nil
	p.wait()
}

// listen opens the port. The caller holds netMu.
func (p *Port) listen() error {
	if p.ln != nil {
		return nil
	}
	if p.ctx.Err() != nil {
		return net.ErrClosed
	}
	id := p.Self()
	port := id.port
	if port == 0 && len(p.Share) > 0 {
		port = defaultPort
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		slog.Warn("the port for other daemons is taken; they do not find this one by themselves", "port", port, "err", err)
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
		// Links and the other daemons count on it from now on.
		if err := p.keepPort(addr.Port()); err != nil {
			ln.Close()
			return err
		}
	}
	if len(p.Share) > 0 {
		p.sharer = share.New(share.Options{All: slices.Contains(p.Share, "all"), Pick: p.Share, Addr: addr})
		p.sharer.Start(p.accept)
	}
	p.ln = ln
	p.start(func() { _ = p.accept(ln) })
	p.wait()
	slog.Info("open to other daemons", "port", addr.Port())
	return nil
}

func (p *Port) keepPort(port uint16) error {
	p.idMu.Lock()
	defer p.idMu.Unlock()
	var saved storedIdentity
	if err := statefile.Read(p.File, &saved); err != nil {
		return err
	}
	saved.Port = port
	if err := statefile.Write(p.File, saved); err != nil {
		return err
	}
	next := *p.Self()
	next.port = port
	p.id.Store(&next)
	return nil
}

// Routes returns the ways others can reach this daemon, the likeliest first:
// a VPN works from anywhere, a network only for who is in it, and a network of
// containers for nobody else. The relays come last, as they are a detour.
func (p *Port) Routes() []string {
	p.netMu.Lock()
	ln, sharer, relays := p.ln, p.sharer, nearest(p.relays)
	p.netMu.Unlock()
	routes := []string{}
	switch {
	case ln == nil:
		return routes
	case sharer == nil:
		routes = append(routes, "tcp://"+ln.Addr().String())
	default:
		routes = arrange(sharer.Shared(), outbound(), sharer.Addr.Port())
	}
	return append(routes[:min(len(routes), maxRoutes-len(relays))], relays...)
}

// arrange puts the addresses of interfaces in the order of Routes. Each
// interface comes with one address first, as there may be room for a few only.
func arrange(shared []share.Interface, out netip.Addr, port uint16) []string {
	rank := func(i share.Interface) int {
		switch {
		case inner(i.Name):
			return 4
		case i.Tailscale:
			return 0
		case i.VPN:
			return 1
		case slices.Contains(i.Addrs, out):
			return 2
		}
		return 3
	}
	shared = slices.Clone(shared)
	slices.SortStableFunc(shared, func(a, b share.Interface) int { return cmp.Compare(rank(a), rank(b)) })
	var first, more []string
	for _, i := range shared {
		addrs := slices.Clone(i.Addrs)
		slices.SortStableFunc(addrs, func(a, b netip.Addr) int { return cmp.Compare(a.BitLen(), b.BitLen()) })
		for n, addr := range addrs {
			route := "tcp://" + netip.AddrPortFrom(addr, port).String()
			if n == 0 {
				first = append(first, route)
			} else {
				more = append(more, route)
			}
		}
	}
	routes := append(first, more...)
	return routes[:min(len(routes), maxRoutes)]
}

// outbound returns the address this machine uses for the internet, which is
// the one of the network it is really in. Nothing is sent for that.
func outbound() netip.Addr {
	c, err := net.Dial("udp4", "192.0.2.1:9")
	if err != nil {
		return netip.Addr{}
	}
	defer c.Close()
	addr, _ := netip.ParseAddrPort(c.LocalAddr().String())
	return addr.Addr()
}

// inner reports whether an interface connects containers and machines within
// this one.
func inner(name string) bool {
	return slices.ContainsFunc([]string{"br-", "docker", "veth", "virbr", "vEthernet", "vmnet", "vboxnet", "VMware", "VirtualBox", "podman"},
		func(prefix string) bool { return strings.HasPrefix(name, prefix) })
}

// start runs fn beside everything else, unless the Port is being closed.
func (p *Port) start(fn func()) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		p.work.Go(fn)
	}
	return !p.closed
}

// accept takes connections until the listener is closed.
func (p *Port) accept(ln net.Listener) error {
	for {
		raw, err := ln.Accept()
		if err != nil {
			if ne, ok := errors.AsType[net.Error](err); ok && ne.Timeout() {
				continue
			}
			return err
		}
		p.take(raw)
	}
}

// take has a new connection served, when there is room for a stranger. It
// closes one that is not.
func (p *Port) take(raw net.Conn) bool {
	if !p.greet(raw) {
		raw.Close()
		return false
	}
	if !p.start(func() {
		guard.Do("a connection of another daemon", func() { p.receive(raw) })
	}) {
		p.met(raw)
		raw.Close()
		return false
	}
	return true
}

func addressOf(c net.Conn) string {
	host, _, _ := net.SplitHostPort(c.RemoteAddr().String())
	return host
}

// greet counts someone who has not said yet who they are, unless there are too
// many of them.
func (p *Port) greet(c net.Conn) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	from, all, far := addressOf(c), 0, 0
	for who, n := range p.strangers {
		if all += n; relayed(who) {
			far += n
		}
	}
	if p.closed || relayed(from) && far >= maxRelayed || all >= maxStrangers || p.strangers[from] >= maxFromOne {
		return false
	}
	p.strangers[from]++
	return true
}

func (p *Port) met(c net.Conn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	from := addressOf(c)
	if p.strangers[from]--; p.strangers[from] <= 0 {
		delete(p.strangers, from)
	}
}

// receive finds out who has connected and what for, and hands them on.
func (p *Port) receive(raw net.Conn) {
	known := sync.OnceFunc(func() { p.met(raw) })
	defer known()
	defer raw.Close()
	p.mu.Lock()
	stay := p.direct
	if _, ok := raw.(overRelay); ok {
		stay = p.far
	}
	p.mu.Unlock()
	defer context.AfterFunc(stay, func() { raw.Close() })()

	conn := tls.Server(raw, p.Self().config(""))
	_ = raw.SetDeadline(time.Now().Add(greeting))
	if conn.HandshakeContext(p.ctx) != nil {
		return
	}
	_ = raw.SetDeadline(time.Time{})
	g := &Guest{Link: newLink(conn), ID: other(conn), Welcome: known}
	var first map[Kind]json.RawMessage
	if err := g.ReadFrame(&first, maxGreeting, greeting); err != nil || g.ID == "" {
		return
	}
	serve := p.pick(first, g)
	if serve == nil {
		return
	}
	serve(g)
}

// pick returns who takes a connection by its first message. One that asks for
// two things at once gets neither.
func (p *Port) pick(first map[Kind]json.RawMessage, g *Guest) (serve func(*Guest)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for kind, fn := range p.serve {
		hello, ok := first[kind]
		if !ok {
			continue
		}
		if serve != nil {
			return nil
		}
		g.Hello, serve = hello, fn
	}
	return serve
}
