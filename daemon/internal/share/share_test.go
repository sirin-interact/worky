package share

import (
	"bufio"
	"errors"
	"net"
	"net/netip"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

const waitLimit = 15 * time.Second

var loopback = netip.MustParseAddr("127.0.0.1")

// network stands in for the machine's interfaces. A test cannot bring up a
// VPN, so the address behind the only one is loopback's.
type network struct{ up, broken atomic.Bool }

func (n *network) list() ([]iface, error) {
	if n.broken.Load() {
		return nil, errors.New("no list today")
	}
	if !n.up.Load() {
		return nil, nil
	}
	return []iface{{name: "utun4", tailscale: true, addrs: []netip.Addr{loopback}}}, nil
}

// echo answers each line with the same line.
func echo(l net.Listener) error {
	for {
		c, err := l.Accept()
		if err != nil {
			return err
		}
		go func() {
			defer c.Close()
			lines := bufio.NewReader(c)
			for {
				line, err := lines.ReadString('\n')
				if err != nil {
					return
				}
				_, _ = c.Write([]byte(line))
			}
		}()
	}
}

func freePort(t *testing.T) uint16 {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return netip.MustParseAddrPort(l.Addr().String()).Port()
}

// start returns a running Sharer for a daemon that listens elsewhere.
func start(t *testing.T, n *network, port uint16, pick ...string) *Sharer {
	t.Helper()
	old := checkEvery
	checkEvery = 20 * time.Millisecond
	t.Cleanup(func() { checkEvery = old })
	s := New(Options{Pick: pick, Addr: netip.AddrPortFrom(netip.MustParseAddr("127.0.0.9"), port)})
	s.list = n.list
	s.Start(echo)
	t.Cleanup(s.Close)
	return s
}

func dial(port uint16) (net.Conn, error) {
	return net.DialTimeout("tcp", netip.AddrPortFrom(loopback, port).String(), time.Second)
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(waitLimit)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func reachable(port uint16) bool {
	c, err := dial(port)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

func TestShare(t *testing.T) {
	n, port := &network{}, freePort(t)
	n.up.Store(true)
	if start(t, n, port, "eth7"); reachable(port) {
		t.Fatal("an interface nobody picked is shared")
	}
	s := start(t, n, port, Tailscale)
	got := s.Shared()
	if len(got) != 1 || got[0].Name != "utun4" || !got[0].Tailscale || !got[0].VPN || !slices.Equal(got[0].Addrs, []netip.Addr{loopback}) {
		t.Errorf("the shared interface: %+v", got)
	}

	c, err := dial(port)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(waitLimit))
	answer := bufio.NewReader(c)
	if _, err := c.Write([]byte("hello\n")); err != nil {
		t.Fatal(err)
	}
	if line, err := answer.ReadString('\n'); err != nil || line != "hello\n" {
		t.Errorf("over the shared interface: %q, %v", line, err)
	}

	// Trouble with the system's list changes nothing.
	n.broken.Store(true)
	time.Sleep(100 * time.Millisecond)
	if !reachable(port) || len(s.Shared()) != 1 {
		t.Error("the interface was let go without a reason")
	}
	n.broken.Store(false)

	// The end of the sharing is also the end of what came in that way.
	s.Close()
	var timeout net.Error
	if _, err := answer.ReadString('\n'); err == nil || (errors.As(err, &timeout) && timeout.Timeout()) {
		t.Errorf("a connection outlived the sharing: %v", err)
	}
	if reachable(port) {
		t.Error("the daemon can still be reached")
	}
}

func TestInterfaceComesAndGoes(t *testing.T) {
	n, port := &network{}, freePort(t)
	s := start(t, n, port, Tailscale)
	if got := s.Shared(); len(got) != 0 {
		t.Errorf("an interface that is not there: %+v", got)
	}
	n.up.Store(true)
	eventually(t, "the interface that came up to be shared", func() bool { return reachable(port) })
	n.up.Store(false)
	eventually(t, "the interface that went down to be let go", func() bool { return !reachable(port) })
}

func TestPortInUse(t *testing.T) {
	n := &network{}
	n.up.Store(true)
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	s := start(t, n, netip.MustParseAddrPort(taken.Addr().String()).Port(), Tailscale)
	if got := s.Shared(); len(got) != 0 {
		t.Errorf("a port that is taken: %+v", got)
	}
	taken.Close()
	eventually(t, "the port to be shared once it is free", func() bool { return len(s.Shared()) == 1 })
}

// On a command line an interface may go by its own name.
func TestPickByName(t *testing.T) {
	n, port := &network{}, freePort(t)
	n.up.Store(true)
	if start(t, n, port, "UTUN4"); !reachable(port) {
		t.Error("the interface is not shared")
	}
}

func TestNewIface(t *testing.T) {
	for _, tt := range []struct {
		name   string
		direct bool
		addrs  []string
		id     string
		want   []string
	}{
		{"Tailscale", false, []string{"100.79.207.50", "fd7a:115c:a1e0::1", "fe80::1"}, Tailscale, []string{"100.79.207.50", "fd7a:115c:a1e0::1"}},
		{"tailscale0", true, []string{"100.79.207.50"}, Tailscale, []string{"100.79.207.50"}},
		{"utun4", true, []string{"100.79.207.50", "fd7a:115c:a1e0::1"}, Tailscale, []string{"100.79.207.50", "fd7a:115c:a1e0::1"}},
		// Another VPN on macOS is kept by its address, not by its number.
		{"utun5", true, []string{"10.8.0.2"}, "utun 10.8.0.2", []string{"10.8.0.2"}},
		{"wg0", true, []string{"10.8.0.2"}, "wg0", []string{"10.8.0.2"}},
		// Such an address alone does not make an interface Tailscale's. On a
		// Wi-Fi, whoever runs it could hand one out.
		{"wt0", true, []string{"100.90.1.2"}, "wt0", []string{"100.90.1.2"}},
		{"en0", false, []string{"192.168.0.7", "fd7a:115c:a1e0:1::7"}, "en0", []string{"192.168.0.7", "fd7a:115c:a1e0:1::7"}},
		{"Ethernet", false, []string{"192.168.0.7", "203.0.113.5", "2001:db8::7", "169.254.3.4"}, "Ethernet", []string{"192.168.0.7"}},
		{"ppp0", true, []string{"203.0.113.5"}, "ppp0", nil},
	} {
		var addrs []netip.Addr
		for _, a := range tt.addrs {
			addrs = append(addrs, netip.MustParseAddr(a))
		}
		got := newIface(tt.name, tt.direct, addrs)
		var shared []string
		for _, a := range got.addrs {
			shared = append(shared, a.String())
		}
		if got.id() != tt.id || !slices.Equal(shared, tt.want) {
			t.Errorf("%s %v: id %q, shares %v", tt.name, tt.addrs, got.id(), shared)
		}
	}
}
