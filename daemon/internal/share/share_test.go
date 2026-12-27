package share

import (
	"bufio"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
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
func start(t *testing.T, n *network, file string, port uint16) *Sharer {
	t.Helper()
	old := checkEvery
	checkEvery = 20 * time.Millisecond
	t.Cleanup(func() { checkEvery = old })
	s, err := New(Options{File: file, Addr: netip.AddrPortFrom(netip.MustParseAddr("127.0.0.9"), port)})
	if err != nil {
		t.Fatal(err)
	}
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

func set(t *testing.T, s *Sharer, ids ...string) protocol.NetworkInterface {
	t.Helper()
	res, perr := s.Set(ids)
	if perr != nil {
		t.Fatal(perr)
	}
	if len(res.Interfaces) != 1 || res.Port != int(s.Addr.Port()) {
		t.Fatalf("status: %+v", res)
	}
	return res.Interfaces[0]
}

func TestShare(t *testing.T) {
	n, file, port := &network{}, filepath.Join(t.TempDir(), "network.json"), freePort(t)
	n.up.Store(true)
	s := start(t, n, file, port)
	if reachable(port) {
		t.Fatal("the daemon is shared before anyone asked for it")
	}
	got := set(t, s, Tailscale)
	if got.ID != Tailscale || got.Name != "utun4" || !got.Tailscale || !got.Shared || got.Error != "" || !slices.Equal(got.Addresses, []string{"127.0.0.1"}) {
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

	// Taking it back also ends what came in that way.
	if got := set(t, s); got.Shared {
		t.Errorf("still shared: %+v", got)
	}
	// It has a moment left, for the answer to whoever took it back.
	if _, err := c.Write([]byte("bye\n")); err != nil {
		t.Fatal(err)
	}
	if line, err := answer.ReadString('\n'); err != nil || line != "bye\n" {
		t.Errorf("right after the end of the sharing: %q, %v", line, err)
	}
	var timeout net.Error
	if _, err := answer.ReadString('\n'); err == nil || (errors.As(err, &timeout) && timeout.Timeout()) {
		t.Errorf("a connection outlived the sharing: %v", err)
	}
	if reachable(port) {
		t.Error("the daemon can still be reached")
	}

	// The choice is there after a restart, and the interface may not be yet.
	set(t, s, Tailscale)
	s.Close()
	eventually(t, "the port to be free", func() bool { return !reachable(port) })
	n.up.Store(false)
	s = start(t, n, file, port)
	res, perr := s.Status()
	if perr != nil || len(res.Interfaces) != 1 || !res.Interfaces[0].Shared || len(res.Interfaces[0].Addresses) != 0 {
		t.Errorf("a picked interface that is down: %+v, %v", res, perr)
	}
	n.up.Store(true)
	eventually(t, "the interface that came up to be shared", func() bool { return reachable(port) })
	n.up.Store(false)
	eventually(t, "the interface that went down to be let go", func() bool { return !reachable(port) })
}

// Trouble with the system's list must not keep the daemon shared.
func TestSharingEndsWithoutAList(t *testing.T) {
	n, port := &network{}, freePort(t)
	n.up.Store(true)
	s := start(t, n, "", port)
	set(t, s, Tailscale)
	n.broken.Store(true)
	s.mu.Lock()
	s.ids = nil // as Set leaves it when the list fails right after
	s.mu.Unlock()
	eventually(t, "the sharing to end", func() bool { return !reachable(port) })
}

func TestFixed(t *testing.T) {
	n := &network{}
	n.up.Store(true)
	for _, addr := range []string{"0.0.0.0:7433", "127.0.0.1:7433"} {
		s, err := New(Options{Addr: netip.MustParseAddrPort(addr)})
		if err != nil {
			t.Fatal(err)
		}
		s.list = n.list
		if res, perr := s.Status(); perr != nil || !res.Interfaces[0].Shared || !res.Interfaces[0].Fixed {
			t.Errorf("a daemon started on %s: %+v, %v", addr, res, perr)
		}
	}
}

func TestPortInUse(t *testing.T) {
	n := &network{}
	n.up.Store(true)
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	s := start(t, n, "", netip.MustParseAddrPort(taken.Addr().String()).Port())
	if got := set(t, s, Tailscale); !got.Shared || got.Error == "" {
		t.Errorf("a port that is taken: %+v", got)
	}
	taken.Close()
	eventually(t, "the port to be shared once it is free", func() bool {
		res, perr := s.Status()
		return perr == nil && res.Interfaces[0].Error == ""
	})
}

func TestSetErrors(t *testing.T) {
	n := &network{}
	n.up.Store(true)
	s := start(t, n, "", freePort(t))
	if _, perr := s.Set([]string{"eth7"}); perr == nil || perr.Code != protocol.ErrNotFound {
		t.Errorf("an unknown interface: %v", perr)
	}

	// Settings that make no sense share nothing.
	file := filepath.Join(t.TempDir(), "network.json")
	if err := os.WriteFile(file, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if res, perr := start(t, n, file, freePort(t)).Status(); perr != nil || len(res.Interfaces) != 1 || res.Interfaces[0].Shared {
		t.Errorf("with a broken file: %+v, %v", res, perr)
	}

	everywhere, err := New(Options{Addr: netip.MustParseAddrPort("0.0.0.0:7433")})
	if err != nil {
		t.Fatal(err)
	}
	if _, perr := everywhere.Set(nil); perr == nil || perr.Code != protocol.ErrInvalidRequest {
		t.Errorf("a daemon that listens everywhere: %v", perr)
	}
}

// On a command line an interface may go by its own name.
func TestPickByName(t *testing.T) {
	n, port := &network{}, freePort(t)
	n.up.Store(true)
	s, err := New(Options{Pick: []string{"UTUN4"}, Addr: netip.AddrPortFrom(netip.MustParseAddr("127.0.0.9"), port)})
	if err != nil {
		t.Fatal(err)
	}
	s.list = n.list
	s.Start(echo)
	t.Cleanup(s.Close)
	if !reachable(port) {
		t.Error("the interface is not shared")
	}
	if res, perr := s.Status(); perr != nil || len(res.Interfaces) != 1 || !res.Interfaces[0].Shared {
		t.Errorf("status: %+v, %v", res, perr)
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
