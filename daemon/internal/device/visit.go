package device

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/peer"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// What two daemons say to each other before the usual protocol. It is not part
// of that. Fields that are not known are ignored, so both can be of different
// versions. What cannot be ignored takes a new number.
const wireVersion = 1

type hello struct {
	Version int             `json:"version"`
	Name    string          `json:"name"`
	OS      protocol.HostOS `json:"os"`
	// Secret is the one of a link, for a device that is not on the list yet.
	Secret string `json:"secret,omitempty"`
}

type welcome struct {
	Name string          `json:"name"`
	OS   protocol.HostOS `json:"os"`
	// Routes are the ways to the device that answers, as they are now.
	Routes []string `json:"routes"`
}

// answer has one of the two. After a welcome the connection goes on as HTTP.
type answer struct {
	Welcome *welcome `json:"welcome,omitempty"`
	Refused refusal  `json:"refused,omitempty"`
}

// refusal says why a device is not let in.
type refusal string

const (
	refusedUsed    refusal = "used"    // the link has let someone in already
	refusedEnded   refusal = "ended"   // the link is not good any more, or never was
	refusedUnknown refusal = "unknown" // not on the list, and came without a link
	refusedVersion refusal = "version"
	refusedFull    refusal = "full"
	refusedFailed  refusal = "failed"
)

// visit is the connection of a device that was let in. From the welcome on it
// is a connection of the server.
type visit struct {
	net.Conn // without the frames
	link     *peer.Link
	id       string
	// ctx ends with the visit. Whatever the device has asked for ends with it.
	ctx    context.Context
	cancel context.CancelFunc
}

func (v *visit) Close() error {
	v.cancel()
	return v.Conn.Close()
}

// cut ends the visit without a goodbye.
func (v *visit) cut() {
	v.cancel()
	v.link.Cut()
}

// visitorKey marks the context of a device's requests. Nobody outside this
// package can make it, and nothing that a client sends ends up in a context.
type visitorKey struct{}

// From returns the device that a request comes from. It is not ok for requests
// that did not come from a device, which have to show the token.
func From(ctx context.Context) (id string, ok bool) {
	id, ok = ctx.Value(visitorKey{}).(string)
	return id, ok
}

// receive serves a device that has connected.
func (m *Manager) receive(g *peer.Guest) {
	var hi hello
	if json.Unmarshal(g.Hello, &hi) != nil {
		return
	}
	stream, err := g.Stream()
	if err != nil {
		return
	}
	v := &visit{Conn: stream, link: g.Link, id: g.ID}
	v.ctx, v.cancel = context.WithCancel(m.ctx)
	defer v.cut()
	defer context.AfterFunc(m.ctx, v.cut)()

	in, why := false, refusedVersion
	if hi.Version == wireVersion {
		in, why = m.letIn(v, hi)
	}
	if !in {
		slog.Info("a device was not let in", "remote", g.RemoteAddr().String(), "key", g.ID, "why", string(why))
		_ = g.WriteFrame(answer{Refused: why})
		return
	}
	defer m.left(v)
	g.Welcome()
	slog.Info("a device has connected", "remote", g.RemoteAddr().String(), "key", g.ID)
	m.changed()
	if g.WriteFrame(answer{Welcome: &welcome{Name: m.Name, OS: thisSystem(), Routes: m.Port.Routes()}}) != nil {
		return
	}
	if v.SetDeadline(time.Time{}) == nil && m.door.take(v) {
		<-v.ctx.Done()
	}
}

// letIn lets a device in or says why not, and tells the clients when it has used
// the link. They hear that before they hear that the link is gone.
func (m *Manager) letIn(v *visit, hi hello) (in bool, why refusal) {
	m.emitMu.Lock()
	defer m.emitMu.Unlock()
	in, joined, why := m.admit(v, hi)
	if in && joined != nil {
		m.emit(protocol.EventDeviceJoined, protocol.DeviceResult{Device: *joined})
	}
	return in, why
}

func (m *Manager) left(v *visit) {
	m.mu.Lock()
	delete(m.visits, v)
	if !m.closed {
		m.seen(protocol.DeviceAllowed, v.id)
	}
	m.mu.Unlock()
	m.changed()
}

// door is a listener whose connections come from devices that were let in.
type door struct {
	in     chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newDoor() *door { return &door{in: make(chan net.Conn), closed: make(chan struct{})} }

// take has the server serve a visit. It reports whether the server did.
func (d *door) take(v *visit) bool {
	select {
	case d.in <- v:
		return true
	case <-v.ctx.Done():
	case <-d.closed:
	}
	return false
}

func (d *door) Accept() (net.Conn, error) {
	select {
	case c := <-d.in:
		return c, nil
	case <-d.closed:
		return nil, net.ErrClosed
	}
}

func (d *door) Close() error {
	d.once.Do(func() { close(d.closed) })
	return nil
}

func (d *door) Addr() net.Addr { return &net.TCPAddr{} }
