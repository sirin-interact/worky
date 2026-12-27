// Package share lets other machines reach the daemon over the network
// interfaces its user picked, such as Tailscale's. What the daemon listens on
// by itself, which is loopback, is not its concern.
package share

import (
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/statefile"
)

// Tailscale is the id of Tailscale's interface. Its name differs from system
// to system, and on macOS from one start to the next.
const Tailscale = "tailscale"

// How long connections go on after their interface is no longer shared. The
// client that asked for that may be one of them, and gets its answer first.
const lastWords = time.Second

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

// newIface sorts out an interface's addresses. The connection is not
// encrypted, so a public address is not listened on. direct says that the
// interface leads to one other end, as a tunnel does.
func newIface(name string, direct bool, addrs []netip.Addr) iface {
	i := iface{name: name, tailscale: strings.HasPrefix(strings.ToLower(name), Tailscale)}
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
	// File keeps the user's choice. Without one it lasts as long as the
	// Sharer does.
	File string
	// Pick is what is shared when there is no File.
	Pick []string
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
	ids    []string
	open   map[netip.Addr]*listener
	failed map[netip.Addr]string
	absent []string // picked, and not there at the last look
	closed bool
	stop   chan struct{}
}

type stored struct {
	Interfaces []string `json:"interfaces"`
}

// New returns a Sharer with the choice in o.File, or else o.Pick. Nothing is
// shared before Start.
func New(o Options) (*Sharer, error) {
	s := &Sharer{
		Options: o,
		list:    interfaces,
		ids:     o.Pick,
		open:    make(map[netip.Addr]*listener),
		failed:  make(map[netip.Addr]string),
		stop:    make(chan struct{}),
	}
	if o.File != "" {
		var saved stored
		if err := statefile.Read(o.File, &saved); errors.Is(err, statefile.ErrBroken) {
			// Sharing nothing is the safe way to go on.
			slog.Error("the network settings cannot be read, so nothing is shared", "err", err)
		} else if err != nil {
			return nil, err
		}
		s.ids = saved.Interfaces
	}
	return s, nil
}

// Start begins to share. serve answers the connections of a listener until
// that is closed.
func (s *Sharer) Start(serve func(net.Listener) error) {
	s.mu.Lock()
	s.serve = serve
	s.apply(0)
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
		l.shut(0)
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
		if len(s.ids) > 0 || len(s.open) > 0 {
			s.apply(0)
		}
		s.mu.Unlock()
	}
}

// picked reports whether an interface is to be shared. On a command line it
// may go by its name. The caller holds s.mu.
func (s *Sharer) picked(i iface) bool {
	return slices.ContainsFunc(s.ids, func(id string) bool { return i.goesBy(id) })
}

func (i iface) goesBy(id string) bool { return id == i.id() || strings.EqualFold(id, i.name) }

// fixed reports whether the daemon was started to listen on an interface, so
// that sharing it changes nothing.
func (s *Sharer) fixed(i iface) bool {
	return s.Addr.Addr().IsUnspecified() || slices.Contains(i.addrs, s.Addr.Addr())
}

// apply listens on the addresses the picked interfaces have now, and on no
// others. Connections over an interface that is no longer shared go on for
// grace. The caller holds s.mu.
func (s *Sharer) apply(grace time.Duration) {
	// A daemon that listens everywhere has nothing to add.
	if s.closed || s.serve == nil || s.Addr.Addr().IsUnspecified() {
		return
	}
	var found []iface
	if len(s.ids) > 0 { // nothing may keep the sharing from ending
		var err error
		if found, err = s.list(); err != nil {
			slog.Warn("reading the network interfaces", "err", err)
			return
		}
	}
	absent := slices.DeleteFunc(slices.Clone(s.ids), func(id string) bool {
		return slices.ContainsFunc(found, func(i iface) bool { return i.goesBy(id) })
	})
	if len(absent) > 0 && !slices.Equal(absent, s.absent) {
		slog.Warn("interfaces to share are not there", "interfaces", absent)
	}
	s.absent = absent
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
			l.shut(grace)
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

// Status returns the interfaces that can be shared, and those that are.
func (s *Sharer) Status() (protocol.NetworkResult, *protocol.Error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status()
}

func (s *Sharer) status() (protocol.NetworkResult, *protocol.Error) {
	res := protocol.NetworkResult{Port: int(s.Addr.Port()), Interfaces: []protocol.NetworkInterface{}}
	found, err := s.list()
	if err != nil {
		return res, protocol.Errorf(protocol.ErrIO, "%v", err)
	}
	for _, i := range found {
		out := protocol.NetworkInterface{
			ID: i.id(), Name: i.name, Tailscale: i.tailscale, Addresses: []string{},
			Shared: s.picked(i) || s.fixed(i), Fixed: s.fixed(i),
		}
		for _, addr := range i.addrs {
			out.Addresses = append(out.Addresses, addr.String())
			if out.Error == "" {
				out.Error = s.failed[addr]
			}
		}
		res.Interfaces = append(res.Interfaces, out)
	}
	// One that is down stays picked, and can be taken back.
	for _, id := range s.ids {
		if !slices.ContainsFunc(found, func(i iface) bool { return i.goesBy(id) }) {
			res.Interfaces = append(res.Interfaces, protocol.NetworkInterface{
				ID: id, Name: id, Tailscale: id == Tailscale, Addresses: []string{}, Shared: true,
			})
		}
	}
	slices.SortStableFunc(res.Interfaces, func(a, b protocol.NetworkInterface) int {
		if a.Tailscale != b.Tailscale {
			if a.Tailscale {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return res, nil
}

// Set shares the interfaces with the given ids, and no others.
func (s *Sharer) Set(ids []string) (protocol.NetworkResult, *protocol.Error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.Addr.Addr().IsUnspecified() {
		return protocol.NetworkResult{}, protocol.Errorf(protocol.ErrInvalidRequest, "the daemon was started to listen on every interface")
	}
	now, perr := s.status()
	if perr != nil {
		return now, perr
	}
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	for _, id := range ids {
		if !slices.ContainsFunc(now.Interfaces, func(i protocol.NetworkInterface) bool { return i.ID == id }) {
			return now, protocol.Errorf(protocol.ErrNotFound, "no interface %q", id)
		}
	}
	if s.File != "" {
		if err := statefile.Write(s.File, stored{Interfaces: ids}); err != nil {
			return now, protocol.Errorf(protocol.ErrIO, "%v", err)
		}
	}
	s.ids = ids
	s.apply(lastWords)
	return s.status()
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

// shut closes the listener, and its connections after grace.
func (l *listener) shut(grace time.Duration) {
	_ = l.Listener.Close()
	l.mu.Lock()
	conns := l.conns
	l.conns = nil
	l.mu.Unlock()
	end := func() {
		for c := range conns {
			_ = c.Conn.Close()
		}
	}
	if grace == 0 {
		end()
		return
	}
	time.AfterFunc(grace, end)
}
