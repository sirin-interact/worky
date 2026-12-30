package peer

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/share"
)

const waitLimit = 20 * time.Second

func start(t *testing.T) *Port {
	t.Helper()
	p, err := New(Options{File: filepath.Join(t.TempDir(), "identity.json")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	if err := p.Identify(); err != nil {
		t.Fatal(err)
	}
	return p
}

// greets has a kind answered with who asked and what for.
func greets(p *Port, kind Kind) {
	p.Serve(kind, func(g *Guest) {
		g.Welcome()
		_ = g.WriteFrame(map[string]string{"kind": string(kind), "id": g.ID, "hello": string(g.Hello)})
		_ = g.ReadFrame(new(any), MaxFrame, waitLimit)
	})
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(waitLimit); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never happened: " + what)
		}
	}
}

func ask(t *testing.T, from, to *Port, hello any) (map[string]string, error) {
	t.Helper()
	l, err := from.Self().Dial(t.Context(), to.ID(), to.Routes())
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := l.WriteFrame(hello); err != nil {
		return nil, err
	}
	var answer map[string]string
	err = l.ReadFrame(&answer, MaxFrame, waitLimit)
	return answer, err
}

// A daemon of before this package wrote its key in this form. Every team knows
// it by that key, and finds it at that port.
func TestIdentityOfBefore(t *testing.T) {
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)}
	cert, err := x509.CreateCertificate(nil, template, template, public, private)
	if err != nil {
		t.Fatal(err)
	}
	key, _ := x509.MarshalPKCS8PrivateKey(private)
	file := filepath.Join(t.TempDir(), "identity.json")
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := netip.MustParseAddrPort(free.Addr().String()).Port()
	free.Close()
	old := fmt.Sprintf("{\n  \"cert\": %q,\n  \"key\": %q,\n  \"port\": %d\n}", base64.StdEncoding.EncodeToString(cert), base64.StdEncoding.EncodeToString(key), port)
	if err := os.WriteFile(file, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := New(Options{File: file})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	parsed, _ := x509.ParseCertificate(cert)
	sum := sha256.Sum256(parsed.RawSubjectPublicKeyInfo)
	if want := base64.RawURLEncoding.EncodeToString(sum[:]); p.ID() != want || !KeyPattern.MatchString(want) {
		t.Errorf("it is %q now, and was %q", p.ID(), want)
	}
	if err := p.Open(Teams); err != nil {
		t.Fatal(err)
	}
	if want := []string{fmt.Sprintf("tcp://127.0.0.1:%d", port)}; !slices.Equal(p.Routes(), want) {
		t.Errorf("it is at %v now, and was at %v", p.Routes(), want)
	}
	if now, _ := os.ReadFile(file); string(now) != old {
		t.Error("the file has changed")
	}
}

func TestOnePortForAll(t *testing.T) {
	host, guest := start(t), start(t)
	greets(host, Teams)
	greets(host, Devices)
	if host.Listening() || len(host.Routes()) != 0 {
		t.Error("the port is open before anything needs it")
	}
	for _, kind := range []Kind{Teams, Devices} {
		if err := host.Open(kind); err != nil {
			t.Fatal(err)
		}
	}
	at := host.Routes()
	for _, kind := range []Kind{Teams, Devices} {
		answer, err := ask(t, guest, host, map[Kind]string{kind: "hi", "later": "?"})
		if err != nil || answer["kind"] != string(kind) || answer["id"] != guest.ID() || answer["hello"] != `"hi"` {
			t.Errorf("%s: %v %v", kind, answer, err)
		}
	}
	for what, hello := range map[string]any{
		"another kind": map[Kind]string{"relay": "hi"}, "both at once": map[Kind]string{Teams: "hi", Devices: "hi"}, "nothing": struct{}{}, "a number": 7,
	} {
		if answer, err := ask(t, guest, host, hello); err == nil {
			t.Errorf("%s: %v", what, answer)
		}
	}
	host.Rest(Teams)
	if !host.Listening() {
		t.Error("the port closed while the devices need it")
	}
	host.Rest(Devices)
	if host.Listening() {
		t.Error("the port is open for nothing")
	}
	if err := host.Open(Devices); err != nil || !slices.Equal(host.Routes(), at) {
		t.Errorf("it was at %v and is at %v, %v", at, host.Routes(), err)
	}
}

// Another key at the address of a daemon is told nothing.
func TestAnotherKey(t *testing.T) {
	host, wrong, guest := start(t), start(t), start(t)
	heard := make(chan json.RawMessage, 1)
	wrong.Serve(Devices, func(g *Guest) { heard <- g.Hello })
	if err := wrong.Open(Devices); err != nil {
		t.Fatal(err)
	}
	if l, err := guest.Self().Dial(t.Context(), host.ID(), wrong.Routes()); err == nil {
		l.Close()
		t.Error("another daemon is taken for the one that was asked for")
	}
	// With the right one at the second address it does not matter.
	greets(host, Devices)
	if err := host.Open(Devices); err != nil {
		t.Fatal(err)
	}
	l, err := guest.Self().Dial(t.Context(), host.ID(), append([]string{"relay://somewhere/else"}, append(wrong.Routes(), host.Routes()...)...))
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	select {
	case hello := <-heard:
		t.Errorf("it was told %s", hello)
	case <-time.After(100 * time.Millisecond):
	}
}

// Without a key nobody gets as far as saying anything.
func TestNoKeyNoWord(t *testing.T) {
	host := start(t)
	host.Serve(Devices, func(*Guest) { t.Error("someone without a key was heard") })
	if err := host.Open(Devices); err != nil {
		t.Fatal(err)
	}
	address := strings.TrimPrefix(host.Routes()[0], "tcp://")
	for _, o := range []*tls.Config{
		{InsecureSkipVerify: true},
		{InsecureSkipVerify: true, MaxVersion: tls.VersionTLS12, Certificates: []tls.Certificate{start(t).Self().cert}},
	} {
		c, err := tls.Dial("tcp", address, o)
		if err != nil {
			continue
		}
		_ = (&Link{Conn: c}).WriteFrame(map[Kind]string{Devices: "hi"})
		_ = c.SetReadDeadline(time.Now().Add(waitLimit))
		if n, err := c.Read(make([]byte, 1)); err == nil || n > 0 {
			t.Error("it was answered")
		}
		c.Close()
	}
}

type caller struct {
	net.Conn
	from string
}

func (c caller) RemoteAddr() net.Addr { a, _ := net.ResolveTCPAddr("tcp", c.from+":1"); return a }

func TestSilentStrangersLeaveRoom(t *testing.T) {
	p := &Port{strangers: make(map[string]int)}
	in := 0
	for range maxStrangers {
		if p.greet(caller{from: "10.0.0.1"}) {
			in++
		}
	}
	if in != maxFromOne || !p.greet(caller{from: "10.0.0.2"}) {
		t.Errorf("%d from one address, and nobody else", in)
	}
	for range in {
		p.met(caller{from: "10.0.0.1"})
	}
	if len(p.strangers) != 1 {
		t.Errorf("still counted: %v", p.strangers)
	}
	for i := range maxStrangers {
		p.greet(caller{from: fmt.Sprintf("10.0.1.%d", i)})
	}
	if p.greet(caller{from: "10.0.2.1"}) {
		t.Error("there is no end to how many strangers there may be")
	}
}

// Strangers that say nothing are cut off, and whoever is let in does not take
// their room.
func TestStrangersAndGuests(t *testing.T) {
	host, guest := start(t), start(t)
	greets(host, Devices)
	if err := host.Open(Devices); err != nil {
		t.Fatal(err)
	}
	var in []*Link
	for range 2 * maxFromOne {
		var l *Link
		eventually(t, "a guest gets in", func() (ok bool) {
			var err error
			if l, err = guest.Self().Dial(t.Context(), host.ID(), host.Routes()); err != nil {
				return false
			}
			if l.WriteFrame(map[Kind]string{Devices: "hi"}) != nil || l.ReadFrame(new(any), MaxFrame, waitLimit) != nil {
				l.Close()
				return false
			}
			return true
		})
		defer l.Close()
		in = append(in, l)
	}
	address := strings.TrimPrefix(host.Routes()[0], "tcp://")
	turned := 0
	for range maxFromOne + 2 {
		c, err := net.Dial("tcp", address)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		_ = c.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		if _, err := c.Read(make([]byte, 1)); err == io.EOF || err != nil && !os.IsTimeout(err) {
			turned++
		}
	}
	if turned != 2 {
		t.Errorf("%d strangers were turned away, and not 2", turned)
	}
	host.mu.Lock()
	defer host.mu.Unlock()
	if n := host.strangers["127.0.0.1"]; n != maxFromOne {
		t.Errorf("%d strangers beside %d guests", n, len(in))
	}
}

func TestFrameLimits(t *testing.T) {
	host, guest := start(t), start(t)
	host.Serve(Devices, func(*Guest) { t.Error("a greeting of any size is read") })
	if err := host.Open(Devices); err != nil {
		t.Fatal(err)
	}
	if _, err := ask(t, guest, host, map[Kind]string{Devices: strings.Repeat("x", maxGreeting)}); err == nil {
		t.Error("it was answered")
	}
	l, err := guest.Self().Dial(t.Context(), host.ID(), host.Routes())
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, err := l.Write([]byte{0xff, 0xff, 0xff, 0xff}); err != nil {
		t.Fatal(err)
	}
	if err := l.ReadFrame(new(any), MaxFrame, waitLimit); err == nil {
		t.Error("a frame of 4 GB is waited for")
	}
}

func TestArrange(t *testing.T) {
	addrs := func(list ...string) (out []netip.Addr) {
		for _, a := range list {
			out = append(out, netip.MustParseAddr(a))
		}
		return out
	}
	got := arrange([]share.Interface{
		{Name: "docker0", VPN: true, Addrs: addrs("172.17.0.1")},
		{Name: "eth1", Addrs: addrs("192.168.7.2")},
		{Name: "eth0", Addrs: addrs("fd00::7", "192.168.0.7")},
		{Name: "tailscale0", Tailscale: true, VPN: true, Addrs: addrs("fd7a:115c:a1e0::1", "100.64.0.2")},
		{Name: "wg0", VPN: true, Addrs: addrs("10.8.0.2")},
	}, netip.MustParseAddr("192.168.0.7"), 7434)
	want := []string{
		"tcp://100.64.0.2:7434", "tcp://10.8.0.2:7434", "tcp://192.168.0.7:7434", "tcp://192.168.7.2:7434", "tcp://172.17.0.1:7434",
		"tcp://[fd7a:115c:a1e0::1]:7434", "tcp://[fd00::7]:7434",
	}
	if !slices.Equal(got, want) {
		t.Errorf("%v", got)
	}
}
