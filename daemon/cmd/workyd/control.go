package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/sirin-interact/worky/daemon/internal/lockfile"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/statefile"
)

const (
	// How long the daemon may take to answer a command.
	askLimit = 10 * time.Second
	// How long it may take to end its sessions.
	stopLimit = 30 * time.Second
)

// running is what a daemon writes down for the commands.
type running struct {
	PID       int    `json:"pid"`
	Addr      string `json:"addr"`
	TokenFile string `json:"tokenFile"`
}

var errNotRunning = errors.New("workyd is not running")

// directory reads the flags of a command, which only say where the daemon
// keeps its files.
func directory(name string, args []string) (string, error) {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	dir := flags.String("config-dir", "", "the directory the daemon was started with")
	if err := flags.Parse(args); err != nil {
		return "", err
	}
	if flags.NArg() > 0 {
		return "", fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	return configDir(*dir)
}

// find returns the daemon that runs in dir.
func find(dir string) (running, error) {
	var r running
	// A daemon that crashed leaves its file, and not its lock.
	held, err := lockfile.Held(filepath.Join(dir, lockName))
	if err != nil {
		return r, err
	}
	if !held {
		return r, errNotRunning
	}
	if err := statefile.Read(filepath.Join(dir, runName), &r); err != nil {
		return r, err
	}
	if r.Addr == "" {
		return r, errors.New("workyd is about to start or to stop")
	}
	return r, nil
}

// link is a connection to the daemon.
type link struct {
	ctx   context.Context
	ws    *websocket.Conn
	id    uint64
	hello protocol.HelloResult
}

// dial connects to a daemon. The link ends with ctx.
func dial(ctx context.Context, r running) (*link, error) {
	token, err := os.ReadFile(r.TokenFile)
	if err != nil {
		return nil, err
	}
	// The daemon is on this machine, and a proxy has no business in between.
	ws, _, err := websocket.Dial(ctx, "ws://"+r.Addr+"/v1/ws", &websocket.DialOptions{
		HTTPClient: &http.Client{Transport: &http.Transport{}},
	})
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(4 << 20)
	l := &link{ctx: ctx, ws: ws}
	err = l.call(protocol.MethodHello, protocol.HelloParams{
		Protocol: protocol.Supported,
		Token:    strings.TrimSpace(string(token)),
		Client:   protocol.Program{Name: "workyd", Version: buildVersion()},
	}, &l.hello)
	if err != nil {
		_ = ws.CloseNow()
		return nil, err
	}
	return l, nil
}

// call sends a request and waits for its answer. What else comes is dropped.
func (l *link) call(method string, params, result any) error {
	l.id++
	req := protocol.Request{ID: l.id, Method: method}
	if params != nil {
		data, err := json.Marshal(params)
		if err != nil {
			return err
		}
		req.Params = data
	}
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	if err := l.ws.Write(l.ctx, websocket.MessageText, data); err != nil {
		return err
	}
	for {
		typ, data, err := l.ws.Read(l.ctx)
		if err != nil {
			return err
		}
		var resp protocol.Response
		if typ != websocket.MessageText || json.Unmarshal(data, &resp) != nil || resp.ID != l.id {
			continue
		}
		if resp.Error != nil {
			return resp.Error
		}
		if result == nil {
			return nil
		}
		return json.Unmarshal(resp.Result, result)
	}
}

func status(args []string, w io.Writer) error {
	dir, err := directory("status", args)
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
		return fmt.Errorf("process %d has the lock and does not answer: %w", r.PID, err)
	}
	defer l.ws.CloseNow()

	var sessions protocol.SessionListResult
	if err := l.call(protocol.MethodSessionList, nil, &sessions); err != nil {
		return err
	}
	var network protocol.NetworkResult
	if err := l.call(protocol.MethodNetworkList, nil, &network); err != nil {
		return err
	}
	live := 0
	for _, s := range sessions.Sessions {
		if s.Status == protocol.StatusRunning {
			live++
		}
	}
	fmt.Fprintf(w, "workyd %s is running (process %d)\n", l.hello.Daemon.Version, r.PID)
	fmt.Fprintf(w, "  sessions  %d running, %d ended\n", live, len(sessions.Sessions)-live)
	fmt.Fprintf(w, "  address   %s\n", r.Addr)
	for _, i := range network.Interfaces {
		if !i.Shared {
			continue
		}
		state := ""
		switch {
		case i.Error != "":
			state = " - " + i.Error
		case len(i.Addresses) == 0:
			state = " - it is down"
		}
		for _, addr := range i.Addresses {
			fmt.Fprintf(w, "  shared    %s on %s%s\n", net.JoinHostPort(addr, strconv.Itoa(network.Port)), i.Name, state)
		}
		if len(i.Addresses) == 0 {
			fmt.Fprintf(w, "  shared    %s%s\n", i.Name, state)
		}
	}
	fmt.Fprintf(w, "  log       %s\n", filepath.Join(dir, logName))
	return nil
}

func stop(args []string, w io.Writer) error {
	dir, err := directory("stop", args)
	if err != nil {
		return err
	}
	r, err := find(dir)
	if errors.Is(err, errNotRunning) {
		fmt.Fprintln(w, err)
		return nil
	}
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
	if err := l.call(protocol.MethodDaemonStop, nil, nil); err != nil {
		return err
	}
	if !awaitGone(dir, stopLimit) {
		return fmt.Errorf("process %d is still there after %v", r.PID, stopLimit)
	}
	fmt.Fprintln(w, "workyd has stopped")
	return nil
}

// awaitGone waits until no daemon runs in dir. It reports whether that came
// true within limit.
func awaitGone(dir string, limit time.Duration) bool {
	for deadline := time.Now().Add(limit); ; time.Sleep(50 * time.Millisecond) {
		if held, err := lockfile.Held(filepath.Join(dir, lockName)); err == nil && !held {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
	}
}

// awaitAnswer waits until the daemon in dir answers. It reports whether that
// came true within limit.
func awaitAnswer(dir string, limit time.Duration) bool {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	for ctx.Err() == nil {
		if r, err := find(dir); err == nil {
			if l, err := dial(ctx, r); err == nil {
				_ = l.ws.CloseNow()
				return true
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

func printToken(args []string, w io.Writer) error {
	dir, err := directory("token", args)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "token")
	if r, err := find(dir); err == nil {
		path = r.TokenFile // it can be elsewhere
	}
	token, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("there is no token yet; workyd makes one when it first runs")
	}
	if err != nil {
		return err
	}
	fmt.Fprintln(w, strings.TrimSpace(string(token)))
	return nil
}
