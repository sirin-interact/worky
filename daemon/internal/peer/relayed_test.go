package peer_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/sirin-interact/worky/daemon/internal/device"
	"github.com/sirin-interact/worky/daemon/internal/peer"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

func openDevices(t *testing.T, dir string) *device.Manager {
	t.Helper()
	port, err := peer.New(peer.Options{File: filepath.Join(dir, "identity.json"), RelayFile: filepath.Join(dir, "relays.json")})
	if err != nil {
		t.Fatal(err)
	}
	m, err := device.Open(device.Options{File: filepath.Join(dir, "devices.json"), Port: port})
	if err != nil {
		t.Fatal(err)
	}
	m.Start(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ws, err := websocket.Accept(w, r, nil); err == nil {
			<-ws.CloseRead(context.Background()).Done()
		}
	}))
	t.Cleanup(func() { m.Close(); port.Close() })
	return m
}

func until(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("not so: " + what)
		}
	}
}

// A device that was let in directly finds this one through a relay that came
// later, from a network that leads nowhere else.
func TestDeviceHearsOfARelay(t *testing.T) {
	relay := peer.StartTestRelay(t)
	host, dir := openDevices(t, t.TempDir()), t.TempDir()
	guest := openDevices(t, dir)
	set := func(names ...string) *protocol.Error {
		return host.SetRelays(t.Context(), protocol.DeviceRelaysParams{Relays: append([]string{}, names...)})
	}
	state := func() protocol.RelayState {
		list := host.List()
		if len(list.Relays) != 1 || list.Relays[0].Name != relay.Name {
			t.Fatalf("the relays are %+v", list.Relays)
		}
		return list.Relays[0].State
	}
	for name, code := range map[string]protocol.ErrorCode{"nothing": protocol.ErrInvalidRequest, "gone.relay.test": protocol.ErrUnavailable} {
		if perr := set(name); perr == nil || perr.Code != code || len(host.List().Relays) != 0 {
			t.Errorf("%s: %v", name, perr)
		}
	}

	link, perr := host.Link()
	if perr != nil {
		t.Fatal(perr)
	}
	joined, perr := guest.Connect(t.Context(), protocol.DeviceLinkParams{Link: link.Link})
	if perr != nil {
		t.Fatal(perr)
	}
	call, perr := guest.Dial(t.Context(), joined.Device.ID)
	if perr != nil {
		t.Fatal(perr)
	}
	if d := guest.List().Known[0]; !d.Connected || d.Relayed {
		t.Errorf("directly it is %+v", d)
	}
	relay.Leads(host.Port.ID())
	if perr := set(relay.Name); perr != nil {
		t.Fatal(perr)
	}
	until(t, "it waits at the relay", func() bool { return state() == protocol.RelayConnected })
	if _, _, err := call.WS.Read(t.Context()); err == nil {
		t.Error("the device goes on without having heard of it")
	}
	call.End()
	if call, perr = guest.Dial(t.Context(), joined.Device.ID); perr != nil {
		t.Fatal(perr)
	}
	call.End()

	// From elsewhere the direct ways lead to nobody.
	guest.Close()
	file := filepath.Join(dir, "devices.json")
	data, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(data), "relay://"+relay.Name) {
		t.Fatalf("it has not kept the way through the relay: %s, %v", data, err)
	}
	if err := os.WriteFile(file, []byte(strings.ReplaceAll(string(data), `"tcp://`, `"gone://`)), 0o600); err != nil {
		t.Fatal(err)
	}
	guest = openDevices(t, dir)
	if call, perr = guest.Dial(t.Context(), joined.Device.ID); perr != nil {
		t.Fatal(perr)
	}
	defer call.End()
	if d := guest.List().Known[0]; !d.Connected || !d.Relayed {
		t.Errorf("through the relay it is %+v", d)
	}
	until(t, "both know that", func() bool { d := host.List().Allowed[0]; return d.Connected && d.Relayed })

	// Nobody waits there once nobody may come in.
	if perr := host.Remove(protocol.DeviceRemoveParams{DeviceID: guest.Port.ID(), Side: protocol.DeviceAllowed}); perr != nil {
		t.Fatal(perr)
	}
	until(t, "it rests", func() bool { return state() == protocol.RelayIdle })
}
