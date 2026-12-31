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
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/sirin-interact/worky/daemon/internal/guard"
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
)

// CheckRelay reports whether a relay can have this name. An address cannot: its
// certificate is for a name.
func CheckRelay(name string) error {
	if len(name) > 100 || !relayName.MatchString(name) {
		return fmt.Errorf("%q is not the host name of a relay", name)
	}
	return nil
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

func openRelay(ctx context.Context, name, path, header, value string) (*websocket.Conn, error) {
	if err := CheckRelay(name); err != nil {
		return nil, err
	}
	h := http.Header{"User-Agent": {"Worky"}}
	if header != "" {
		h.Set(header, value)
	}
	c, resp, err := websocket.Dial(ctx, relayURL(name)+path, &websocket.DialOptions{HTTPClient: relayClient, HTTPHeader: h})
	if err != nil {
		if resp != nil {
			return nil, fmt.Errorf("the relay %s answers %s", name, resp.Status)
		}
		return nil, fmt.Errorf("the relay %s: %w", name, err)
	}
	return c, nil
}

// dialRelay calls the daemon with a key through a relay.
func dialRelay(ctx context.Context, name, key string) (net.Conn, error) {
	c, err := openRelay(ctx, name, "/v1/call", "Worky-To", key)
	if err != nil {
		return nil, err
	}
	return newStream(c, name), nil
}

// ThroughRelay reports whether a route leads through a relay.
func ThroughRelay(route string) bool { return strings.HasPrefix(route, relayScheme+"://") }

// relay is one that this daemon waits at.
type relay struct {
	name string
	// far is how long an answer from it takes, or 0 while there is no
	// connection.
	far atomic.Int64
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
		r.far.Store(0)
		if ctx.Err() != nil {
			return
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
	defer c.CloseNow()
	c.SetReadLimit(maxRelayWord)
	w, err := hear(hello, c)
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
	if w, err = hear(hello, c); err != nil {
		return err
	}
	if !w.Ready {
		return errRelay
	}
	r.far.Store(int64(time.Hour)) // until it is measured
	slog.Info("waiting at a relay", "relay", r.name)
	go keep(ctx, c, relayPong, func(took time.Duration) { r.far.Store(max(1, int64(took))) })

	room := make(chan struct{}, maxRelayCalls)
	for {
		w, err := hear(ctx, c)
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
	p.take(newStream(c, relayedFrom+from))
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
}

func (o overRelay) RemoteAddr() net.Addr { return o.other }

func newStream(c *websocket.Conn, other string) net.Conn {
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
		_ = c.Close(websocket.StatusNormalClosure, "")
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
	go keep(ctx, c, streamPong, func(time.Duration) {})
	return overRelay{near, relayAddr(other)}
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
