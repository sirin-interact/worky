// Package share has the daemon listen on the network interfaces of its machine,
// or on those its user picked, such as Tailscale's. Loopback is not its concern.
package share

import (
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
)

// Tailscale is the id of Tailscale's interface. Its name differs from system
// to system, and on macOS from one start to the next.
const Tailscale = "tailscale"

// How often the interfaces are looked at again. A VPN comes and goes while
// the daemon runs, and can come up after it. Tests lower it.
var checkEvery = 5 * time.Second

var (
	tailscaleRange = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
	// Addresses VPNs use besides the private ones, Tailscale among them.
	// They are not routed on the internet.
	sharedRange = netip.MustParsePrefix("100.64.0.0/10")
)

// iface is a network interface other machines could reach the daemon over.
type iface struct {
	name      string
	tailscale bool
	direct    bool // it leads to one other end, as a tunnel does
	addrs     []netip.Addr
}

// tunnel is how macOS names the interfaces of VPNs, with a number that says
// which one came up first.
const tunnel = "utun"

// id is what a user's choice is kept by.
func (i iface) id() string {
	if i.tailscale {
		return Tailscale
	}
	if strings.HasPrefix(i.name, tunnel) && len(i.addrs) > 0 {
		// The same name can be another VPN tomorrow.
		return tunnel + " " + i.addrs[0].String()
	}
	return i.name
}

// newIface sorts out an interface's addresses. A public address is not listened
// on: anyone could knock there.
func newIface(name string, direct bool, addrs []netip.Addr) iface {
	i := iface{name: name, direct: direct, tailscale: strings.HasPrefix(strings.ToLower(name), Tailscale)}
	if direct && strings.HasPrefix(name, tunnel) {
		// Told by its address only where the name does not say. On an
		// ordinary network anyone could hand out such an address.
		i.tailscale = slices.ContainsFunc(addrs, tailscaleRange.Contains)
	}
	for _, addr := range addrs {
		if sharedRange.Contains(addr) || tailscaleRange.Contains(addr) || (addr.IsPrivate() && !i.tailscale) {
			i.addrs = append(i.addrs, addr)
		}
	}
	return i
}

// interfaces returns the machine's interfaces that are up and have an address
// to share.
func interfaces() ([]iface, error) {
	all, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []iface
	for _, one := range all {
		if one.Flags&net.FlagUp == 0 || one.Flags&net.FlagLoopback != 0 {
			continue
		}
		found, err := one.Addrs()
		if err != nil {
			continue // it went away just now
		}
		var addrs []netip.Addr
		for _, a := range found {
			if ipnet, ok := a.(*net.IPNet); ok {
				if addr, ok := netip.AddrFromSlice(ipnet.IP); ok {
					addrs = append(addrs, addr.Unmap())
				}
			}
		}
		if i := newIface(one.Name, one.Flags&net.FlagPointToPoint != 0, addrs); len(i.addrs) > 0 {
			out = append(out, i)
		}
	}
	return out, nil
}

// Options configures a Sharer.
type Options struct {
	// Pick has the interfaces to share, by their ids or names.
	Pick []string
	// All shares every interface with a private address, without a choice.
	All bool
	// Addr is what the daemon listens on already. The port is used on the
	// other interfaces too.
	Addr netip.AddrPort
}

// Sharer keeps the daemon listening on the interfaces its user picked.
type Sharer struct {
	Options
	list  func() ([]iface, error)
	serve func(net.Listener) error

	mu     sync.Mutex
	open   map[netip.Addr]*listener
	failed map[netip.Addr]string
	absent []string // picked, and not there at the last look
	found  []iface  // at the last look
	closed bool
	stop   chan struct{}
}

// New returns a Sharer. Nothing is shared before Start.
func New(o Options) *Sharer {
	return &Sharer{
		Options: o,
		list:    interfaces,
		open:    make(map[netip.Addr]*listener),
		failed:  make(map[netip.Addr]string),
		stop:    make(chan struct{}),
	}
}

// Start begins to share. serve answers the connections of a listener until
// that is closed.
func (s *Sharer) Start(serve func(net.Listener) error) {
	s.mu.Lock()
	s.serve = serve
	s.apply()
	s.mu.Unlock()
	go s.checkLoop(checkEvery)
}

// Close ends the sharing, and the connections that came in through it.
func (s *Sharer) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	close(s.stop)
	for _, l := range s.open {
		l.shut()
	}
}

func (s *Sharer) checkLoop(every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-ticker.C:
		}
		s.mu.Lock()
		s.apply()
		s.mu.Unlock()
	}
}

// picked reports whether an interface is to be shared. On a command line it
// may go by its name.
func (s *Sharer) picked(i iface) bool {
	return s.All || slices.ContainsFunc(s.Pick, func(id string) bool { return i.goesBy(id) })
}

func (i iface) goesBy(id string) bool { return id == i.id() || strings.EqualFold(id, i.name) }

// apply listens on the addresses the picked interfaces have now, and on no
// others. The caller holds s.mu.
func (s *Sharer) apply() {
	if s.closed || s.serve == nil {
		return
	}
	found, err := s.list()
	if err != nil {
		slog.Warn("reading the network interfaces", "err", err)
		return
	}
	absent := slices.DeleteFunc(slices.Clone(s.Pick), func(id string) bool {
		return s.All || slices.ContainsFunc(found, func(i iface) bool { return i.goesBy(id) })
	})
	if len(absent) > 0 && !slices.Equal(absent, s.absent) {
		slog.Warn("interfaces to share are not there", "interfaces", absent)
	}
	s.absent, s.found = absent, found
	want := make(map[netip.Addr]bool)
	for _, i := range found {
		if s.picked(i) {
			for _, addr := range i.addrs {
				want[addr] = addr != s.Addr.Addr()
			}
		}
	}

	for addr, l := range s.open {
		if !want[addr] {
			l.shut()
			delete(s.open, addr)
			slog.Info("no longer shared", "addr", addr)
		}
	}
	for addr := range s.failed {
		if !want[addr] {
			delete(s.failed, addr)
		}
	}
	for addr, listen := range want {
		if !listen || s.open[addr] != nil {
			continue
		}
		ln, err := net.Listen("tcp", netip.AddrPortFrom(addr, s.Addr.Port()).String())
		if err != nil {
			// Tried again at the next look, and logged once.
			if s.failed[addr] != err.Error() {
				slog.Warn("sharing", "addr", addr, "err", err)
			}
			s.failed[addr] = err.Error()
			continue
		}
		delete(s.failed, addr)
		l := &listener{Listener: ln, conns: make(map[*conn]struct{})}
		s.open[addr] = l
		slog.Info("shared", "addr", ln.Addr().String())
		go func() {
			_ = s.serve(l)
			// When it ended by itself, the next look opens another one.
			_ = l.Listener.Close()
			s.mu.Lock()
			if s.open[addr] == l {
				delete(s.open, addr)
			}
			s.mu.Unlock()
		}()
	}
}

// Interface is one the daemon can be reached over.
type Interface struct {
	Name      string
	Tailscale bool
	// VPN is true for Tailscale's and for what looks like another one's.
	VPN   bool
	Addrs []netip.Addr
}

// Shared returns the interfaces the daemon listens on now, with the addresses
// at which it does.
func (s *Sharer) Shared() []Interface {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Interface
	for _, i := range s.found {
		open := slices.DeleteFunc(slices.Clone(i.addrs), func(addr netip.Addr) bool { return s.open[addr] == nil })
		if len(open) > 0 {
			vpn := i.tailscale || i.direct || slices.ContainsFunc(open, sharedRange.Contains)
			out = append(out, Interface{Name: i.name, Tailscale: i.tailscale, VPN: vpn, Addrs: open})
		}
	}
	return out
}

// listener remembers its connections, so that they end with it. The server
// lets go of the ones that became WebSockets.
type listener struct {
	net.Listener

	mu    sync.Mutex
	conns map[*conn]struct{} // nil once the listener was shut
}

type conn struct {
	net.Conn
	l *listener
}

func (l *listener) Accept() (net.Conn, error) {
	accepted, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	c := &conn{Conn: accepted, l: l}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.conns == nil {
		_ = accepted.Close()
		return nil, net.ErrClosed
	}
	l.conns[c] = struct{}{}
	return c, nil
}

func (c *conn) Close() error {
	c.l.mu.Lock()
	if c.l.conns != nil { // it is being read otherwise
		delete(c.l.conns, c)
	}
	c.l.mu.Unlock()
	return c.Conn.Close()
}

// shut closes the listener, and its connections.
func (l *listener) shut() {
	_ = l.Listener.Close()
	l.mu.Lock()
	conns := l.conns
	l.conns = nil
	l.mu.Unlock()
	for c := range conns {
		_ = c.Conn.Close()
	}
}
