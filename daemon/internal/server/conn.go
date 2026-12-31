package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/sirin-interact/worky/daemon/internal/auth"
	"github.com/sirin-interact/worky/daemon/internal/device"
	"github.com/sirin-interact/worky/daemon/internal/files"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/session"
)

const (
	writeTimeout   = 30 * time.Second
	pingInterval   = 30 * time.Second
	maxJSONMessage = 1 << 20
	// The most a client may send before it has shown the token.
	maxHello = 16 << 10
	// A client that lets this many control messages pile up is dropped.
	controlQueue = 1024
	// How many requests of one client run beside its read loop at a time,
	// and how many more may wait their turn before the client is told it is
	// asking too much.
	maxBackground = 16
	maxWaiting    = 256
	// The most that is kept of what is typed into a session while it starts
	// again.
	maxEarly = 64 << 10
)

// early is what a client typed into a session that is about to start again.
type early struct {
	starts int
	input  [][]byte
	size   int
}

// outgoing is a JSON message on its way to the client.
type outgoing struct {
	data []byte
	// then, when set, runs in the writer once data has been written.
	then func()
}

// conn is one client connection.
type conn struct {
	uploads files.Uploads
	agents  agentConn // see agent.go
	srv     *server
	ws      *websocket.Conn
	ctx     context.Context
	cancel  context.CancelFunc

	remote    string // where the client is, for the log
	byKey     bool   // a device that was let in by its key, and shows no token
	own       bool   // an app or a command on this machine
	clientID  string
	runListen atomic.Bool
	runHints  map[string]int64 // latest seq while a hint is queued, under mu

	control chan outgoing // JSON messages waiting to be sent
	wake    chan struct{} // signals that a channel may have a frame to send

	mu          sync.Mutex
	channels    map[uint32]*channel
	order       []*channel // active channels, in round-robin order for the writer
	turn        int
	nextChannel uint32
	watching    map[*session.Session]int
	early       map[string]*early     // by the ID of the session
	watches     map[uint32]*dirWatch  // nil once the connection is over
	trees       map[uint32]*treeWatch // nil once the connection is over
	nextWatch   uint32

	// lastLook is the last search for folders. Only the read loop has it.
	lastLook *looking

	// slots holds one entry for each request running beside the read loop,
	// and waiting counts those together with the ones that wait for a slot.
	// Requests about sessions have slots of their own.
	slots        chan struct{}
	sessionSlots chan struct{}
	waiting      atomic.Int32
}

func (s *server) serveWebSocket(w http.ResponseWriter, r *http.Request) {
	if !s.originAllowed(r) {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return
	}
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		// The origin was checked above, against this server's own list.
		InsecureSkipVerify: true,
		CompressionMode:    websocket.CompressionDisabled,
	})
	if err != nil {
		return
	}
	ws.SetReadLimit(maxHello)

	ctx, cancel := context.WithCancel(r.Context())
	_, byKey := device.From(r.Context())
	c := &conn{
		srv:      s,
		ws:       ws,
		remote:   r.RemoteAddr,
		byKey:    byKey,
		own:      !byKey && fromHere(r),
		ctx:      ctx,
		cancel:   cancel,
		control:  make(chan outgoing, controlQueue),
		wake:     make(chan struct{}, 1),
		channels: make(map[uint32]*channel),
		watching: make(map[*session.Session]int),
		watches:  make(map[uint32]*dirWatch),
		trees:    make(map[uint32]*treeWatch),
		slots:    make(chan struct{}, maxBackground),

		sessionSlots: make(chan struct{}, maxBackground),
	}
	c.serve()
}

func (c *conn) serve() {
	defer c.ws.CloseNow()
	defer c.cancel()

	if !c.handshake() {
		return
	}
	c.ws.SetReadLimit(maxJSONMessage)

	forward := func(event string, data any) {
		c.send(protocol.Event{Event: event, Data: mustMarshal(data)})
	}
	defer c.srv.Sessions.Subscribe(forward)()
	defer c.srv.Projects.Subscribe(forward)()
	if c.srv.Accounts != nil {
		defer c.srv.Accounts.Subscribe(forward)()
	}
	if c.srv.Teams != nil {
		defer c.srv.Teams.Subscribe(forward)()
	}
	if c.srv.Devices != nil && c.own {
		defer c.srv.Devices.Subscribe(forward)()
	}
	if c.srv.Runs != nil {
		c.runHints = make(map[string]int64)
		defer c.srv.Runs.Subscribe(c.runChanged)()
	}
	defer c.detachAll()
	defer c.unwatchAll()
	defer c.closeAgents()

	go c.writeLoop()
	go c.pingLoop()
	c.readLoop()
}

// closeWith ends the connection with a protocol close code.
func (c *conn) closeWith(code int, reason string) {
	_ = c.ws.Close(websocket.StatusCode(code), reason)
}

// handshake reads the hello request and answers it. It reports whether the
// connection may go on.
func (c *conn) handshake() bool {
	// A read whose context expires drops the connection with no close code,
	// so the wait for hello is ended by closing instead.
	timer := time.AfterFunc(c.srv.HelloTimeout, func() {
		c.closeWith(protocol.CloseProtocolViolation, "no hello")
	})
	typ, data, err := c.ws.Read(c.ctx)
	if !timer.Stop() || err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(c.ctx, writeTimeout)
	defer cancel()

	var req protocol.Request
	if typ != websocket.MessageText || json.Unmarshal(data, &req) != nil || req.Method != protocol.MethodHello {
		c.closeWith(protocol.CloseProtocolViolation, "the first message must be hello")
		return false
	}

	reject := func(closeCode int, perr *protocol.Error) bool {
		_ = c.ws.Write(ctx, websocket.MessageText, mustMarshal(protocol.Response{ID: req.ID, Error: perr}))
		c.closeWith(closeCode, string(perr.Code))
		return false
	}

	var params protocol.HelloParams
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return reject(protocol.CloseProtocolViolation, &protocol.Error{
			Code: protocol.ErrInvalidRequest, Message: "malformed hello",
		})
	}
	if !c.byKey && !auth.Equal(params.Token, c.srv.Token) {
		slog.Warn("a client came with a wrong token", "remote", c.remote)
		return reject(protocol.CloseUnauthorized, &protocol.Error{
			Code: protocol.ErrUnauthorized, Message: "wrong token",
		})
	}
	version, ok := protocol.Negotiate(params.Protocol, protocol.Supported)
	if !ok {
		return reject(protocol.CloseProtocolViolation, &protocol.Error{
			Code:    protocol.ErrUnsupportedProtocol,
			Message: "no protocol version in common",
			Data:    mustMarshal(protocol.Supported),
		})
	}

	c.clientID = session.NewClientID()
	hostname, _ := os.Hostname()
	result := protocol.HelloResult{
		Protocol:     version,
		ClientID:     c.clientID,
		Daemon:       protocol.Program{Name: "workyd", Version: c.srv.Version},
		Host:         protocol.Host{Hostname: hostname, OS: protocol.HostOS(runtime.GOOS)},
		Capabilities: append(slices.Clone(protocol.DesktopMethods), protocol.TaskOptionsV1, protocol.TaskFilesV1, protocol.MethodSessionAnswer),
		TaskAgents:   session.TaskAgents(),
	}
	result.Capabilities = append(result.Capabilities, protocol.FolderMethods...)
	if c.srv.Accounts != nil {
		result.Capabilities = append(result.Capabilities, protocol.AccountMethods...)
	}
	if c.srv.Agents != nil {
		result.Capabilities = append(result.Capabilities, protocol.AgentMethods...)
		result.Capabilities = append(result.Capabilities, protocol.AgentModelVersions)
	}
	if c.srv.Teams != nil {
		result.Capabilities = append(result.Capabilities, protocol.TeamMethods...)
	}
	if c.srv.Devices != nil && c.own {
		result.Capabilities = append(result.Capabilities, protocol.DeviceMethods...)
	}
	if runs := c.srv.Runs; runs != nil {
		result.Capabilities = append(result.Capabilities, protocol.OrchestrationV1, protocol.MethodRunExtend, "run.strictPaths", "run.list.openOnly")
		if c.srv.Runs.HasWorkerAPI() {
			result.Capabilities = append(result.Capabilities, "worker.inbox")
		}
		result.StoreID = runs.StoreID()
		result.RunSlots = runs.Capacity()
	}
	err = c.ws.Write(ctx, websocket.MessageText, mustMarshal(protocol.Response{ID: req.ID, Result: mustMarshal(result)}))
	return err == nil
}

func mustMarshal(v any) json.RawMessage {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err) // every value marshalled here is a plain protocol struct
	}
	return data
}

// send queues a JSON message. A client too slow to take them is dropped.
func (c *conn) send(v any) { c.sendThen(v, nil) }

// sendThen queues a JSON message, and has the writer run then right after it
// has written the message.
func (c *conn) sendThen(v any, then func()) {
	select {
	case c.control <- outgoing{data: mustMarshal(v), then: then}:
	default:
		slog.Warn("dropping a client that is not reading", "client", c.clientID)
		c.cancel()
	}
}

func (c *conn) readLoop() {
	for {
		typ, data, err := c.ws.Read(c.ctx)
		// What came before the end is not looked at after it.
		if err != nil || c.ctx.Err() != nil {
			return
		}
		if typ == websocket.MessageBinary {
			if !c.handleFrame(data) {
				return
			}
			continue
		}

		var req protocol.Request
		if err := json.Unmarshal(data, &req); err != nil || req.Method == "" {
			c.closeWith(protocol.CloseProtocolViolation, "malformed request")
			return
		}
		if work := c.background(req); work != nil {
			c.start(req.ID, req.Method, work)
			continue
		}
		result, then, perr := c.dispatch(req)
		if perr != nil {
			c.send(protocol.Response{ID: req.ID, Error: perr})
			continue
		}
		c.sendThen(protocol.Response{ID: req.ID, Result: mustMarshal(result)}, then)
	}
}

// handleFrame acts on a binary frame from the client. It reports false when
// the connection must end.
func (c *conn) handleFrame(data []byte) bool {
	frame, err := protocol.ParseFrame(data)
	if errors.Is(err, protocol.ErrUnknownFrame) {
		return true
	}
	if err != nil {
		c.closeWith(protocol.CloseProtocolViolation, "malformed frame")
		return false
	}

	c.mu.Lock()
	ch := c.channels[frame.Channel]
	accept := ch != nil
	if accept && frame.Type == protocol.FrameReply {
		accept = ch.acceptsReply(frame.Offset) && ch.sess.IsOwner(ch)
	}
	c.mu.Unlock()

	if accept && (frame.Type == protocol.FrameInput || frame.Type == protocol.FrameReply) {
		if frame.Type == protocol.FrameInput {
			if !c.held(ch.sess, frame.Payload) {
				typed(ch.sess, frame.Payload)
			}
			return true
		}
		ch.sess.Input(frame.Payload)
	}
	return true
}

// typed passes on what a user typed into a session.
func typed(s *session.Session, p []byte) {
	if owner := s.Info().Managed; owner != nil && owner.Verifier {
		return
	}
	s.Typed(p)
	s.Input(p)
}

// held keeps what a user typed into a session that this client has start again.
// It is for the new run, and would be dropped before that.
func (c *conn) held(s *session.Session, p []byte) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.early) == 0 {
		return false
	}
	e := c.early[s.Info().ID]
	if e == nil {
		return false
	}
	if e.size += len(p); e.size <= maxEarly {
		e.input = append(e.input, slices.Clone(p))
	}
	return true
}

// hold has the input for a session kept until deliver is called as often. Only the
// read loop calls it, so that no input gets in between.
func (c *conn) hold(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.early[id]
	if e == nil {
		if e = new(early); c.early == nil {
			c.early = make(map[string]*early)
		}
		c.early[id] = e
	}
	e.starts++
}

// deliver passes on what was kept for a session, in its order.
func (c *conn) deliver(id string) {
	for {
		c.mu.Lock()
		e := c.early[id]
		input := e.input
		if e.starts > 1 || len(input) == 0 {
			if e.starts--; e.starts == 0 {
				delete(c.early, id)
			}
			c.mu.Unlock()
			return
		}
		e.input, e.size = nil, 0
		c.mu.Unlock()
		// Meanwhile more is kept, and comes after this.
		if s, ok := c.srv.Sessions.Get(id); ok {
			for _, p := range input {
				typed(s, p)
			}
		}
	}
}

func decode[T any](req protocol.Request) (T, *protocol.Error) {
	var params T
	if len(req.Params) == 0 {
		return params, nil
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return params, &protocol.Error{Code: protocol.ErrInvalidRequest, Message: "malformed params: " + err.Error()}
	}
	return params, nil
}

type empty struct{}

// startWork returns the work of a request that starts a program, or nil when it
// is about something else. That takes seconds when an agent brings a server of
// its own, and as long as a drive takes to answer. Meanwhile the user goes on
// typing elsewhere.
func (c *conn) startWork(req protocol.Request) work {
	started := func(s *session.Session, perr *protocol.Error) (protocol.SessionResult, *protocol.Error) {
		if perr != nil {
			return protocol.SessionResult{}, perr
		}
		return protocol.SessionResult{Session: s.Info()}, nil
	}
	switch req.Method {
	case protocol.MethodSessionCreate:
		return answer(req, func(p protocol.SessionCreateParams) (protocol.SessionResult, *protocol.Error) {
			return started(c.srv.Sessions.Create(p))
		})
	case protocol.MethodSessionRestart:
		run := answer(req, func(p protocol.SessionRestartParams) (protocol.SessionResult, *protocol.Error) {
			return started(c.srv.Sessions.Restart(p))
		})
		p, perr := decode[protocol.SessionRestartParams](req)
		// Past the limit the request is turned away, and nothing would pass on
		// what is kept. Others only make the number smaller.
		if perr != nil || c.waiting.Load() >= maxWaiting {
			return run
		}
		c.hold(p.SessionID)
		return func() (any, func(), *protocol.Error) {
			defer c.deliver(p.SessionID)
			return run()
		}
	}
	return nil
}

// dispatch runs a request that is answered in order. then, when set, runs in
// the writer after the response has been written.
func (c *conn) dispatch(req protocol.Request) (result any, then func(), perr *protocol.Error) {
	sessions := c.srv.Sessions
	find := func(id string) (*session.Session, *protocol.Error) {
		if s, ok := sessions.Get(id); ok {
			return s, nil
		}
		return nil, &protocol.Error{Code: protocol.ErrNotFound, Message: "no session " + id}
	}

	switch req.Method {
	case protocol.MethodRunSubscribe:
		if c.srv.Runs == nil {
			return nil, nil, protocol.Errorf(protocol.ErrUnknownMethod, "run support unavailable")
		}
		c.runListen.Store(true)
		return empty{}, nil, nil
	case protocol.MethodSessionList:
		return protocol.SessionListResult{Sessions: sessions.List()}, nil, nil

	case protocol.MethodSessionAnswer:
		p, perr := decode[protocol.SessionAnswerParams](req)
		if perr != nil {
			return nil, nil, perr
		}
		return empty{}, nil, sessions.Answer(p)

	case protocol.MethodSessionRename:
		params, perr := decode[protocol.SessionRenameParams](req)
		if perr != nil {
			return nil, nil, perr
		}
		s, perr := find(params.SessionID)
		if perr != nil {
			return nil, nil, perr
		}
		s.Rename(params.Name)
		return empty{}, nil, nil

	case protocol.MethodSessionSleep:
		params, perr := decode[protocol.SessionSleepParams](req)
		if perr == nil {
			perr = sessions.SetSleepAfter(params.Minutes)
		}
		return empty{}, nil, perr

	case protocol.MethodTerminalAttach:
		params, perr := decode[protocol.TerminalAttachParams](req)
		if perr != nil {
			return nil, nil, perr
		}
		s, perr := find(params.SessionID)
		if perr != nil {
			return nil, nil, perr
		}
		c.mu.Lock()
		id := c.nextChannel
		c.nextChannel++
		ch, head := newChannel(id, s, s.Log, params.FromOffset, params.Backlog)
		c.channels[id] = ch
		c.mu.Unlock()
		s.Shown(1)
		// The client learns the channel id from the response, so no frame
		// for the channel may be sent before it.
		return protocol.TerminalAttachResult{Channel: id, Head: head}, func() { c.activate(ch) }, nil

	case protocol.MethodTerminalDetach:
		params, perr := decode[protocol.TerminalDetachParams](req)
		if perr != nil {
			return nil, nil, perr
		}
		if !c.detach(params.Channel) {
			return nil, nil, &protocol.Error{Code: protocol.ErrNotFound, Message: "no such channel"}
		}
		return empty{}, nil, nil

	case protocol.MethodTerminalResize:
		params, perr := decode[protocol.TerminalResizeParams](req)
		if perr != nil {
			return nil, nil, perr
		}
		// The lock is kept, so the writer cuts no frame while the place
		// this client may answer from is moving.
		c.mu.Lock()
		defer c.mu.Unlock()
		ch := c.channels[params.Channel]
		if ch == nil {
			return nil, nil, &protocol.Error{Code: protocol.ErrNotFound, Message: "no such channel"}
		}
		since, perr := ch.sess.Resize(ch, c.clientID, params.Cols, params.Rows)
		if perr != nil {
			return nil, nil, perr
		}
		ch.replyFrom = max(ch.replyFrom, since)
		ch.repaint()
		return empty{}, nil, nil

	case protocol.MethodHello:
		return nil, nil, &protocol.Error{Code: protocol.ErrInvalidRequest, Message: "hello was already done"}
	}
	return nil, nil, &protocol.Error{Code: protocol.ErrUnknownMethod, Message: "unknown method " + req.Method}
}

// activate lets the writer send a channel's frames. The writer calls it once
// the client has the channel's id.
func (c *conn) activate(ch *channel) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.channels[ch.id] != ch {
		return // detached in the meantime
	}
	ch.active = true
	c.order = append(c.order, ch)
	if c.watching[ch.sess] == 0 {
		ch.log.Watch(c.wake)
	}
	c.watching[ch.sess]++
}

// detach ends a channel. It reports whether the channel existed.
func (c *conn) detach(id uint32) bool {
	c.mu.Lock()
	ch := c.channels[id]
	if ch != nil {
		c.removeLocked(ch)
	}
	c.mu.Unlock()

	if ch == nil {
		return false
	}
	ch.sess.Release(ch)
	return true
}

// removeLocked forgets a channel. The caller holds c.mu.
func (c *conn) removeLocked(ch *channel) {
	delete(c.channels, ch.id)
	ch.sess.Shown(-1)
	if !ch.active {
		return
	}
	ch.active = false
	for i, other := range c.order {
		if other == ch {
			c.order = append(c.order[:i], c.order[i+1:]...)
			break
		}
	}
	c.watching[ch.sess]--
	if c.watching[ch.sess] == 0 {
		delete(c.watching, ch.sess)
		ch.log.Unwatch(c.wake)
	}
}

func (c *conn) detachAll() {
	c.mu.Lock()
	channels := make([]*channel, 0, len(c.channels))
	for _, ch := range c.channels {
		channels = append(channels, ch)
	}
	for _, ch := range channels {
		c.removeLocked(ch)
	}
	c.mu.Unlock()

	for _, ch := range channels {
		ch.sess.Release(ch)
	}
}

// nextFrame returns the next terminal frame to send, taking the channels in
// turn so one busy session cannot starve the others.
func (c *conn) nextFrame(scratch []byte) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	for tried := 0; tried < len(c.order); {
		if c.turn >= len(c.order) {
			c.turn = 0
		}
		ch := c.order[c.turn]
		if ch.sess.Closed() {
			// Closing a session ends its channels.
			c.removeLocked(ch)
			continue
		}
		c.turn++
		tried++
		if frame, ok := ch.next(scratch); ok {
			return frame, true
		}
	}
	return nil, false
}

func (c *conn) write(typ websocket.MessageType, data []byte) bool {
	ctx, cancel := context.WithTimeout(c.ctx, writeTimeout)
	defer cancel()
	if err := c.ws.Write(ctx, typ, data); err != nil {
		c.cancel()
		return false
	}
	return true
}

func (c *conn) writeControl(msg outgoing) bool {
	if !c.write(websocket.MessageText, msg.data) {
		return false
	}
	if msg.then != nil {
		msg.then()
	}
	return true
}

// writeLoop is the only writer after the handshake. Control messages go
// before terminal frames, so a flood of output cannot delay them.
func (c *conn) writeLoop() {
	scratch := make([]byte, 0, protocol.MaxFramePayload)
	for {
		select {
		case msg := <-c.control:
			if !c.writeControl(msg) {
				return
			}
			continue
		default:
		}

		if frame, ok := c.nextFrame(scratch); ok {
			if !c.write(websocket.MessageBinary, frame) {
				return
			}
			continue
		}

		select {
		case msg := <-c.control:
			if !c.writeControl(msg) {
				return
			}
		case <-c.wake:
		case <-c.ctx.Done():
			return
		}
	}
}

func (c *conn) pingLoop() {
	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(c.ctx, writeTimeout)
			err := c.ws.Ping(ctx)
			cancel()
			if err != nil {
				c.cancel()
				return
			}
		}
	}
}
