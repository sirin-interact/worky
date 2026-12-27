// Command workyd is the Worky daemon. One runs per machine and owns the
// sessions on it.
//
// Run as "workyd report" inside a session, it tells the daemon what the
// session's program is doing instead. See report.go.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/auth"
	"github.com/sirin-interact/worky/daemon/internal/lockfile"
	"github.com/sirin-interact/worky/daemon/internal/logfile"
	"github.com/sirin-interact/worky/daemon/internal/project"
	"github.com/sirin-interact/worky/daemon/internal/server"
	"github.com/sirin-interact/worky/daemon/internal/session"
	"github.com/sirin-interact/worky/daemon/internal/share"
	"github.com/sirin-interact/worky/daemon/internal/termlog"
	"github.com/sirin-interact/worky/daemon/internal/userenv"
	"github.com/sirin-interact/worky/daemon/internal/watch"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const (
	// The log file starts over when it reaches this size.
	maxLog = 4 << 20

	// How long a new session's output waits for a client to take the size.
	outputHold = time.Second

	// How long another daemon in the same directory may take to leave.
	lockLimit = 15 * time.Second
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == userenv.PrintCommand {
		// What the daemon has the user's shell run. See package userenv.
		if err := userenv.Print(); err != nil {
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "report" {
		if err := report(os.Args[2:], os.Stdin); err != nil {
			fmt.Fprintln(os.Stderr, "workyd report:", err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		slog.Error("workyd stopped", "err", err)
		os.Exit(1)
	}
}

// buildVersion returns the version, with the commit when this is not a
// release.
func buildVersion() string {
	info, ok := debug.ReadBuildInfo()
	if version != "dev" || !ok {
		return version
	}
	for _, s := range info.Settings {
		if s.Key == "vcs.revision" && len(s.Value) >= 7 {
			return version + "+" + s.Value[:7]
		}
	}
	return version
}

// logTo sends the log to a file as well as to standard error. The daemon may
// have been started with nothing at the other end of standard error, so what
// happens there does not matter.
func logTo(path string) (io.Closer, error) {
	file, err := logfile.Open(path, maxLog)
	if err != nil {
		return nil, err
	}
	slog.SetDefault(slog.New(slog.NewMultiHandler(
		slog.NewTextHandler(file, nil),
		slog.NewTextHandler(os.Stderr, nil),
	)))
	return file, nil
}

// reportURL returns where a program on this machine reaches the daemon that
// listens on addr.
func reportURL(addr net.Addr) string {
	host, port, err := net.SplitHostPort(addr.String())
	if err != nil {
		return ""
	}
	if ip := net.ParseIP(host); ip == nil || ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/v1/report/"
}

// acquire takes the lock on the config directory. A daemon that is on its way
// out gives up its port first, and gets the time to end its sessions.
func acquire(path string) (*lockfile.Lock, error) {
	for deadline := time.Now().Add(lockLimit); ; time.Sleep(100 * time.Millisecond) {
		lock, err := lockfile.Acquire(path)
		if err == nil {
			return lock, nil
		}
		if !errors.Is(err, lockfile.ErrHeld) {
			return nil, fmt.Errorf("lock %s: %w", path, err)
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("another workyd uses %s", filepath.Dir(path))
		}
	}
}

// list splits a flag's comma-separated value.
func list(value string) []string {
	var out []string
	for item := range strings.SplitSeq(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func run() error {
	addr := flag.String("addr", "127.0.0.1:7433", "address to listen on")
	configDir := flag.String("config-dir", "", "directory for the daemon's own files (default: <user config dir>/worky)")
	tokenFile := flag.String("token-file", "", "path to the token file (default: <config dir>/token)")
	shareOn := flag.String("share", "", "comma-separated network interfaces to listen on as well, such as tailscale; used in place of the choice made in the app")
	allowOrigins := flag.String("allow-origin", "", "comma-separated web origins that may connect besides the app, such as a dev server")
	flag.Parse()

	dir := *configDir
	if dir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return fmt.Errorf("locate config directory: %w", err)
		}
		dir = filepath.Join(base, "worky")
	}
	version := buildVersion()
	logPath := filepath.Join(dir, "workyd.log")
	if file, err := logTo(logPath); err != nil {
		slog.Warn("logging to standard error only", "err", err)
	} else {
		defer file.Close()
	}
	path := *tokenFile
	if path == "" {
		path = filepath.Join(dir, "token")
	}
	token, err := auth.LoadOrCreateToken(path)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	lock, err := acquire(filepath.Join(dir, "workyd.lock"))
	if err != nil {
		return err
	}
	defer lock.Release()
	// Before anything is run, git included. A client that connects meanwhile
	// waits.
	environment := userenv.New()
	environment.Update()
	watcher, err := watch.New()
	if err != nil {
		return fmt.Errorf("watch files: %w", err)
	}
	defer watcher.Close()
	projects, err := project.Open(filepath.Join(dir, "projects.json"), watcher)
	if err != nil {
		return fmt.Errorf("load projects: %w", err)
	}
	defer projects.Close()
	sessions, err := session.Open(filepath.Join(dir, "sessions.json"), termlog.Options{})
	if err != nil {
		return fmt.Errorf("load sessions: %w", err)
	}
	defer sessions.Shutdown()
	sessions.SetEnvironment(environment)
	sessions.SetHold(outputHold)
	if executable, err := os.Executable(); err == nil {
		sessions.SetReporting(reportURL(ln.Addr()), executable)
	}

	bound, err := netip.ParseAddrPort(ln.Addr().String())
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	sharing := share.Options{Pick: list(*shareOn), Addr: bound}
	if len(sharing.Pick) == 0 {
		sharing.File = filepath.Join(dir, "network.json")
	}
	sharer, err := share.New(sharing)
	if err != nil {
		return fmt.Errorf("load network settings: %w", err)
	}
	defer sharer.Close()

	srv := &http.Server{
		Handler: server.New(server.Options{
			Token:          token,
			Version:        version,
			Sessions:       sessions,
			Projects:       projects,
			Watcher:        watcher,
			Sharer:         sharer,
			AllowedOrigins: list(*allowOrigins),
		}),
		// These end with the handshake of a WebSocket.
		ReadTimeout: 10 * time.Second,
		IdleTimeout: time.Minute,
	}

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	slog.Info("workyd listening", "addr", ln.Addr().String(), "version", version, "token_file", path, "log_file", logPath)
	sharer.Start(srv.Serve)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}

	sharer.Close()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
