package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/sirin-interact/worky/daemon/internal/device"
	"github.com/sirin-interact/worky/daemon/internal/peer"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/ptytest"
	"github.com/sirin-interact/worky/daemon/internal/termlog"
)

// machine is a whole daemon that others can be connected with.
type machine struct {
	*testDaemon
	devices *device.Manager
	port    *peer.Port
}

func startMachine(t *testing.T, log termlog.Options) *machine {
	t.Helper()
	workDir := t.TempDir()
	opts := testOptions(t, log)
	return &machine{testDaemon: serveTestDaemon(t, workDir, opts), devices: opts.Devices, port: opts.Devices.Port}
}

// joins connects m with another machine, with a link of that one.
func (m *machine) joins(t *testing.T, to *machine) {
	t.Helper()
	link, perr := to.devices.Link()
	if perr != nil {
		t.Fatal(perr)
	}
	if _, perr := m.devices.Connect(t.Context(), protocol.DeviceLinkParams{Link: link.Link}); perr != nil {
		t.Fatal(perr)
	}
}

// at returns the way to another machine through m, as the app takes it.
func (m *machine) at(to *machine) *testDaemon {
	return &testDaemon{url: strings.TrimSuffix(m.url, "/v1/ws") + "/v1/devices/" + to.port.ID() + "/ws", workDir: to.workDir}
}

func TestTerminalOnADevice(t *testing.T) {
	near, far := startMachine(t, termlog.Options{}), startMachine(t, termlog.Options{})
	near.joins(t, far)
	c, there := connect(t, near.at(far)), connect(t, far.testDaemon)
	sess := c.createEcho(far.testDaemon)
	var list protocol.SessionListResult
	there.mustCall(protocol.MethodSessionList, nil, &list)
	if len(list.Sessions) != 1 || list.Sessions[0].ID != sess.ID {
		t.Fatalf("the device has %+v", list.Sessions)
	}
	connect(t, near.testDaemon).mustCall(protocol.MethodSessionList, nil, &list)
	if len(list.Sessions) != 0 {
		t.Errorf("this machine has %+v", list.Sessions)
	}
	ch, _ := c.attach(sess.ID, nil, nil)
	c.waitText(ch, "ready")
	c.input(ch, "over there\r")
	c.waitText(ch, `got:"over there"`)
	c.checkStreams()
	if list := far.devices.List(); len(list.Allowed) != 1 || !list.Allowed[0].Connected {
		t.Errorf("the device lets in %+v", list.Allowed)
	}
}

// What a terminal prints has to come through as the same bytes, however much
// and fast it is. One client sits at the machine itself, for comparison.
func TestFloodFromADevice(t *testing.T) {
	near, far := startMachine(t, termlog.Options{}), startMachine(t, termlog.Options{Capacity: 64 << 20})
	near.joins(t, far)
	direct, through := connect(t, far.testDaemon), connect(t, near.at(far))
	sess := direct.createEcho(far.testDaemon)
	a, _ := direct.attach(sess.ID, nil, nil)
	b, _ := through.attach(sess.ID, nil, nil)
	direct.waitText(a, "ready")
	through.waitText(b, "ready")
	began := time.Now()
	for range 3 {
		direct.input(a, ptytest.FloodLine+"\r")
	}
	done := func(c *client, ch uint32) func() (bool, string) {
		return func() (bool, string) {
			tm := c.term(ch)
			tm.mu.Lock()
			defer tm.mu.Unlock()
			n := bytes.Count(tm.text, []byte(ptytest.FloodDone))
			return n == 3 && len(tm.text) >= 3*ptytest.FloodSize, fmt.Sprintf("%d bytes and %d of 3 ends", len(tm.text), n)
		}
	}
	poll(t, "the flood at the machine itself", done(direct, a))
	poll(t, "the flood from the device", done(through, b))
	took := time.Since(began)
	// The terminal has a few bytes more to say after the last line.
	var want, got string
	poll(t, "both to have the same number of bytes", func() (bool, string) {
		time.Sleep(200 * time.Millisecond)
		var wantNext, gotNext uint64
		_, want, wantNext, _, _ = direct.snapshot(a)
		_, got, gotNext, _, _ = through.snapshot(b)
		return gotNext == wantNext, fmt.Sprintf("%d of %d", gotNext, wantNext)
	})
	if got != want {
		at := 0
		for at < min(len(got), len(want)) && got[at] == want[at] {
			at++
		}
		t.Errorf("%d bytes and not %d, and different from byte %d on", len(got), len(want), at)
	}
	t.Logf("%d bytes in %v, the same %x", len(got), took.Round(time.Millisecond), sha256.Sum256([]byte(got)))
	direct.checkStreams()
	through.checkStreams()
}

// source is a device whose workyd sends what a test likes instead of the usual
// protocol.
func source(t *testing.T, serve func(context.Context, *websocket.Conn)) *machine {
	t.Helper()
	port, err := peer.New(peer.Options{File: filepath.Join(t.TempDir(), "identity.json")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(port.Close)
	devices, err := device.Open(device.Options{File: filepath.Join(t.TempDir(), "devices.json"), Port: port})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(devices.Close)
	devices.Start(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		serve(r.Context(), ws)
	}))
	return &machine{testDaemon: &testDaemon{}, devices: devices, port: port}
}

func sayHello(t *testing.T, ws *websocket.Conn, token string) {
	t.Helper()
	writeRaw(t, ws, hello(token, protocol.Supported))
}

// Messages of every size and of both kinds come through whole, both ways.
func TestMessagesThroughADevice(t *testing.T) {
	sizes := []int{0, 1, 125, 126, 4096, 65535, 65536, 65536 + 63, 65536 + 64, 65536 + 65, 200_000, 1 << 20}
	random := rand.New(rand.NewPCG(1, 2))
	message := func(size int) []byte {
		out := make([]byte, size)
		for i := range out {
			out[i] = byte(random.Uint32())
		}
		return out
	}
	far := source(t, func(ctx context.Context, ws *websocket.Conn) {
		ws.SetReadLimit(-1)
		for {
			typ, data, err := ws.Read(ctx)
			if err != nil || ws.Write(ctx, typ, data) != nil {
				return
			}
		}
	})
	near := startMachine(t, termlog.Options{})
	near.joins(t, far)
	ws, err := dial(t, near.at(far), "")
	if err != nil {
		t.Fatal(err)
	}
	ws.SetReadLimit(-1)
	sayHello(t, ws, testToken)
	if _, err := readRaw(t, ws); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	for i, size := range sizes {
		typ, data := websocket.MessageBinary, message(size)
		if i%2 == 1 {
			typ, data = websocket.MessageText, bytes.Repeat([]byte("가a"), size/4)
		}
		if err := ws.Write(ctx, typ, data); err != nil {
			t.Fatal(err)
		}
		got, back, err := ws.Read(ctx)
		if err != nil || got != typ || !bytes.Equal(back, data) {
			t.Fatalf("a message of %d bytes comes back with %d, %v", len(data), len(back), err)
		}
	}
	// More than the app may send ends the connection, as it does at /v1/ws.
	_ = ws.Write(ctx, websocket.MessageBinary, message(maxJSONMessage+1))
	if _, _, err := ws.Read(ctx); err == nil {
		t.Error("a message of any size is taken")
	}
}

// An app that does not read makes the device wait. It must not have this
// machine keep what it does not take.
func TestAppThatDoesNotRead(t *testing.T) {
	const size, most = 32 << 10, 64 << 20
	var sent atomic.Int64
	far := source(t, func(ctx context.Context, ws *websocket.Conn) {
		if _, _, err := ws.Read(ctx); err != nil {
			return
		}
		go func() { _, _, _ = ws.Read(ctx) }() // for the pings
		piece := make([]byte, size)
		for n := uint64(0); sent.Load() < most; n++ {
			binary.BigEndian.PutUint64(piece, n)
			if ws.Write(ctx, websocket.MessageBinary, piece) != nil {
				return
			}
			sent.Add(size)
		}
		<-ctx.Done()
	})
	near := startMachine(t, termlog.Options{})
	near.joins(t, far)
	heap := func() int64 {
		runtime.GC()
		runtime.GC()
		var s runtime.MemStats
		runtime.ReadMemStats(&s)
		return int64(s.HeapInuse + s.StackInuse)
	}
	before := heap()
	ws, err := dial(t, near.at(far), "")
	if err != nil {
		t.Fatal(err)
	}
	ws.SetReadLimit(-1)
	sayHello(t, ws, testToken)
	// Until it stands still.
	for last, still := int64(-1), 0; still < 10; time.Sleep(50 * time.Millisecond) {
		if now := sent.Load(); now == last && now > 0 {
			still++
		} else {
			last, still = now, 0
		}
	}
	stuck, grown := sent.Load(), heap()-before
	t.Logf("the device got rid of %d KiB, most of them in the system's buffers, and this machine uses %d KiB more", stuck>>10, grown>>10)
	if stuck >= most {
		t.Error("the device never had to wait")
	}
	if grown > 4<<20 {
		t.Errorf("%d KiB more are in memory", grown>>10)
	}
	// Then it reads after all, and nothing is missing.
	ctx, cancel := context.WithTimeout(t.Context(), 2*waitLimit)
	defer cancel()
	for n := range uint64(most / size) {
		_, r, err := ws.Reader(ctx)
		if err != nil {
			t.Fatalf("message %d: %v", n, err)
		}
		data, err := io.ReadAll(r)
		if err != nil || len(data) != size || binary.BigEndian.Uint64(data) != n {
			t.Fatalf("message %d: %d bytes, %v", n, len(data), err)
		}
	}
}

// The way to a device is as closed as the one to this machine.
func TestWayToADeviceIsClosed(t *testing.T) {
	heard := make(chan []byte, 8)
	far := source(t, func(ctx context.Context, ws *websocket.Conn) {
		_, data, err := ws.Read(ctx)
		if err == nil {
			heard <- data
			_ = ws.Write(ctx, websocket.MessageText, []byte(`{"id":1,"result":{}}`))
			_, _, _ = ws.Read(ctx)
		}
	})
	near := startMachine(t, termlog.Options{})
	near.joins(t, far)
	d := near.at(far)

	if _, err := dial(t, d, "https://evil.example"); err == nil {
		t.Error("a web page gets to a device")
	}
	ws, err := dial(t, d, "http://tauri.localhost")
	if err != nil {
		t.Fatal(err)
	}
	sayHello(t, ws, "wrong")
	if data, err := readRaw(t, ws); err != nil || !strings.Contains(string(data), string(protocol.ErrUnauthorized)) {
		t.Errorf("with a wrong token: %s, %v", data, err)
	}
	if _, err := readRaw(t, ws); websocket.CloseStatus(err) != protocol.CloseUnauthorized {
		t.Errorf("with a wrong token it ends with %v", err)
	}
	ws, _ = dial(t, d, "")
	writeRaw(t, ws, protocol.Request{ID: 1, Method: protocol.MethodSessionList})
	if _, err := readRaw(t, ws); websocket.CloseStatus(err) != protocol.CloseProtocolViolation {
		t.Errorf("without hello: %v", err)
	}
	select {
	case data := <-heard:
		t.Fatalf("the device heard %s", data)
	default:
	}

	// This machine's token stays here, however it is spelled.
	for _, name := range []string{"token", "Token"} {
		ws, _ = dial(t, d, "")
		params := fmt.Sprintf(`{"protocol":{"min":1,"max":1},%q:%q,"client":{"name":"t","version":"0"},"later":1}`, name, testToken)
		writeRaw(t, ws, protocol.Request{ID: 1, Method: protocol.MethodHello, Params: json.RawMessage(params)})
		if _, err := readRaw(t, ws); err != nil {
			t.Fatal(err)
		}
		data := string(<-heard)
		if strings.Contains(data, testToken) || !strings.Contains(data, `"later":1`) || !strings.Contains(data, `"token":""`) {
			t.Errorf("the device heard %s", data)
		}
	}

	// A device nobody added, and a name that is no device.
	for _, id := range []string{strings.Repeat("A", 43), "..%2F..%2Fws"} {
		ws, err := dial(t, &testDaemon{url: strings.TrimSuffix(near.url, "/v1/ws") + "/v1/devices/" + id + "/ws"}, "")
		if err != nil {
			continue
		}
		sayHello(t, ws, testToken)
		if data, err := readRaw(t, ws); err != nil || !strings.Contains(string(data), string(protocol.ErrNotFound)) {
			t.Errorf("%s: %s, %v", id, data, err)
		}
	}
}

func TestOnlyFromHere(t *testing.T) {
	opts := testOptions(t, termlog.Options{})
	handler := New(opts)
	for from, status := range map[string]int{"192.0.2.7:1000": http.StatusForbidden, "127.0.0.1:1000": http.StatusUpgradeRequired, "[::1]:1000": http.StatusUpgradeRequired} {
		r := httptest.NewRequest(http.MethodGet, "/v1/devices/x/ws", nil)
		r.RemoteAddr = from
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Errorf("from %s: %d, and not %d", from, w.Code, status)
		}
	}
}

// refused says hello and returns the error that is the answer.
func refused(t *testing.T, d *testDaemon) protocol.ErrorCode {
	t.Helper()
	ws, err := dial(t, d, "")
	if err != nil {
		t.Fatal(err)
	}
	sayHello(t, ws, testToken)
	data, err := readRaw(t, ws)
	var resp protocol.Response
	if err != nil || json.Unmarshal(data, &resp) != nil {
		t.Fatalf("%s, %v", data, err)
	}
	if resp.Error == nil {
		return ""
	}
	return resp.Error.Code
}

// A device that is removed is out in the middle of what it does.
func TestRemovedDeviceIsCut(t *testing.T) {
	near, far := startMachine(t, termlog.Options{}), startMachine(t, termlog.Options{})
	near.joins(t, far)
	c, there := connect(t, near.at(far)), connect(t, far.testDaemon)
	sess := c.createEcho(far.testDaemon)
	ch, _ := c.attach(sess.ID, nil, nil)
	c.waitText(ch, "ready")
	there.mustCall(protocol.MethodDeviceRemove, protocol.DeviceRemoveParams{DeviceID: near.port.ID(), Side: protocol.DeviceAllowed}, nil)
	select {
	case <-c.done:
	case <-time.After(waitLimit):
		t.Fatal("the terminal goes on")
	}
	if code := refused(t, near.at(far)); code != protocol.ErrPermissionDenied {
		t.Errorf("the app is told %q", code)
	}
	far.devices.Close()
	far.port.Close()
	if code := refused(t, near.at(far)); code != protocol.ErrUnavailable {
		t.Errorf("without the device the app is told %q", code)
	}
	// What ran there goes on without it.
	var list protocol.SessionListResult
	there.mustCall(protocol.MethodSessionList, nil, &list)
	if len(list.Sessions) != 1 || list.Sessions[0].Status != protocol.StatusRunning {
		t.Errorf("the device has %+v", list.Sessions)
	}
}

// A machine that is let in gets to that one, and not to the ones after it.
func TestNoWayThroughADevice(t *testing.T) {
	near, middle, far := startMachine(t, termlog.Options{}), startMachine(t, termlog.Options{}), startMachine(t, termlog.Options{})
	near.joins(t, middle)
	middle.joins(t, far)
	if refused(t, middle.at(far)) != "" {
		t.Fatal("the machine in the middle does not get to the last one")
	}

	ws, err := dial(t, near.at(middle), "")
	if err != nil {
		t.Fatal(err)
	}
	sayHello(t, ws, testToken)
	data, err := readRaw(t, ws)
	var resp protocol.Response
	var greeting protocol.HelloResult
	if err != nil || json.Unmarshal(data, &resp) != nil || json.Unmarshal(resp.Result, &greeting) != nil {
		t.Fatalf("%s, %v", data, err)
	}
	if slices.ContainsFunc(greeting.Capabilities, func(c string) bool { return strings.HasPrefix(c, "device.") }) || !slices.Contains(greeting.Capabilities, protocol.MethodTeamList) {
		t.Errorf("it is offered %v", greeting.Capabilities)
	}

	c := connect(t, near.at(middle))
	before := middle.devices.List()
	link, perr := far.devices.Link()
	if perr != nil {
		t.Fatal(perr)
	}
	for method, params := range map[string]any{
		protocol.MethodDeviceList: nil, protocol.MethodDeviceLink: nil,
		protocol.MethodDeviceUnlink:  protocol.DeviceLinkParams{Link: link.Link},
		protocol.MethodDeviceConnect: protocol.DeviceLinkParams{Link: link.Link},
		protocol.MethodDeviceRename:  protocol.DeviceRenameParams{DeviceID: far.port.ID(), Side: protocol.DeviceKnown, Name: "mine"},
		protocol.MethodDeviceRemove:  protocol.DeviceRemoveParams{DeviceID: far.port.ID(), Side: protocol.DeviceKnown},
		protocol.MethodDeviceRelays:  protocol.DeviceRelaysParams{Relays: []string{}},
	} {
		wantError(t, method, c.call(method, params, nil), protocol.ErrPermissionDenied)
	}
	after := middle.devices.List()
	if len(after.Known) != 1 || after.Known[0].Name != before.Known[0].Name || len(after.Allowed) != 1 || after.LinkUntil != "" {
		t.Errorf("the lists were %+v and are %+v", before, after)
	}

	// Nor by asking for it over HTTP, on the connection that was let in.
	call, perr := near.devices.Dial(t.Context(), middle.port.ID())
	if perr != nil {
		t.Fatal(perr)
	}
	call.End()
	for _, path := range []string{"/v1/devices/" + far.port.ID() + "/ws", "/v1/health", "/v1/report/x", "/v1/worker", "/"} {
		if status := near.asks(t, middle, path); status != http.StatusNotFound {
			t.Errorf("%s: %d", path, status)
		}
	}

	// It does not hear about the devices either.
	if perr := middle.devices.Rename(protocol.DeviceRenameParams{DeviceID: far.port.ID(), Side: protocol.DeviceKnown, Name: "Attic"}); perr != nil {
		t.Fatal(perr)
	}
	c.createEcho(middle.testDaemon)
	c.waitSession(protocol.EventSessionCreated, func(protocol.Session) bool { return true })
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, e := range c.events {
		if strings.HasPrefix(e.Event, "device.") {
			t.Errorf("it heard %s %s", e.Event, e.Data)
		}
	}
}

// asks sends another request than the one for the usual protocol to a device,
// right after it let this machine in.
func (m *machine) asks(t *testing.T, to *machine, path string) int {
	t.Helper()
	l, err := m.port.Self().Dial(t.Context(), to.port.ID(), to.port.Routes())
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := l.WriteFrame(map[string]any{"device": map[string]any{"version": 1, "name": "x", "os": "linux"}}); err != nil {
		t.Fatal(err)
	}
	var answer struct{ Welcome *struct{} }
	if err := l.ReadFrame(&answer, 1<<20, waitLimit); err != nil || answer.Welcome == nil {
		t.Fatalf("%+v, %v", answer, err)
	}
	conn, err := l.Stream()
	if err != nil {
		t.Fatal(err)
	}
	// Headers that proxies set, and the token: none of them opens anything.
	fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: 127.0.0.1\r\nAuthorization: Bearer %s\r\nX-Forwarded-For: 127.0.0.1\r\n\r\n", path, testToken)
	buf := make([]byte, 64)
	n, _ := io.ReadAtLeast(conn, buf, 12)
	var status int
	_, _ = fmt.Sscanf(string(buf[:n]), "HTTP/1.1 %d", &status)
	return status
}

// The app finds the device again by itself once that is back.
func TestDeviceComesBack(t *testing.T) {
	near := startMachine(t, termlog.Options{})
	workDir := t.TempDir()
	opts := testOptions(t, termlog.Options{})
	far := &machine{testDaemon: serveTestDaemon(t, workDir, opts), devices: opts.Devices, port: opts.Devices.Port}
	near.joins(t, far)
	c := connect(t, near.at(far))
	files := [2]string{far.port.File, far.devices.File}
	far.devices.Close()
	opts.Teams.Close()
	far.port.Close()
	select {
	case <-c.done:
	case <-time.After(waitLimit):
		t.Fatal("the app does not notice")
	}
	if code := refused(t, near.at(far)); code != protocol.ErrUnavailable {
		t.Errorf("meanwhile the app is told %q", code)
	}
	port, err := peer.New(peer.Options{File: files[0]})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(port.Close)
	devices, err := device.Open(device.Options{File: files[1], Port: port})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(devices.Close)
	opts.Devices, opts.Teams = devices, nil
	devices.Start(New(opts))
	poll(t, "the device to be back", func() (bool, string) {
		code := refused(t, near.at(far))
		return code == "", string(code)
	})
}
