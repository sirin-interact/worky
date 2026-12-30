package device

import (
	"cmp"
	"context"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"time"

	"github.com/coder/websocket"

	"github.com/sirin-interact/worky/daemon/internal/peer"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

const (
	// How long it may take until a device has said whether it lets this one in.
	// The app waits a little longer than that.
	reachLimit = 10 * time.Second
	// The most that a device may answer.
	maxAnswer = 16 << 10
	// How long to wait before a device that hung up is asked once more.
	againAfter = 300 * time.Millisecond
)

// What is wrong between two devices. The app has its own words for these.
func unreachable() *protocol.Error {
	return protocol.Errorf(protocol.ErrUnavailable, "the device does not answer")
}

func tooOld() *protocol.Error {
	return protocol.Errorf(protocol.ErrUnsupportedProtocol, "the workyd of the device is too old")
}

// explain puts a refusal into words. What the device itself says is not shown.
func (why refusal) explain() *protocol.Error {
	switch why {
	case refusedUsed:
		return protocol.Errorf(protocol.ErrPermissionDenied, "the link has been used")
	case refusedEnded:
		return protocol.Errorf(protocol.ErrPermissionDenied, "the link has ended")
	case refusedUnknown:
		return protocol.Errorf(protocol.ErrPermissionDenied, "the device does not let this one in")
	case refusedVersion:
		return tooOld()
	case refusedFull:
		return protocol.Errorf(protocol.ErrLimit, "the device lets in as many as it can")
	}
	return protocol.Errorf(protocol.ErrIO, "the device could not save it")
}

// reach connects to a device and has it let this one in.
func (m *Manager) reach(ctx context.Context, key string, routes []string, secret string) (*peer.Link, *welcome, *protocol.Error) {
	ctx, cancel := context.WithTimeout(ctx, reachLimit)
	defer cancel()
	defer context.AfterFunc(m.ctx, cancel)()
	for again := false; ; again = true {
		l, err := m.Port.Self().Dial(ctx, key, routes)
		if err != nil {
			slog.Debug("a device does not answer", "key", key, "err", err)
			return nil, nil, unreachable()
		}
		stop := context.AfterFunc(ctx, l.Cut)
		err = l.WriteFrame(map[peer.Kind]hello{peer.Devices: {Version: wireVersion, Name: m.Name, OS: thisSystem(), Secret: secret}})
		var a answer
		if err == nil {
			err = l.ReadFrame(&a, maxAnswer, reachLimit)
		}
		if !stop() {
			return nil, nil, unreachable()
		}
		switch {
		case err != nil:
			// It has the right key and hung up. A workyd that does not know what a
			// device is does that, and so does one that is just about to end. That
			// one is not there a moment later.
			l.Cut()
			if again {
				return nil, nil, tooOld()
			}
			select {
			case <-time.After(againAfter):
			case <-ctx.Done():
				return nil, nil, unreachable()
			}
			continue
		case a.Welcome == nil:
			l.Close()
			return nil, nil, a.Refused.explain()
		}
		a.Welcome.Routes = peer.CleanRoutes(a.Welcome.Routes)
		a.Welcome.OS = system(a.Welcome.OS)
		return l, a.Welcome, nil
	}
}

// Connect uses a link. The device it leads to is on the list from then on.
func (m *Manager) Connect(ctx context.Context, p protocol.DeviceLinkParams) (protocol.DeviceResult, *protocol.Error) {
	var none protocol.DeviceResult
	inv, perr := parseLink(p.Link)
	if perr != nil {
		return none, perr
	}
	if err := m.Port.Identify(); err != nil {
		return none, protocol.Errorf(protocol.ErrIO, "%v", err)
	}
	if inv.Key == m.Port.ID() {
		return none, protocol.Errorf(protocol.ErrInvalidRequest, "the link leads to this device itself")
	}
	m.mu.Lock()
	full := find(m.lists.Known, inv.Key) < 0 && len(m.lists.Known) >= maxDevices
	m.mu.Unlock()
	if full {
		return none, protocol.Errorf(protocol.ErrLimit, "%d devices are the most", maxDevices)
	}
	l, w, perr := m.reach(ctx, inv.Key, inv.Routes, inv.Secret)
	if perr != nil {
		return none, perr
	}
	l.Close()

	m.mu.Lock()
	next := m.lists.clone()
	at := find(next.Known, inv.Key)
	if at < 0 {
		at = len(next.Known)
		name := cmp.Or(peer.Shorten(w.Name, maxName), inv.Name, "?")
		next.Known = append(next.Known, record{ID: inv.Key, Name: name, AddedAt: stamp(time.Now())})
	}
	next.Known[at].take(w, inv.Routes)
	err := m.save(next)
	d := m.describe(next.Known[at], protocol.DeviceKnown)
	m.mu.Unlock()
	if err != nil {
		return none, protocol.Errorf(protocol.ErrIO, "%v", err)
	}
	m.changed()
	return protocol.DeviceResult{Device: d}, nil
}

// take notes what a device says about itself. It may be found elsewhere the
// next time.
func (r *record) take(w *welcome, routes []string) {
	if len(w.Routes) > 0 {
		routes = w.Routes
	}
	r.OS, r.Routes, r.SeenAt = w.OS, routes, stamp(time.Now())
}

// Call is a connection to a device, for the usual protocol.
type Call struct {
	WS   *websocket.Conn
	m    *Manager
	id   string
	link *peer.Link
}

// End ends the connection.
func (c *Call) End() {
	_ = c.WS.CloseNow()
	c.link.Cut()
	c.m.mu.Lock()
	delete(c.m.calls, c)
	closed := c.m.closed
	if !closed {
		c.m.seen(protocol.DeviceKnown, c.id)
	}
	c.m.mu.Unlock()
	if !closed {
		c.m.changed()
	}
}

// Dial connects to a device on the list. The connection outlives ctx.
func (m *Manager) Dial(ctx context.Context, id string) (*Call, *protocol.Error) {
	m.mu.Lock()
	at := find(m.lists.Known, id)
	var routes []string
	if at >= 0 {
		routes = m.lists.Known[at].Routes
	}
	m.mu.Unlock()
	if at < 0 || m.Port.Self() == nil {
		return nil, noDevice(id)
	}
	ctx, cancel := context.WithTimeout(ctx, reachLimit)
	defer cancel()
	l, w, perr := m.reach(ctx, id, routes, "")
	if perr != nil {
		return nil, perr
	}
	c := &Call{m: m, id: id, link: l}
	if c.WS, perr = upgrade(ctx, l); perr != nil {
		l.Cut()
		return nil, perr
	}

	m.mu.Lock()
	next := m.lists.clone()
	if at = find(next.Known, id); at < 0 || m.closed {
		// It was removed while this went on.
		m.mu.Unlock()
		_ = c.WS.CloseNow()
		return nil, noDevice(id)
	}
	old := next.Known[at]
	next.Known[at].take(w, old.Routes)
	if now := next.Known[at]; slices.Equal(now.Routes, old.Routes) && now.OS == old.OS {
		m.lists = next
	} else if err := m.save(next); err != nil {
		slog.Warn("where a device is could not be saved", "err", err)
	}
	m.calls[c] = struct{}{}
	m.mu.Unlock()
	m.changed()
	return c, nil
}

// upgrade begins the usual protocol on a connection that was let in.
func upgrade(ctx context.Context, l *peer.Link) (*websocket.Conn, *protocol.Error) {
	stream, err := l.Stream()
	if err != nil {
		return nil, unreachable()
	}
	ws, _, err := websocket.Dial(ctx, "ws://device/v1/ws", &websocket.DialOptions{
		HTTPClient: &http.Client{
			// There is one connection, and it leads to that device.
			Transport: &http.Transport{
				DialContext:            func(context.Context, string, string) (net.Conn, error) { return stream, nil },
				MaxResponseHeaderBytes: maxAnswer,
			},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		slog.Debug("a device does not go on", "err", err)
		return nil, unreachable()
	}
	return ws, nil
}
