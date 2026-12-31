package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/sirin-interact/worky/daemon/internal/auth"
	"github.com/sirin-interact/worky/daemon/internal/device"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// onlyProtocol leaves devices that were let in by their key with the protocol.
// The rest is for this machine: they get no further through it.
func onlyProtocol(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := device.From(r.Context()); ok && r.URL.Path != "/v1/ws" {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// fromHere reports whether a request comes from this machine.
func fromHere(r *http.Request) bool {
	remote, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	if remote.Addr().Unmap().IsLoopback() {
		return true
	}
	// With -addr the daemon may listen on another address only.
	local, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok {
		return false
	}
	at, err := netip.ParseAddrPort(local.String())
	return err == nil && at.Addr().Unmap() == remote.Addr().Unmap()
}

// deviceWork returns the work of a request about the devices, or nil when it is
// about something else. Only an app on this machine may ask for it: a device
// that was let in cannot let in others, or go on to the ones after this.
func (c *conn) deviceWork(req protocol.Request) work {
	devices := c.srv.Devices
	if devices == nil {
		return nil
	}
	var run work
	switch req.Method {
	case protocol.MethodDeviceList:
		run = answer(req, func(empty) (protocol.DeviceListResult, *protocol.Error) { return devices.List(), nil })
	case protocol.MethodDeviceLink:
		run = answer(req, func(empty) (protocol.DeviceLinkResult, *protocol.Error) { return devices.Link() })
	case protocol.MethodDeviceUnlink:
		run = do(req, devices.Unlink)
	case protocol.MethodDeviceConnect:
		run = answer(req, func(p protocol.DeviceLinkParams) (protocol.DeviceResult, *protocol.Error) {
			return devices.Connect(c.ctx, p)
		})
	case protocol.MethodDeviceRename:
		run = do(req, devices.Rename)
	case protocol.MethodDeviceRemove:
		run = do(req, devices.Remove)
	case protocol.MethodDeviceRelays:
		run = do(req, func(p protocol.DeviceRelaysParams) *protocol.Error { return devices.SetRelays(c.ctx, p) })
	default:
		return nil
	}
	if !c.own {
		return func() (any, func(), *protocol.Error) {
			return nil, nil, protocol.Errorf(protocol.ErrPermissionDenied, "only an app on this machine can do that")
		}
	}
	return run
}

// serveDevice connects a client on this machine with a device. The client says
// hello as it does at /v1/ws, and has the device's daemon at the other end from
// then on.
func (s *server) serveDevice(w http.ResponseWriter, r *http.Request) {
	if !fromHere(r) || !s.originAllowed(r) {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return
	}
	app, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		// The origin was checked above, against this server's own list.
		InsecureSkipVerify: true,
		CompressionMode:    websocket.CompressionDisabled,
	})
	if err != nil {
		return
	}
	defer app.CloseNow()
	app.SetReadLimit(maxHello)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	hello, id, perr := s.readHello(ctx, app)
	if hello == nil {
		return
	}
	reject := func(perr *protocol.Error, code websocket.StatusCode) {
		ctx, cancel := context.WithTimeout(ctx, writeTimeout)
		defer cancel()
		_ = app.Write(ctx, websocket.MessageText, mustMarshal(protocol.Response{ID: id, Error: perr}))
		_ = app.Close(code, string(perr.Code))
	}
	if perr != nil {
		slog.Warn("a client came with a wrong token", "remote", r.RemoteAddr)
		reject(perr, protocol.CloseUnauthorized)
		return
	}
	call, perr := s.Devices.Dial(ctx, r.PathValue("id"))
	if perr != nil {
		reject(perr, websocket.StatusTryAgainLater)
		return
	}
	defer call.End()
	app.SetReadLimit(maxJSONMessage)
	call.WS.SetReadLimit(-1) // it is not kept, only passed on
	if call.WS.Write(ctx, websocket.MessageText, hello) != nil {
		return
	}

	// Whichever ends first ends the others.
	go func() {
		defer cancel()
		_ = pass(ctx, call.WS, app)
	}()
	go func() {
		defer cancel()
		keepAlive(ctx, call.WS)
	}()
	err = pass(ctx, app, call.WS)
	code, reason := websocket.StatusGoingAway, "the connection to the device was lost"
	// Whether the token is right is for this daemon to say.
	if closed, ok := errors.AsType[websocket.CloseError](err); ok && closed.Code != protocol.CloseUnauthorized {
		code, reason = closed.Code, closed.Reason
	}
	_ = app.Close(code, reason)
}

// keepAlive ends when the device does not answer any more, as after its machine
// went to sleep.
func keepAlive(ctx context.Context, ws *websocket.Conn) {
	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			limited, cancel := context.WithTimeout(ctx, writeTimeout)
			err := ws.Ping(limited)
			cancel()
			if err != nil {
				return
			}
		}
	}
}

// readHello reads the first message of a client that wants to get to a device,
// and checks the token. It returns the message for the device: without the
// token, which is nobody's business there. A nil one means that the connection
// is over.
func (s *server) readHello(ctx context.Context, app *websocket.Conn) (hello []byte, id uint64, perr *protocol.Error) {
	timer := time.AfterFunc(s.HelloTimeout, func() { _ = app.Close(protocol.CloseProtocolViolation, "no hello") })
	typ, data, err := app.Read(ctx)
	if !timer.Stop() || err != nil {
		return nil, 0, nil
	}
	var req protocol.Request
	var params protocol.HelloParams
	var all map[string]json.RawMessage
	if typ != websocket.MessageText || json.Unmarshal(data, &req) != nil || req.Method != protocol.MethodHello ||
		json.Unmarshal(req.Params, &params) != nil || json.Unmarshal(req.Params, &all) != nil {
		_ = app.Close(protocol.CloseProtocolViolation, "the first message must be hello")
		return nil, 0, nil
	}
	if !auth.Equal(params.Token, s.Token) {
		return []byte{}, req.ID, protocol.Errorf(protocol.ErrUnauthorized, "wrong token")
	}
	for name := range all {
		if strings.EqualFold(name, "token") {
			delete(all, name)
		}
	}
	all["token"] = json.RawMessage(`""`)
	req.Params = mustMarshal(all)
	return mustMarshal(req), req.ID, nil
}

// pass hands on the messages of one connection to another as they are. It has
// one piece at a time, and reads the next when that is on its way. So when one
// end does not read, the other one has to wait.
func pass(ctx context.Context, to, from *websocket.Conn) error {
	// A terminal frame fits, with its header.
	piece := make([]byte, protocol.MaxFramePayload+64)
	for {
		typ, message, err := from.Reader(ctx)
		if err != nil {
			return err
		}
		n, err := io.ReadFull(message, piece)
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			if err := to.Write(ctx, typ, piece[:n]); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		out, err := to.Writer(ctx, typ)
		if err != nil {
			return err
		}
		for err == nil {
			if _, err = out.Write(piece[:n]); err != nil {
				return err
			}
			n, err = io.ReadFull(message, piece)
		}
		if err != io.EOF && err != io.ErrUnexpectedEOF {
			return err
		}
		if n > 0 {
			if _, err := out.Write(piece[:n]); err != nil {
				return err
			}
		}
		if err := out.Close(); err != nil {
			return err
		}
	}
}
