package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/coder/websocket"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// knowsDevices refuses a daemon that is older than the command.
func (l *link) knowsDevices() error {
	if !slices.Contains(l.hello.Capabilities, protocol.MethodDeviceList) {
		return errors.New("the workyd that runs is too old, or cannot use its key; see its log, and restart it after an update")
	}
	return nil
}

// statusOfDevices adds the devices that may come in to what status prints.
func statusOfDevices(l *link, w io.Writer) error {
	if l.knowsDevices() != nil {
		return nil
	}
	var list protocol.DeviceListResult
	if err := l.call(protocol.MethodDeviceList, nil, &list); err != nil {
		return err
	}
	connected := 0
	for _, d := range list.Allowed {
		if d.Connected {
			connected++
		}
	}
	if len(list.Allowed) > 0 {
		fmt.Fprintf(w, "  devices   %d may come in, %d connected\n", len(list.Allowed), connected)
	}
	return nil
}

// linkDevice makes a link that lets another device in, and waits for that
// device. The link ends with the command.
func linkDevice(args []string, w io.Writer, colours bool) error {
	dir, err := directory("link", args)
	if err != nil {
		return err
	}
	r, err := find(dir)
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	l, err := dial(ctx, r)
	if err != nil {
		return err
	}
	defer l.ws.CloseNow()
	if err := l.knowsDevices(); err != nil {
		return err
	}
	var made protocol.DeviceLinkResult
	if err := l.call(protocol.MethodDeviceLink, nil, &made); err != nil {
		return err
	}
	until, err := time.Parse(time.RFC3339Nano, made.ExpiresAt)
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "%s\n\n", made.Link)
	if colours {
		fmt.Fprintf(w, "%s\n", drawQR(made.QR))
	}
	fmt.Fprintf(w, "Paste it in Worky on the other device: Settings, Devices, Add device.\n")
	fmt.Fprintf(w, "It lets one device in, which can then do anything here, and ends at %s. Waiting.\n", until.Local().Format("15:04"))

	d, err := l.awaitDevice(made.ExpiresAt)
	if ctx.Err() != nil {
		// The connection has ended with ctx.
		ctx, cancel := context.WithTimeout(context.Background(), askLimit)
		defer cancel()
		l, err := dial(ctx, r)
		if err != nil {
			return err
		}
		defer l.ws.CloseNow()
		if err := l.call(protocol.MethodDeviceUnlink, protocol.DeviceLinkParams{Link: made.Link}, nil); err != nil {
			return err
		}
		return errors.New("nothing has connected, and the link has ended")
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "%s has connected.\n", d.Name)
	return nil
}

// awaitDevice waits until a device has used the link that ends at until.
func (l *link) awaitDevice(until string) (protocol.Device, error) {
	for {
		typ, data, err := l.ws.Read(l.ctx)
		if err != nil {
			return protocol.Device{}, err
		}
		var event protocol.Event
		if typ != websocket.MessageText || json.Unmarshal(data, &event) != nil {
			continue
		}
		switch event.Event {
		case protocol.EventDeviceJoined:
			var joined protocol.DeviceResult
			err := json.Unmarshal(event.Data, &joined)
			return joined.Device, err
		case protocol.EventDeviceChanged:
			var list protocol.DeviceListResult
			if json.Unmarshal(event.Data, &list) == nil && list.LinkUntil != until {
				return protocol.Device{}, errors.New("the link has ended; run workyd link for another one")
			}
		}
	}
}

// drawQR draws a QR code with two modules to a character, dark on light
// whatever the colours of the terminal are.
func drawQR(rows []string) string {
	const margin = 4
	size := len(rows) + 2*margin
	dark := func(x, y int) bool {
		x, y = x-margin, y-margin
		return y >= 0 && y < len(rows) && x >= 0 && x < len(rows[y]) && rows[y][x] == '1'
	}
	var out strings.Builder
	for y := 0; y < size; y += 2 {
		out.WriteString("\x1b[38;5;16;48;5;231m")
		for x := range size {
			switch top, bottom := dark(x, y), dark(x, y+1); {
			case top && bottom:
				out.WriteString("█")
			case top:
				out.WriteString("▀")
			case bottom:
				out.WriteString("▄")
			default:
				out.WriteString(" ")
			}
		}
		out.WriteString("\x1b[0m\n")
	}
	return out.String()
}

// devices lists the devices that may come in, or removes one of them.
func devices(args []string, w io.Writer) error {
	flags := flag.NewFlagSet("devices", flag.ContinueOnError)
	given := flags.String("config-dir", "", "the directory the daemon was started with")
	remove := len(args) > 0 && args[0] == "remove"
	if remove {
		args = args[1:]
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	name := strings.Join(flags.Args(), " ")
	if remove == (name == "") {
		return errors.New("say devices, or devices remove and its name or ID")
	}
	dir, err := configDir(*given)
	if err != nil {
		return err
	}
	r, err := find(dir)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), askLimit)
	defer cancel()
	l, err := dial(ctx, r)
	if err != nil {
		return err
	}
	defer l.ws.CloseNow()
	if err := l.knowsDevices(); err != nil {
		return err
	}
	var list protocol.DeviceListResult
	if err := l.call(protocol.MethodDeviceList, nil, &list); err != nil {
		return err
	}
	if !remove {
		if len(list.Allowed) == 0 {
			fmt.Fprintln(w, "no device may come in")
		}
		for _, d := range list.Allowed {
			state := "last connected " + d.SeenAt
			if d.Connected {
				state = "connected"
			}
			fmt.Fprintf(w, "%s  %s  %s\n", d.ID, d.Name, state)
		}
		return nil
	}
	found := slices.DeleteFunc(list.Allowed, func(d protocol.Device) bool { return d.ID != name && d.Name != name })
	if len(found) == 0 {
		return fmt.Errorf("no device %q; see workyd devices", name)
	}
	if len(found) > 1 {
		return fmt.Errorf("%d devices are called %q; use the ID that workyd devices shows", len(found), name)
	}
	if err := l.call(protocol.MethodDeviceRemove, protocol.DeviceRemoveParams{DeviceID: found[0].ID, Side: protocol.DeviceAllowed}, nil); err != nil {
		return err
	}
	fmt.Fprintf(w, "%s cannot come in any more\n", found[0].Name)
	return nil
}
