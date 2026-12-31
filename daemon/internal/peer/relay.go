package peer

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptrace"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/sirin-interact/worky/daemon/internal/guard"
	"github.com/sirin-interact/worky/daemon/internal/statefile"
)

// A relay is a server on the internet that both daemons can reach when they
// have no network in common. This daemon waits there for calls, over a
// connection it has made itself, so no port has to be open. For each call it
// makes another one, and the relay passes the bytes on between that and the
// caller's. They are the same TLS as on any other route: a relay sees who talks
// to whom and how much, and can neither read it nor pass for one of them.
//
// A route through a relay is "relay://" and the name of the relay.
const relayScheme = "relay"

const (
	// MaxRelays is how many relays a daemon waits at.
	MaxRelays = 4
	// A link to a device has to have room for the name.
	maxRelayName = 60

	// How long a route through a relay waits at most for the direct ones, and
	// how long one relay is ahead of the next.
	relayHead = time.Second
	relayGap  = 500 * time.Millisecond

	maxRelayWord    = 4 << 10
	maxRelayMessage = 64 << 10
	// What the key signs begins with this. TLS never signs anything like it.
	relayProof = "worky-relay/1 host\x00"
	// Calls that are being answered.
	maxRelayCalls = 8
	// How long the end of a connection may take that says goodbye.
	relayGoodbye = 2 * time.Second
)

// Tests change these.
var (
	relayURL    = func(name string) string { return "https://" + name }
	relayPing   = 25 * time.Second
	relayPong   = 15 * time.Second // while waiting for calls
	streamPong  = 45 * time.Second // behind what this end has yet to take
	relayRetry  = time.Second
	relayMost   = time.Minute
	relaySteady = time.Minute // a connection that held this long was a good one
)

var (
	relayName   = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
	relayTag    = regexp.MustCompile(`^[0-9a-f]{1,32}$`)
	relayTicket = regexp.MustCompile(`^[A-Za-z0-9_-]{20,200}$`)
	errRelay    = errors.New("the relay said something else than expected")

	// ErrRelaysSet is returned when the relays were set at the start.
	ErrRelaysSet = errors.New("the relays were set when workyd was started")
)

// CheckRelay reports whether a relay can have this name. An address cannot: its
// certificate is for a name.
func CheckRelay(name string) error {
	if len(name) > maxRelayName || !relayName.MatchString(name) {
		return fmt.Errorf("%q is not the host name of a relay", name)
	}
	return nil
}

// CheckRelays does so for a list of them.
func CheckRelays(names []string) error {
	if len(names) > MaxRelays {
		return fmt.Errorf("%d relays are the most", MaxRelays)
	}
	for i, name := range names {
		if err := CheckRelay(name); err != nil {
			return err
		}
		if slices.Contains(names[:i], name) {
			return fmt.Errorf("the relay %s is there twice", name)
		}
	}
	return nil
}

type storedRelays struct {
	Relays []string `json:"relays"`
}

// savedRelays returns the relays in a file. It does without them when they
// make no sense: there are other ways to this daemon.
func savedRelays(file string) []string {
	if file == "" {
		return nil
	}
	saved, err := statefile.Load[storedRelays](file)
	if err == nil {
		err = CheckRelays(saved.Relays)
	}
	if err != nil {
		slog.Error("the relays could not be read", "err", err)
		return nil
	}
	return saved.Relays
}

// relayClient makes the connections to relays. A redirect is not followed: the
// name in a route is the relay that is meant.
var relayClient = &http.Client{
	Transport: &http.Transport{
		Proxy: http.ProxyFromEnvironment, TLSHandshakeTimeout: DialLimit, DisableKeepAlives: true,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
	},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// relayConn is a connection to a relay. The relay is a stranger, and closing a
// WebSocket can wait for as long as the other end likes. cut does not.
type relayConn struct {
	*websocket.Conn
	raw net.Conn
}

func (c relayConn) cut() { _ = c.raw.Close() }

func openRelay(ctx context.Context, name, path, header, value string) (relayConn, error) {
	var none, to relayConn
	if err := CheckRelay(name); err != nil {
		return none, err
	}
	h := http.Header{"User-Agent": {"Worky"}}
	if header != "" {
		h.Set(header, value)
	}
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(got httptrace.GotConnInfo) { to.raw = got.Conn }})
	c, resp, err := websocket.Dial(ctx, relayURL(name)+path, &websocket.DialOptions{HTTPClient: relayClient, HTTPHeader: h})
	if err != nil {
		if resp != nil {
			return none, fmt.Errorf("the relay %s answers %s", name, resp.Status)
		}
		return none, fmt.Errorf("the relay %s: %w", name, err)
	}
	to.Conn = c
	return to, nil
}

// dialRelay calls the daemon with a key through a relay.
func dialRelay(ctx context.Context, name, key string) (net.Conn, error) {
	c, err := openRelay(ctx, name, "/v1/call", "Worky-To", key)
	if err != nil {
		return nil, err
	}
	return newStream(c, name, name), nil
}

// ThroughRelay reports whether a route leads through a relay.
func ThroughRelay(route string) bool { return strings.HasPrefix(route, relayScheme+"://") }

// relay is one that this daemon waits at.
type relay struct {
	name  string
	leave context.CancelFunc
	// far is how long an answer from it takes, or 0 while there is no
	// connection.
	far atomic.Int64
}

// SetRelays has this daemon wait at these relays from now on, and at no other.
// Connections through one that it leaves go on. When there is a new one, all
// who are connected have to come again, if they can: they are told of the ways
// to this daemon when they come in, and could not find it later from another
// network.
func (p *Port) SetRelays(names []string) error {
	if len(p.Options.Relays) > 0 {
		return ErrRelaysSet
	}
	if err := CheckRelays(names); err != nil {
		return err
	}
	p.netMu.Lock()
	defer p.netMu.Unlock()
	if err := statefile.Write(p.RelayFile, storedRelays{names}); err != nil {
		return err
	}
	more := slices.ContainsFunc(names, func(name string) bool { return !slices.Contains(p.names, name) })
	p.names = slices.Clone(names)
	p.wait()
	if more {
		p.mu.Lock()
		p.again()
		p.inside, p.again = context.WithCancel(p.ctx)
		p.mu.Unlock()
	}
	return nil
}

// wait has this daemon wait at its relays while the port is open. The caller
// holds netMu.
func (p *Port) wait() {
	old, next := p.relays, []*relay(nil)
	for _, name := range p.names {
		if p.ln == nil {
			break
		}
		i := slices.IndexFunc(p.relays, func(r *relay) bool { return r.name == name })
		if i >= 0 {
			next = append(next, p.relays[i])
			continue
		}
		r := &relay{name: name}
		ctx, leave := context.WithCancel(p.ctx)
		r.leave = leave
		next = append(next, r)
		p.start(func() { p.attend(ctx, r) })
	}
	for _, r := range p.relays {
		if !slices.Contains(next, r) {
			r.leave()
		}
	}
	p.relays = next
	if !slices.Equal(old, next) {
		p.start(p.tell) // beside the caller, as it may ask
	}
}

// ChooseRelay waits a moment for one of several relays, for Routes to begin
// with one that works. The port may just have been opened.
func (p *Port) ChooseRelay(limit time.Duration) {
	for deadline := time.Now().Add(limit); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		relays, _ := p.Waits()
		if len(relays) < 2 || slices.ContainsFunc(relays, func(w Waiting) bool { return w.There || !w.Open }) {
			return
		}
	}
}

// stranded reports whether a connection came through a relay at which this
// daemon does not wait any more. Whoever is there could not come again.
func (p *Port) stranded(c net.Conn) bool {
	o, ok := c.(overRelay)
	p.netMu.Lock()
	defer p.netMu.Unlock()
	return ok && !slices.Contains(p.names, o.relay)
}

// Waiting is a relay of this daemon's.
type Waiting struct {
	Name string
	// Open says that it waits there as long as it can, and There that it does.
	Open, There bool
}

// Waits returns the relays of this daemon, and whether they were set at the
// start.
func (p *Port) Waits() (relays []Waiting, set bool) {
	p.netMu.Lock()
	defer p.netMu.Unlock()
	for _, name := range p.names {
		w := Waiting{Name: name}
		for _, r := range p.relays {
			if r.name == name {
				w.Open, w.There = true, r.far.Load() != 0
			}
		}
		relays = append(relays, w)
	}
	return relays, len(p.Options.Relays) > 0
}

// OnWaits has fn called when this daemon begins or ceases to wait at a relay.
func (p *Port) OnWaits(fn func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.told = fn
}

func (p *Port) tell() {
	p.mu.Lock()
	fn, closed := p.told, p.closed
	p.mu.Unlock()
	if fn != nil && !closed {
		fn()
	}
}

// TryRelay finds out whether there is a relay of this name.
func TryRelay(ctx context.Context, name string) error {
	ctx, cancel := context.WithTimeout(ctx, DialLimit)
	defer cancel()
	c, err := openRelay(ctx, name, "/v1/host", "", "")
	if err != nil {
		return err
	}
	defer c.cut()
	c.SetReadLimit(maxRelayWord)
	if w, err := hear(ctx, c.Conn); err != nil || !relayTicket.MatchString(w.Nonce) {
		return errRelay
	}
	return nil
}

// nearest puts the relays that work first, and the quickest of them before the
// others. All of them are ways to this daemon: one that is gone comes back.
func nearest(relays []*relay) []string {
	type at struct {
		name string
		far  int64
	}
	all := make([]at, 0, len(relays))
	for _, r := range relays {
		all = append(all, at{r.name, r.far.Load()})
	}
	slices.SortStableFunc(all, func(a, b at) int {
		switch {
		case a.far == b.far:
			return 0
		case a.far == 0:
			return 1
		case b.far == 0 || a.far < b.far:
			return -1
		}
		return 1
	})
	routes := make([]string, 0, len(all))
	for _, r := range all {
		routes = append(routes, relayScheme+"://"+r.name)
	}
	return routes
}

// attend waits for calls at a relay until ctx is done, and comes back whenever
// the connection breaks.
func (p *Port) attend(ctx context.Context, r *relay) {
	for wait := relayRetry; ; wait = min(2*wait, relayMost) {
		since := time.Now()
		var err error
		guard.Do("waiting at a relay", func() { err = p.await(ctx, r) })
		there := r.far.Swap(0) != 0
		if ctx.Err() != nil {
			return // and wait tells of that
		}
		if there {
			p.tell()
		}
		if time.Since(since) > relaySteady {
			wait = relayRetry
		}
		slog.Debug("not at a relay", "relay", r.name, "err", err, "again", wait)
		select {
		// Not all daemons at once, when it is the relay that was gone.
		case <-time.After(wait/2 + rand.N(wait)):
		case <-ctx.Done():
			return
		}
	}
}

type relayWord struct {
	Nonce string `json:"nonce"`
	Ready bool   `json:"ready"`
	Call  string `json:"call"`
	From  string `json:"from"`
}

func hear(ctx context.Context, c *websocket.Conn) (w relayWord, err error) {
	kind, data, err := c.Read(ctx)
	if err == nil && (kind != websocket.MessageText || json.Unmarshal(data, &w) != nil) {
		err = errRelay
	}
	return w, err
}

// await waits at a relay until the connection breaks.
func (p *Port) await(ctx context.Context, r *relay) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	hello, done := context.WithTimeout(ctx, DialLimit)
	defer done()
	c, err := openRelay(hello, r.name, "/v1/host", "", "")
	if err != nil {
		return err
	}
	defer c.cut()
	c.SetReadLimit(maxRelayWord)
	w, err := hear(hello, c.Conn)
	if err != nil {
		return err
	}
	proof, err := p.Self().prove(r.name, w.Nonce)
	if err != nil {
		return err
	}
	if err := c.Write(hello, websocket.MessageText, proof); err != nil {
		return err
	}
	if w, err = hear(hello, c.Conn); err != nil {
		return err
	}
	if !w.Ready {
		return errRelay
	}
	r.far.Store(int64(time.Hour)) // until it is measured
	slog.Info("waiting at a relay", "relay", r.name)
	p.tell()
	go keep(ctx, c.Conn, relayPong, func(took time.Duration) { r.far.Store(max(1, int64(took))) })

	room := make(chan struct{}, maxRelayCalls)
	for {
		w, err := hear(ctx, c.Conn)
		if err != nil {
			return err
		}
		if !relayTicket.MatchString(w.Call) {
			continue
		}
		select {
		case room <- struct{}{}:
		default:
			continue
		}
		if !p.start(func() {
			defer func() { <-room }()
			guard.Do("a call through a relay", func() { p.answer(r.name, w) })
		}) {
			return net.ErrClosed
		}
	}
}

// prove signs what a relay asks for. The name of the relay is in it, so that
// this one cannot use it at another.
func (i *Identity) prove(relay, nonce string) ([]byte, error) {
	key, ok := i.cert.PrivateKey.(ed25519.PrivateKey)
	if !ok || !relayTicket.MatchString(nonce) {
		return nil, errRelay
	}
	return json.Marshal(struct {
		Key []byte `json:"key"`
		Sig []byte `json:"sig"`
	}{key.Public().(ed25519.PublicKey), ed25519.Sign(key, []byte(relayProof+relay+"\x00"+nonce))})
}

// answer takes a call. From then on it is a connection like any other.
func (p *Port) answer(relay string, w relayWord) {
	ctx, cancel := context.WithTimeout(p.ctx, DialLimit)
	defer cancel()
	c, err := openRelay(ctx, relay, "/v1/answer", "Authorization", "Bearer "+w.Call)
	if err != nil {
		slog.Debug("a call through a relay is lost", "err", err)
		return
	}
	from := "unknown"
	if relayTag.MatchString(w.From) {
		from = w.From
	}
	if s := newStream(c, relayedFrom+from, relay); !p.take(s) {
		s.cut() // so that no more of them are there than calls are answered
	}
}

// relayedFrom begins the address of whoever comes through a relay. The rest is
// the relay's word for where they are, which only tells one from another.
const relayedFrom = "relay-"

type relayAddr string

func (relayAddr) Network() string  { return relayScheme }
func (a relayAddr) String() string { return string(a) + ":0" }

// overRelay is a connection through a relay, with deadlines that can be moved,
// as those of TCP can. Those of websocket.NetConn end the connection.
type overRelay struct {
	net.Conn
	other relayAddr
	relay string
	cut   func()
}

func (o overRelay) RemoteAddr() net.Addr { return o.other }

// Relayed reports whether a connection goes through a relay.
func (l *Link) Relayed() bool {
	c, ok := l.Conn.(*tls.Conn)
	if ok {
		_, ok = c.NetConn().(overRelay)
	}
	return ok
}

func newStream(c relayConn, other, relay string) overRelay {
	near, far := net.Pipe()
	c.SetReadLimit(maxRelayMessage)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		defer cancel()
		buf := make([]byte, maxRelayMessage/2)
		for {
			n, err := far.Read(buf)
			if n > 0 && c.Write(ctx, websocket.MessageBinary, buf[:n]) != nil || err != nil {
				break
			}
		}
		far.Close()
		// What was said last arrives, whatever the relay does then.
		late := time.AfterFunc(relayGoodbye, c.cut)
		_ = c.Close(websocket.StatusNormalClosure, "")
		late.Stop()
		c.cut()
	}()
	go func() {
		defer far.Close() // which ends the other one
		buf := make([]byte, maxRelayMessage/2)
		for {
			kind, r, err := c.Reader(ctx)
			if err != nil || kind != websocket.MessageBinary {
				return
			}
			for err == nil {
				var n int
				n, err = r.Read(buf)
				if n > 0 {
					if _, werr := far.Write(buf[:n]); werr != nil {
						return
					}
				}
			}
		}
	}()
	go keep(ctx, c.Conn, streamPong, func(time.Duration) {})
	return overRelay{Conn: near, other: relayAddr(other), relay: relay, cut: c.cut}
}

// keep has a connection stay open while nothing is said, and ends it when the
// other end is gone.
func keep(ctx context.Context, c *websocket.Conn, pong time.Duration, heard func(time.Duration)) {
	for wait := time.Duration(0); ; wait = relayPing {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		since := time.Now()
		limit, cancel := context.WithTimeout(ctx, pong)
		err := c.Ping(limit)
		cancel()
		if err != nil {
			_ = c.CloseNow()
			return
		}
		heard(time.Since(since))
	}
}

func relayed(from string) bool { return strings.HasPrefix(from, relayedFrom) }
