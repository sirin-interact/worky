package peer

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// A small relay: it does what a daemon counts on, and sets no limits. With
// WORKY_TEST_RELAY, the address of a real one that is called one.relay.test,
// the tests that need no more than that run against that one instead.
type smallRelay struct {
	mu    sync.Mutex
	hosts map[string]*websocket.Conn
	calls map[string]chan *websocket.Conn
	conns []*websocket.Conn
	down  bool
}

func (s *smallRelay) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	down, host := s.down, s.hosts[r.Header.Get("Worky-To")]
	answered := s.calls[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
	s.mu.Unlock()
	if down || r.URL.Path == "/v1/call" && host == nil || r.URL.Path == "/v1/answer" && answered == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	var other *websocket.Conn
	if r.URL.Path == "/v1/call" {
		ticket, taken := rand.Text(), make(chan *websocket.Conn, 1)
		s.mu.Lock()
		s.calls[ticket] = taken
		s.mu.Unlock()
		_ = host.Write(context.Background(), websocket.MessageText, []byte(`{"call":"`+ticket+`","from":"0a"}`))
		select {
		case other = <-taken:
		case <-r.Context().Done():
			return
		}
	}
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	s.mu.Lock()
	s.conns = append(s.conns, c)
	s.mu.Unlock()
	switch r.URL.Path {
	case "/v1/answer":
		answered <- c
	case "/v1/call":
		a, b := websocket.NetConn(context.Background(), c, websocket.MessageBinary), websocket.NetConn(context.Background(), other, websocket.MessageBinary)
		go func() { _, _ = io.Copy(a, b); a.Close() }()
		_, _ = io.Copy(b, a)
		b.Close()
	case "/v1/host":
		nonce := rand.Text()
		_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"nonce":"`+nonce+`"}`))
		var p struct{ Key, Sig []byte }
		_, data, _ := c.Read(r.Context())
		if json.Unmarshal(data, &p) != nil || len(p.Key) != ed25519.PublicKeySize ||
			!ed25519.Verify(p.Key, []byte("worky-relay/1 host\x00"+r.Host+"\x00"+nonce), p.Sig) {
			_ = c.CloseNow()
			return
		}
		for _, id := range r.Header.Values("Test-Id") {
			s.mu.Lock()
			s.hosts[id] = c
			s.mu.Unlock()
		}
		_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"ready":true}`))
		<-c.CloseRead(context.Background()).Done()
	}
}

func (s *smallRelay) set(down bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.down = down
	if down {
		for _, c := range s.conns {
			go c.CloseNow()
		}
		s.conns, s.hosts = nil, make(map[string]*websocket.Conn)
	}
}

// testRelays leads the names of relays to where they are in a test. ids are the
// daemons that wait there: the small relay does not work them out.
type testRelays struct {
	next http.RoundTripper
	mu   sync.Mutex
	ids  []string
}

func (t *testRelays) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Cf-Connecting-Ip", "192.0.2.1")
	t.mu.Lock()
	r.Header["Test-Id"] = t.ids
	t.mu.Unlock()
	return t.next.RoundTrip(r)
}

func useRelays(t *testing.T, at map[string]string) *testRelays {
	t.Helper()
	url, transport, retry := relayURL, relayClient.Transport, relayRetry
	relayURL, relayRetry = func(name string) string { return "http://" + name }, 20*time.Millisecond
	relays := &testRelays{next: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
		name, _, _ := strings.Cut(address, ":")
		return (&net.Dialer{}).DialContext(ctx, "tcp", at[name])
	}}}
	relayClient.Transport = relays
	t.Cleanup(func() { relayURL, relayClient.Transport, relayRetry = url, transport, retry })
	return relays
}

func startRelay(t *testing.T) (*smallRelay, string) {
	t.Helper()
	s := &smallRelay{hosts: make(map[string]*websocket.Conn), calls: make(map[string]chan *websocket.Conn)}
	srv := httptest.NewServer(s)
	t.Cleanup(func() { s.set(true); srv.CloseClientConnections(); srv.Close() })
	return s, srv.Listener.Addr().String()
}

const one, two = "one.relay.test", "two.relay.test"

// TestRelay is a small relay for the tests of those that use this package.
type TestRelay struct {
	Name   string
	relays *testRelays
}

// Leads says which daemon the relay leads to.
func (r *TestRelay) Leads(id string) {
	r.relays.mu.Lock()
	defer r.relays.mu.Unlock()
	r.relays.ids = []string{id}
}

func StartTestRelay(t *testing.T) *TestRelay {
	_, at := startRelay(t)
	return &TestRelay{one, useRelays(t, map[string]string{one: at})}
}

func waitsAt(t *testing.T, names ...string) *Port {
	t.Helper()
	p, err := New(Options{File: filepath.Join(t.TempDir(), "identity.json"), Relays: names})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	if err := p.Identify(); err != nil {
		t.Fatal(err)
	}
	return p
}

func (p *Port) waiting(name string) bool {
	relays, _ := p.Waits()
	return slices.ContainsFunc(relays, func(w Waiting) bool { return w.Name == name && w.There })
}

func realRelay(t *testing.T) string {
	t.Helper()
	if at := os.Getenv("WORKY_TEST_RELAY"); at != "" {
		return at
	}
	_, at := startRelay(t)
	return at
}

func TestThroughRelay(t *testing.T) {
	relays := useRelays(t, map[string]string{one: realRelay(t)})
	host, guest := waitsAt(t, one), start(t)
	relays.ids = []string{host.ID()}
	from := make(chan string, 1)
	host.Serve(Devices, func(g *Guest) {
		g.Welcome()
		from <- g.RemoteAddr().String()
		stream, err := g.Stream()
		if err != nil {
			return
		}
		_, _ = io.Copy(stream, stream)
	})
	if err := host.Open(Devices); err != nil {
		t.Fatal(err)
	}
	eventually(t, "it waits at the relay", func() bool { return host.waiting(one) })
	if routes := host.Routes(); routes[len(routes)-1] != "relay://"+one {
		t.Errorf("the relay is not the last of %v", routes)
	}

	l, err := guest.Self().Dial(t.Context(), host.ID(), []string{"relay://" + one})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := l.WriteFrame(map[Kind]string{Devices: "hi"}); err != nil {
		t.Fatal(err)
	}
	if who := <-from; !strings.HasPrefix(who, "relay-") {
		t.Errorf("it comes from %s", who)
	}
	s, err := l.Stream()
	if err != nil {
		t.Fatal(err)
	}
	// A deadline that has passed can be moved, as net/http does with it.
	_ = s.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
	if _, err := s.Read(make([]byte, 1)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("reading in vain: %v", err)
	}
	_ = s.SetReadDeadline(time.Now().Add(waitLimit))
	sent := make([]byte, 6<<20)
	_, _ = rand.Read(sent)
	go func() { _, _ = s.Write(sent) }()
	got := make([]byte, len(sent))
	if _, err := io.ReadFull(s, got); err != nil || !bytes.Equal(got, sent) {
		t.Fatalf("something else came back: %v", err)
	}

	// When nobody needs the port, nobody gets in through the relay either.
	host.Rest(Devices)
	eventually(t, "it is gone from the relay", func() bool {
		l, err := guest.Self().Dial(t.Context(), host.ID(), []string{"relay://" + one})
		if err == nil {
			l.Close()
		}
		return err != nil
	})
}

// Whoever keeps the relay cannot pass for the daemon that is called.
func TestRelayLeadsElsewhere(t *testing.T) {
	small, at := startRelay(t)
	relays := useRelays(t, map[string]string{one: at})
	wrong, guest, meant := waitsAt(t, one), start(t), start(t)
	relays.ids = []string{wrong.ID(), meant.ID()}
	wrong.Serve(Devices, func(g *Guest) { t.Errorf("it was told %s", g.Hello) })
	if err := wrong.Open(Devices); err != nil {
		t.Fatal(err)
	}
	eventually(t, "it waits at the relay", func() bool { return wrong.waiting(one) })
	small.mu.Lock()
	led := small.hosts[meant.ID()] != nil
	small.mu.Unlock()
	if !led {
		t.Fatal("the relay does not lead to the wrong one")
	}
	if l, err := guest.Self().Dial(t.Context(), meant.ID(), []string{"relay://" + one}); !errors.Is(err, errOther) {
		t.Errorf("it is taken for another: %v %v", l, err)
	}
}

func TestAnotherRelay(t *testing.T) {
	first, firstAt := startRelay(t)
	_, secondAt := startRelay(t)
	relays := useRelays(t, map[string]string{one: firstAt, two: secondAt})
	host, guest := waitsAt(t, one, two), start(t)
	relays.ids = []string{host.ID()}
	greets(host, Devices)
	if err := host.Open(Devices); err != nil {
		t.Fatal(err)
	}
	reach := func() error {
		l, err := guest.Self().Dial(t.Context(), host.ID(), []string{"relay://" + one, "relay://" + two})
		if err == nil {
			err = l.WriteFrame(map[Kind]string{Devices: "hi"})
			if err == nil {
				err = l.ReadFrame(new(any), MaxFrame, waitLimit)
			}
			l.Close()
		}
		return err
	}
	eventually(t, "it waits at both", func() bool { return host.waiting(one) && host.waiting(two) })
	if err := reach(); err != nil {
		t.Error(err)
	}
	first.set(true)
	eventually(t, "it notices", func() bool { return !host.waiting(one) })
	if err := reach(); err != nil {
		t.Errorf("with one relay gone: %v", err)
	}
	if routes := host.Routes(); len(routes) != 3 || routes[1] != "relay://"+two || routes[2] != "relay://"+one {
		t.Errorf("the one that works is not before the other: %v", routes)
	}
	first.set(false)
	eventually(t, "it is back", func() bool { return host.waiting(one) })
}

// The relays can be changed while others are connected, and are there again when
// the daemon starts the next time.
func TestSetRelays(t *testing.T) {
	first, firstAt := startRelay(t)
	_, secondAt := startRelay(t)
	relays := useRelays(t, map[string]string{one: firstAt, two: secondAt})
	dir := t.TempDir()
	options := Options{File: filepath.Join(dir, "identity.json"), RelayFile: filepath.Join(dir, "relays.json")}
	host, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	if err := host.Identify(); err != nil {
		t.Fatal(err)
	}
	relays.ids = []string{host.ID()}
	greets(host, Devices)
	told := make(chan struct{}, 20)
	host.OnWaits(func() { _, _ = host.Waits(); told <- struct{}{} })

	// While the port is closed, nobody waits anywhere.
	if err := host.SetRelays([]string{one}); err != nil {
		t.Fatal(err)
	}
	if all, set := host.Waits(); set || !slices.Equal(all, []Waiting{{Name: one}}) || len(host.Routes()) != 0 {
		t.Errorf("a closed port has %+v, %v", all, host.Routes())
	}
	if err := host.Open(Devices); err != nil {
		t.Fatal(err)
	}
	for !host.waiting(one) {
		select {
		case <-told:
		case <-time.After(waitLimit):
			t.Fatal("nobody is told that it waits")
		}
	}
	guest := start(t)
	l, err := guest.Self().Dial(t.Context(), host.ID(), host.Routes())
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := l.WriteFrame(map[Kind]string{Devices: "hi"}); err != nil {
		t.Fatal(err)
	}
	if err := l.ReadFrame(new(any), MaxFrame, waitLimit); err != nil {
		t.Fatal(err)
	}

	// Who is connected comes again to hear of a new one, and the first goes on.
	first.mu.Lock()
	waits := len(first.conns)
	first.mu.Unlock()
	if err := host.SetRelays([]string{two, one}); err != nil {
		t.Fatal(err)
	}
	if err := l.ReadFrame(new(any), MaxFrame, waitLimit); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("it is still connected: %v", err)
	}
	eventually(t, "it waits at both", func() bool { return host.waiting(one) && host.waiting(two) })
	first.mu.Lock()
	if len(first.conns) != waits {
		t.Error("it came to the first relay again")
	}
	first.mu.Unlock()
	if l, err = guest.Self().Dial(t.Context(), host.ID(), []string{"relay://" + two}); err != nil {
		t.Fatal(err)
	}
	if !l.Relayed() {
		t.Error("it is not said to go through a relay")
	}
	if err := l.WriteFrame(map[Kind]string{Devices: "hi"}); err != nil {
		t.Fatal(err)
	}

	// One that it leaves is no way any more, and nobody has to go for that.
	if err := host.SetRelays([]string{one}); err != nil {
		t.Fatal(err)
	}
	if err := l.ReadFrame(new(any), MaxFrame, waitLimit); err != nil {
		t.Errorf("the connection has ended with the relay: %v", err)
	}
	l.Close()
	if routes := host.Routes(); slices.Contains(routes, "relay://"+two) || host.waiting(two) {
		t.Errorf("it still leads through %v", routes)
	}
	for _, bad := range [][]string{{"nothing"}, {one, one}, {one, two, "a.relay.test", "b.relay.test", "c.relay.test"}} {
		if host.SetRelays(bad) == nil {
			t.Errorf("it takes %v", bad)
		}
	}

	host.Close()
	again, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	again.Close()
	if all, set := again.Waits(); set || !slices.Equal(all, []Waiting{{Name: one}}) {
		t.Errorf("the next time it has %+v", all)
	}
	// What it was started with goes first, and stays.
	options.Relays = []string{two}
	fixed, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	fixed.Close()
	if all, set := fixed.Waits(); !set || !slices.Equal(all, []Waiting{{Name: two}}) || !errors.Is(fixed.SetRelays(nil), ErrRelaysSet) {
		t.Errorf("with a flag it has %+v", all)
	}
	// Nonsense in the file keeps nobody out.
	options.Relays = nil
	if err := os.WriteFile(options.RelayFile, []byte(`{"relays": ["no name"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	broken, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	broken.Close()
	if all, _ := broken.Waits(); len(all) != 0 {
		t.Errorf("it waits at %+v", all)
	}
}

// A relay is a stranger. One that never lets go of a connection does not keep any.
func TestHostileRelay(t *testing.T) {
	small := &smallRelay{hosts: make(map[string]*websocket.Conn), calls: make(map[string]chan *websocket.Conn)}
	var mu sync.Mutex
	came, open := 0, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/answer" {
			small.ServeHTTP(w, r)
			return
		}
		c, buffered, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer c.Close()
		mu.Lock()
		came++
		open++
		mu.Unlock()
		defer func() { mu.Lock(); open--; mu.Unlock() }()
		sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
		_, _ = buffered.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + base64.StdEncoding.EncodeToString(sum[:]) + "\r\n\r\n")
		// The beginning of a message that is longer than anyone can wait for.
		_, _ = buffered.Write(append([]byte{0x82, 127, 0, 0, 1, 0, 0, 0, 0, 0}, make([]byte, 32<<10)...))
		_ = buffered.Flush()
		_, _ = io.Copy(io.Discard, c)
	}))
	defer func() { small.set(true); srv.CloseClientConnections(); srv.Close() }()
	relays := useRelays(t, map[string]string{one: srv.Listener.Addr().String()})
	host := waitsAt(t, one)
	relays.ids = []string{host.ID()}
	if err := host.Open(Devices); err != nil {
		t.Fatal(err)
	}
	eventually(t, "it waits at the relay", func() bool { return host.waiting(one) })
	small.mu.Lock()
	waits := small.hosts[host.ID()]
	small.mu.Unlock()
	for n := range 60 {
		if err := waits.Write(t.Context(), websocket.MessageText, []byte(`{"call":"`+rand.Text()+`","from":"`+fmt.Sprintf("%x", n)+`"}`)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	eventually(t, "none of the connections is there any more", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return came > maxRelayed && open == 0
	})
	if !host.waiting(one) {
		t.Error("it has left the relay")
	}
}

// Whoever came through a relay that is gone from the list cannot come again, and
// is not sent away for another one.
func TestAnotherRelayInItsPlace(t *testing.T) {
	_, firstAt := startRelay(t)
	_, secondAt := startRelay(t)
	relays := useRelays(t, map[string]string{one: firstAt, two: secondAt})
	dir := t.TempDir()
	host, err := New(Options{File: filepath.Join(dir, "identity.json"), RelayFile: filepath.Join(dir, "relays.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	if err := host.Identify(); err != nil {
		t.Fatal(err)
	}
	relays.ids = []string{host.ID()}
	in := make(chan struct{}, 2)
	host.Serve(Devices, func(g *Guest) {
		in <- struct{}{}
		_ = g.ReadFrame(new(any), MaxFrame, waitLimit) // until it has gone
	})
	if err := errors.Join(host.SetRelays([]string{one}), host.Open(Devices)); err != nil {
		t.Fatal(err)
	}
	eventually(t, "it waits at the first", func() bool { return host.waiting(one) })
	come := func(route string) *Link {
		l, err := start(t).Self().Dial(t.Context(), host.ID(), []string{route})
		if err == nil {
			err = l.WriteFrame(map[Kind]string{Devices: "hi"})
		}
		if err != nil {
			t.Fatal(err)
		}
		<-in
		return l
	}
	far, near := come("relay://"+one), come(host.Routes()[0])
	defer far.Close()
	defer near.Close()
	if err := host.SetRelays([]string{two}); err != nil {
		t.Fatal(err)
	}
	if err := near.ReadFrame(new(any), MaxFrame, waitLimit); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("who can come again is still there: %v", err)
	}
	if err := far.ReadFrame(new(any), MaxFrame, 300*time.Millisecond); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("who cannot come again was sent away: %v", err)
	}
}

// With several relays, a link has one that works, also when the port was closed.
func TestChooseRelay(t *testing.T) {
	first, firstAt := startRelay(t)
	_, secondAt := startRelay(t)
	first.set(true)
	useRelays(t, map[string]string{one: firstAt, two: secondAt})
	host := waitsAt(t, one, two)
	host.ChooseRelay(waitLimit) // nobody waits for a closed port
	if err := host.Open(Devices); err != nil {
		t.Fatal(err)
	}
	host.ChooseRelay(waitLimit)
	if routes := host.Routes(); routes[1] != "relay://"+two {
		t.Errorf("the ways are %v", routes)
	}
	alone := waitsAt(t, one)
	if err := alone.Open(Devices); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	alone.ChooseRelay(waitLimit)
	if time.Since(began) > time.Second {
		t.Error("it waits although there is nothing to choose")
	}
}

func TestTryRelay(t *testing.T) {
	small, at := startRelay(t)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "hello") }))
	defer other.Close()
	useRelays(t, map[string]string{one: at, two: other.Listener.Addr().String()})
	if err := TryRelay(t.Context(), one); err != nil {
		t.Error(err)
	}
	if TryRelay(t.Context(), two) == nil {
		t.Error("another website is taken for a relay")
	}
	small.set(true)
	if TryRelay(t.Context(), one) == nil {
		t.Error("one that is down is taken for a relay")
	}
}

func TestDirectBeforeRelay(t *testing.T) {
	small, at := startRelay(t)
	relays := useRelays(t, map[string]string{one: at})
	host, guest := waitsAt(t, one), start(t)
	relays.ids = []string{host.ID()}
	greets(host, Devices)
	if err := host.Open(Devices); err != nil {
		t.Fatal(err)
	}
	eventually(t, "it waits at the relay", func() bool { return host.waiting(one) })
	l, err := guest.Self().Dial(t.Context(), host.ID(), host.Routes())
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	small.mu.Lock()
	defer small.mu.Unlock()
	if len(small.calls) != 0 {
		t.Error("the relay was called although there is a direct way")
	}
}

func TestStrangersThroughRelays(t *testing.T) {
	p := &Port{strangers: make(map[string]int)}
	in := 0
	for i := range 2 * maxStrangers {
		if p.greet(overRelay{other: relayAddr(relayedFrom + string(rune('a'+i)))}) {
			in++
		}
	}
	if in != maxRelayed || !p.greet(caller{from: "10.0.0.1"}) {
		t.Errorf("%d through relays, and nobody from here", in)
	}
}

func TestRelayNames(t *testing.T) {
	for _, bad := range []string{"", "localhost", "127.0.0.1", "[::1]", "relay.example.com:443", "relay.example.com/x", "a@relay.example.com", "Relay.example.com", "relay..com", strings.Repeat("a.", 60) + "com"} {
		if CheckRelay(bad) == nil {
			t.Errorf("%q is a relay", bad)
		}
		if _, err := New(Options{File: filepath.Join(t.TempDir(), "i"), Relays: []string{bad}}); err == nil {
			t.Errorf("%q is waited at", bad)
		}
		if c, err := dialRelay(t.Context(), bad, "k"); err == nil {
			c.Close()
			t.Errorf("%q was called", bad)
		}
	}
	if err := CheckRelay("relay-1.example.com"); err != nil {
		t.Error(err)
	}
}

// A relay gets no signature that is good for anything else.
func TestProofIsForOneRelay(t *testing.T) {
	id := start(t).Self()
	for _, nonce := range []string{"", "short", strings.Repeat("n", 500), "a nonce with spaces and more"} {
		if _, err := id.prove(one, nonce); err == nil {
			t.Errorf("it signs %q", nonce)
		}
	}
	nonce := rand.Text()
	data, err := id.prove(one, nonce)
	if err != nil {
		t.Fatal(err)
	}
	var p struct{ Key, Sig []byte }
	if json.Unmarshal(data, &p) != nil || !ed25519.Verify(p.Key, []byte("worky-relay/1 host\x00"+one+"\x00"+nonce), p.Sig) {
		t.Error("the proof does not hold")
	}
	if ed25519.Verify(p.Key, []byte("worky-relay/1 host\x00"+two+"\x00"+nonce), p.Sig) {
		t.Error("the proof holds at another relay")
	}
}
