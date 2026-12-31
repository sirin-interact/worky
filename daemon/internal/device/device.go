// Package device lets a user's other computers work with this one, and this
// one with them.
//
// The daemon of the one connects to the daemon of the other, over package peer,
// and then speaks the same protocol as the app does. A device comes in by its
// key, which got onto the list here with a link: it leads to this computer,
// is good for one device, and not for long.
//
// Whoever is let in can do anything on this machine that its user can. So there
// are few ways in, and each of them is in Manager.admit.
package device

import (
	"cmp"
	"context"
	"log/slog"
	"net"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/peer"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/qr"
	"github.com/sirin-interact/worky/daemon/internal/statefile"
)

const (
	// The most devices on either list.
	maxDevices = 32
	// How many links that were used or have ended are remembered, to say which
	// of the two it was.
	maxSpent = 32
	// How long a link waits for a relay that works. It has room for one.
	relayTime = 3 * time.Second
	// The least time between two notes on disk of when a device was seen.
	seenGap = 10 * time.Minute
)

var (
	// How long a link is good. Tests lower it.
	linkFor = 10 * time.Minute
	// How long the port stays open for a device that was connected when it was
	// removed. It tries again right away, and is told that it is not let in
	// any more. Otherwise it would look as if this one was gone.
	lastWord = 10 * time.Second
)

// Options configures a Manager.
type Options struct {
	// File keeps the lists of devices.
	File string
	// Port is where devices reach this one. It has this daemon's key.
	Port *peer.Port
	// Name is what others see this device as. Without one it is the hostname.
	Name string
}

// record is what is kept of a device.
type record struct {
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	OS      protocol.HostOS `json:"os,omitempty"`
	AddedAt string          `json:"addedAt"`
	SeenAt  string          `json:"seenAt"`
	// Routes are the ways to a device that this one connects to.
	Routes []string `json:"routes,omitempty"`
}

// lists is what is on disk.
type lists struct {
	Allowed []record `json:"allowed"`
	Known   []record `json:"known"`
}

func (l *lists) side(side protocol.DeviceSide) *[]record {
	if side == protocol.DeviceAllowed {
		return &l.Allowed
	}
	return &l.Known
}

func (l lists) clone() lists {
	return lists{Allowed: slices.Clone(l.Allowed), Known: slices.Clone(l.Known)}
}

func find(records []record, id string) int {
	return slices.IndexFunc(records, func(r record) bool { return r.ID == id })
}

// offer is the link that is good at the moment. It is in memory only.
type offer struct {
	secret string
	link   string
	until  time.Time
	timer  *time.Timer
}

// over reports whether an offer has ended. A machine that slept has a clock
// that stood still, and one whose time was set has another that jumped. The
// first of them to say so counts.
func (o *offer) over(now time.Time) bool {
	return !now.Before(o.until) || !now.Round(0).Before(o.until.Round(0))
}

// spent is a link that is good for nothing any more.
type spent struct {
	secret string
	why    refusal
}

// Manager owns the lists of devices, and the connections with them.
type Manager struct {
	Options
	ctx    context.Context
	cancel context.CancelFunc
	work   sync.WaitGroup
	// door takes the connections of devices that were let in to the server.
	door *door

	// portMu is held while the port is opened or given up.
	portMu sync.Mutex
	// linkMu is held while a link is made.
	linkMu sync.Mutex
	// relayMu is held while the relays are changed.
	relayMu sync.Mutex
	// emitMu is held while an event is sent, so subscribers get events in the
	// order things happened.
	emitMu sync.Mutex

	mu      sync.Mutex
	closed  bool
	lists   lists
	noted   time.Time // when the lists were last written
	offer   *offer
	spent   []spent
	linger  *time.Timer         // while the port is open for a last word
	visits  map[*visit]struct{} // devices that are connected to this one
	calls   map[*Call]struct{}  // connections of this one to devices
	subs    map[uint64]func(event string, data any)
	nextSub uint64
}

// Open returns a Manager with the lists in the options' file. No device gets in
// before Start.
func Open(o Options) (*Manager, error) {
	saved, err := statefile.Load[lists](o.File)
	if err != nil {
		return nil, err
	}
	if o.Name == "" {
		o.Name, _ = os.Hostname()
		o.Name = strings.TrimSuffix(o.Name, ".local")
	}
	o.Name = cmp.Or(peer.Shorten(o.Name, maxName), "?")
	m := &Manager{
		Options: o, lists: saved, door: newDoor(),
		visits: make(map[*visit]struct{}), calls: make(map[*Call]struct{}), subs: make(map[uint64]func(string, any)),
	}
	m.ctx, m.cancel = context.WithCancel(context.Background())
	return m, nil
}

// Start lets the devices in. handler answers them: their requests come with a
// context that From knows.
func (m *Manager) Start(handler http.Handler) {
	server := &http.Server{
		Handler: handler,
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			v := c.(*visit)
			ctx, cancel := context.WithCancel(context.WithValue(ctx, visitorKey{}, v.id))
			context.AfterFunc(v.ctx, cancel)
			return ctx
		},
		// These end with the handshake of a WebSocket.
		ReadTimeout:    10 * time.Second,
		IdleTimeout:    10 * time.Second,
		MaxHeaderBytes: 16 << 10,
	}
	m.work.Go(func() { _ = server.Serve(m.door) })
	context.AfterFunc(m.ctx, func() { server.Close() })
	m.Port.Serve(peer.Devices, func(g *peer.Guest) { m.within(func() { m.receive(g) }) })
	m.Port.OnWaits(func() { m.within(m.changed) })
	if err := m.settle(); err != nil {
		slog.Error("the devices of this one's user cannot reach it", "err", err)
	}
}

// Close ends the connections, both ways, and the link.
func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	m.endOffer(refusedEnded)
	if m.linger != nil {
		m.linger.Stop()
	}
	m.mu.Unlock()
	m.cancel()
	m.door.Close()
	m.work.Wait()
	m.mu.Lock()
	defer m.mu.Unlock()
	for c := range m.calls {
		c.link.Cut()
	}
	if err := m.save(m.lists); err != nil {
		slog.Warn("when devices were seen could not be saved", "err", err)
	}
}

// within runs fn, which started elsewhere, as part of the Manager's own work.
// It does nothing once the Manager is being closed.
func (m *Manager) within(fn func()) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.work.Add(1)
	m.mu.Unlock()
	defer m.work.Done()
	fn()
}

// save writes the lists to disk, and goes on with them when that worked. The
// caller holds m.mu.
func (m *Manager) save(next lists) error {
	if len(next.Allowed)+len(next.Known)+len(m.lists.Allowed)+len(m.lists.Known) > 0 {
		if err := statefile.Write(m.File, next); err != nil {
			return err
		}
	}
	m.lists, m.noted = next, time.Now()
	return nil
}

// settle has the port open while a device may come in, and gives it up
// otherwise. The caller holds no lock.
func (m *Manager) settle() error {
	m.portMu.Lock()
	defer m.portMu.Unlock()
	m.mu.Lock()
	last := m.linger != nil && !m.closed
	m.mu.Unlock()
	if last || m.Busy() {
		return m.Port.Open(peer.Devices)
	}
	m.Port.Rest(peer.Devices)
	return nil
}

// Busy reports whether another device may need this daemon, though its own user
// does not: there is one that may come in.
func (m *Manager) Busy() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.closed && (len(m.lists.Allowed) > 0 || m.offer != nil)
}

// Subscribe calls fn for every event until the returned function is called.
// fn must not block.
func (m *Manager) Subscribe(fn func(event string, data any)) (unsubscribe func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.nextSub
	m.nextSub++
	m.subs[id] = fn
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.subs, id)
	}
}

func (m *Manager) emit(event string, data any) {
	m.mu.Lock()
	subs := make([]func(string, any), 0, len(m.subs))
	for _, fn := range m.subs {
		subs = append(subs, fn)
	}
	m.mu.Unlock()
	for _, fn := range subs {
		fn(event, data)
	}
}

// changed tells the clients what the lists are now. The caller holds no lock.
func (m *Manager) changed() {
	m.emitMu.Lock()
	defer m.emitMu.Unlock()
	m.emit(protocol.EventDeviceChanged, m.List())
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// describe says what there is to know about a device. The caller holds m.mu.
func (m *Manager) describe(r record, side protocol.DeviceSide) protocol.Device {
	d := protocol.Device{ID: r.ID, Name: r.Name, OS: r.OS, AddedAt: r.AddedAt, SeenAt: r.SeenAt}
	direct := false
	count := func(id string, link *peer.Link) {
		if id == r.ID {
			d.Connected, direct = true, direct || !link.Relayed()
		}
	}
	if side == protocol.DeviceAllowed {
		for v := range m.visits {
			count(v.id, v.link)
		}
	} else {
		for c := range m.calls {
			count(c.id, c.link)
		}
	}
	d.Relayed = d.Connected && !direct
	return d
}

// List returns the devices of both sides.
func (m *Manager) List() protocol.DeviceListResult {
	relays, set := m.Port.Waits()
	m.mu.Lock()
	defer m.mu.Unlock()
	out := protocol.DeviceListResult{Known: []protocol.Device{}, Allowed: []protocol.Device{}, Relays: []protocol.DeviceRelay{}, RelaysSet: set}
	for _, r := range relays {
		state := protocol.RelayIdle
		if r.There {
			state = protocol.RelayConnected
		} else if r.Open {
			state = protocol.RelayConnecting
		}
		out.Relays = append(out.Relays, protocol.DeviceRelay{Name: r.Name, State: state})
	}
	for _, r := range m.lists.Known {
		out.Known = append(out.Known, m.describe(r, protocol.DeviceKnown))
	}
	for _, r := range m.lists.Allowed {
		out.Allowed = append(out.Allowed, m.describe(r, protocol.DeviceAllowed))
	}
	if m.offer != nil && !m.offer.over(time.Now()) {
		out.LinkUntil = expiry(m.offer.until)
	}
	return out
}

// expiry names the end of a link so finely that no other has the same.
func expiry(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// Link makes a link that lets one device in. The one before ends with it.
func (m *Manager) Link() (protocol.DeviceLinkResult, *protocol.Error) {
	m.linkMu.Lock()
	defer m.linkMu.Unlock()
	var none protocol.DeviceLinkResult
	if err := m.Port.Identify(); err != nil {
		return none, protocol.Errorf(protocol.ErrIO, "%v", err)
	}
	now := time.Now()
	next := &offer{secret: peer.NewSecret(), until: now.Add(linkFor)}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return none, protocol.Errorf(protocol.ErrUnavailable, "workyd is stopping")
	}
	if len(m.lists.Allowed) >= maxDevices {
		m.mu.Unlock()
		return none, protocol.Errorf(protocol.ErrLimit, "%d devices are the most", maxDevices)
	}
	m.endOffer(refusedEnded)
	m.offer = next
	m.mu.Unlock()
	defer m.changed()

	perr := func() *protocol.Error {
		if err := m.settle(); err != nil {
			return protocol.Errorf(protocol.ErrIO, "%v", err)
		}
		m.Port.ChooseRelay(relayTime)
		routes := m.Port.Routes()
		if len(routes) == 0 {
			return protocol.Errorf(protocol.ErrUnavailable, "this device is in no network that others could reach it over")
		}
		link := invitation{Version: 1, Key: m.Port.ID(), Secret: next.secret, Name: m.Name, Routes: routes}.link()
		m.mu.Lock()
		defer m.mu.Unlock()
		next.link = link
		if m.offer == next {
			next.timer = time.AfterFunc(time.Until(next.until), func() { m.end(next) })
		}
		return nil
	}()
	if perr != nil {
		m.end(next)
		return none, perr
	}
	code, err := qr.Encode(next.link)
	if err != nil {
		m.end(next)
		return none, protocol.Errorf(protocol.ErrInternal, "%v", err)
	}
	return protocol.DeviceLinkResult{Link: next.link, ExpiresAt: expiry(next.until), QR: code.Rows()}, nil
}

// SetRelays has this device wait at these relays, and at no other. One that is
// new has to answer.
func (m *Manager) SetRelays(ctx context.Context, p protocol.DeviceRelaysParams) *protocol.Error {
	m.relayMu.Lock()
	defer m.relayMu.Unlock()
	now, set := m.Port.Waits()
	if set {
		return protocol.Errorf(protocol.ErrConflict, "%v", peer.ErrRelaysSet)
	}
	if len(p.Relays) > peer.MaxRelays {
		return protocol.Errorf(protocol.ErrLimit, "%d relays are the most", peer.MaxRelays)
	}
	if err := peer.CheckRelays(p.Relays); err != nil {
		return protocol.Errorf(protocol.ErrInvalidRequest, "%v", err)
	}
	for _, name := range p.Relays {
		if slices.ContainsFunc(now, func(w peer.Waiting) bool { return w.Name == name }) {
			continue
		}
		if err := peer.TryRelay(ctx, name); err != nil {
			slog.Info("a relay does not answer", "relay", name, "err", err)
			return protocol.Errorf(protocol.ErrUnavailable, "the relay does not answer")
		}
	}
	if err := m.Port.SetRelays(p.Relays); err != nil {
		return protocol.Errorf(protocol.ErrIO, "%v", err)
	}
	m.changed()
	return nil
}

// Unlink ends a link that nobody has used. One that has taken its place stays.
func (m *Manager) Unlink(p protocol.DeviceLinkParams) *protocol.Error {
	m.mu.Lock()
	o := m.offer
	if o != nil && !peer.Equal(o.link, p.Link) {
		o = nil
	}
	m.mu.Unlock()
	if o != nil {
		m.end(o)
	}
	return nil
}

// end ends one offer, unless it has ended already.
func (m *Manager) end(o *offer) {
	m.mu.Lock()
	current := m.offer == o
	if current {
		m.endOffer(refusedEnded)
	}
	m.mu.Unlock()
	if current {
		_ = m.settle() // it only closes
		m.changed()
	}
}

// endOffer makes the link useless, and remembers why. The caller holds m.mu.
func (m *Manager) endOffer(why refusal) {
	o := m.offer
	if o == nil {
		return
	}
	if o.timer != nil {
		o.timer.Stop()
	}
	m.offer = nil
	m.spent = append(m.spent, spent{o.secret, why})
	if extra := len(m.spent) - maxSpent; extra > 0 {
		m.spent = slices.Delete(m.spent, 0, extra)
	}
}

// admit lets a device in whose key is on the list, or that has the secret of
// the link. That secret is used up then, and joined is the device. There is no
// other way in.
func (m *Manager) admit(v *visit, hi hello) (in bool, joined *protocol.Device, why refusal) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return false, nil, refusedFailed
	}
	now := time.Now()
	at := find(m.lists.Allowed, v.id)
	offered := m.offer != nil && !m.offer.over(now) && peer.Equal(hi.Secret, m.offer.secret)
	if at < 0 && !offered {
		return false, nil, m.whyNot(hi.Secret)
	}
	next := m.lists.clone()
	if at < 0 {
		if len(next.Allowed) >= maxDevices {
			return false, nil, refusedFull
		}
		at = len(next.Allowed)
		next.Allowed = append(next.Allowed, record{ID: v.id, Name: cmp.Or(peer.Shorten(hi.Name, maxName), "?"), AddedAt: stamp(now)})
	}
	next.Allowed[at].OS, next.Allowed[at].SeenAt = system(hi.OS), stamp(now)
	// One that is new has to be on disk before it hears that it is in.
	if offered {
		if err := m.save(next); err != nil {
			slog.Error("a device could not be saved, and is not let in", "err", err)
			return false, nil, refusedFailed
		}
		m.endOffer(refusedUsed)
	} else {
		m.lists = next
	}
	m.visits[v] = struct{}{}
	if offered {
		d := m.describe(next.Allowed[at], protocol.DeviceAllowed)
		joined = &d
	}
	return true, joined, ""
}

// whyNot says what is wrong with a secret. The caller holds m.mu.
func (m *Manager) whyNot(secret string) refusal {
	if secret == "" {
		return refusedUnknown
	}
	why := refusedEnded
	for _, s := range m.spent {
		if peer.Equal(secret, s.secret) {
			why = s.why
		}
	}
	return why
}

// system returns what a device says it runs on, if that is one there is.
func system(os protocol.HostOS) protocol.HostOS {
	switch os {
	case protocol.Windows, protocol.Linux, protocol.Darwin:
		return os
	}
	return ""
}

// seen notes that a device was connected until now. The caller holds m.mu.
func (m *Manager) seen(side protocol.DeviceSide, id string) {
	next := m.lists.clone()
	records := *next.side(side)
	at := find(records, id)
	if at < 0 {
		return
	}
	records[at].SeenAt = stamp(time.Now())
	if time.Since(m.noted) < seenGap {
		m.lists = next // Close writes it
		return
	}
	if err := m.save(next); err != nil {
		slog.Warn("when a device was seen could not be saved", "err", err)
	}
}

// Rename gives a device another name, for this machine only.
func (m *Manager) Rename(p protocol.DeviceRenameParams) *protocol.Error {
	name := peer.Shorten(p.Name, maxName)
	if name == "" {
		return protocol.Errorf(protocol.ErrInvalidRequest, "a device needs a name")
	}
	m.mu.Lock()
	next := m.lists.clone()
	records := *next.side(p.Side)
	at := find(records, p.DeviceID)
	if at < 0 {
		m.mu.Unlock()
		return noDevice(p.DeviceID)
	}
	records[at].Name = name
	err := m.save(next)
	m.mu.Unlock()
	if err != nil {
		return protocol.Errorf(protocol.ErrIO, "%v", err)
	}
	m.changed()
	return nil
}

func noDevice(id string) *protocol.Error {
	return protocol.Errorf(protocol.ErrNotFound, "no device %q", peer.Shorten(id, 60))
}

// Remove takes a device off one of the lists, and ends its connections. A
// device that may not come in any more is out at once, also when that cannot be
// written down.
func (m *Manager) Remove(p protocol.DeviceRemoveParams) *protocol.Error {
	if p.Side != protocol.DeviceAllowed && p.Side != protocol.DeviceKnown {
		return protocol.Errorf(protocol.ErrInvalidRequest, "a device is on the side known or allowed")
	}
	m.mu.Lock()
	next := m.lists.clone()
	records := next.side(p.Side)
	at := find(*records, p.DeviceID)
	if at < 0 {
		m.mu.Unlock()
		return noDevice(p.DeviceID)
	}
	*records = slices.Delete(*records, at, at+1)
	err := m.save(next)
	m.lists = next
	if p.Side == protocol.DeviceAllowed {
		// With all of this machine at hand, it could have got hold of a link.
		m.endOffer(refusedEnded)
		for v := range m.visits {
			if v.id == p.DeviceID {
				v.cut()
				m.stay()
			}
		}
	} else {
		for c := range m.calls {
			if c.id == p.DeviceID {
				c.link.Cut()
			}
		}
	}
	m.mu.Unlock()
	_ = m.settle() // it only closes
	m.changed()
	if err != nil {
		return protocol.Errorf(protocol.ErrIO, "the device is removed until workyd starts again, as that could not be saved: %v", err)
	}
	return nil
}

// stay keeps the port open for the last word. The caller holds m.mu.
func (m *Manager) stay() {
	if m.linger != nil {
		m.linger.Stop()
	}
	var timer *time.Timer
	timer = time.AfterFunc(lastWord, func() {
		m.mu.Lock()
		if m.linger == timer {
			m.linger = nil
		}
		m.mu.Unlock()
		_ = m.settle() // it only closes
	})
	m.linger = timer
}

func thisSystem() protocol.HostOS { return protocol.HostOS(runtime.GOOS) }
