// Command workyd is the Worky daemon. One runs per machine and owns the
// sessions on it.
//
// With the name of a command it does something else, mostly by asking the
// daemon that runs. See usage.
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
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/account"
	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/auth"
	"github.com/sirin-interact/worky/daemon/internal/claude"
	"github.com/sirin-interact/worky/daemon/internal/codex"
	"github.com/sirin-interact/worky/daemon/internal/device"
	"github.com/sirin-interact/worky/daemon/internal/folders"
	"github.com/sirin-interact/worky/daemon/internal/lockfile"
	"github.com/sirin-interact/worky/daemon/internal/logfile"
	"github.com/sirin-interact/worky/daemon/internal/orchestration"
	"github.com/sirin-interact/worky/daemon/internal/peer"
	"github.com/sirin-interact/worky/daemon/internal/project"
	"github.com/sirin-interact/worky/daemon/internal/server"
	"github.com/sirin-interact/worky/daemon/internal/session"
	"github.com/sirin-interact/worky/daemon/internal/statefile"
	"github.com/sirin-interact/worky/daemon/internal/team"
	"github.com/sirin-interact/worky/daemon/internal/termlog"
	"github.com/sirin-interact/worky/daemon/internal/userenv"
	"github.com/sirin-interact/worky/daemon/internal/watch"
	"github.com/sirin-interact/worky/daemon/internal/workercli"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

// The daemon's files in its config directory. The packages that keep the
// others name them.
const (
	logName  = "workyd.log"
	lockName = "workyd.lock"
	runName  = "workyd.json"
)

const (
	// The log file starts over when it reaches this size.
	maxLog = 4 << 20

	// How long a new session's output waits for a client to take the size.
	outputHold = time.Second

	// How long another daemon in the same directory may take to leave.
	lockLimit = 15 * time.Second
)

const usage = `workyd is the daemon that owns the sessions of Worky on this machine.

  workyd [flags]                   run the daemon
  workyd status                    say whether it runs, and what uses it
  workyd link                      let another device in, with a link and a QR code
  workyd devices                   list the devices that may come in
  workyd devices remove NAME       lock one of them out
  workyd stop                      end it and the programs in its sessions
  workyd token                     print the token a client on this machine needs
  workyd service install [flags]   have the system run it (Linux and macOS)
  workyd service restart           end it and start it again, as after an update
  workyd service uninstall         undo the installation
  workyd report                    tell the daemon what an agent is doing, from a hook
  workyd ask [--async] "question"  ask from a Worky task
  workyd check ID | wait ID        check for an answer or wait for it
  workyd share TASK TOPIC "fact"   send one update to a worker in this run
  workyd inbox                     see peers, pending updates and receipts
  workyd ack SEQ applied|skipped    report how you handled an update
  workyd usage claude              keep an agent's usage limits, from its status line
  workyd version                   print the version

The commands take -config-dir if the daemon was started with it.

Flags of the daemon:
`

// commands are what workyd does besides running the daemon.
var commands = map[string]func(args []string) error{
	"status":  func(args []string) error { return status(args, os.Stdout) },
	"stop":    func(args []string) error { return stop(args, os.Stdout) },
	"token":   func(args []string) error { return printToken(args, os.Stdout) },
	"link":    func(args []string) error { return linkDevice(args, os.Stdout, takesColours(os.Stdout)) },
	"devices": func(args []string) error { return devices(args, os.Stdout) },
	"service": func(args []string) error { return service(args, os.Stdout) },
	"report":  func(args []string) error { return report(args, os.Stdin) },
	"ask":     func(args []string) error { return workercli.Run("ask", args) },
	"check":   func(args []string) error { return workercli.Run("check", args) },
	"wait":    func(args []string) error { return workercli.Run("wait", args) },
	"note":    func(args []string) error { return workercli.Run("note", args) },
	"share":   func(args []string) error { return workercli.Run("share", args) },
	"inbox":   func(args []string) error { return workercli.Run("inbox", args) },
	"ack":     func(args []string) error { return workercli.Run("ack", args) },
	"usage": func(args []string) error {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		return importUsage(args, home, account.Of(os.Getenv("CLAUDE_CONFIG_DIR")), os.Stdin, os.Stdout)
	},
	"version": func([]string) error { fmt.Println(buildVersion()); return nil },
	"help":    func([]string) error { help(os.Stdout); return nil },
	// What the daemon has the user's shell run. See package userenv.
	userenv.PrintCommand: func([]string) error { return userenv.Print() },
}

func main() {
	args := os.Args[1:]
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		command, ok := commands[args[0]]
		if !ok {
			fmt.Fprintf(os.Stderr, "workyd: no command %q; see workyd help\n", args[0])
			os.Exit(2)
		}
		if err := command(args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(os.Stderr, "workyd %s: %v\n", args[0], err)
			os.Exit(1)
		}
		return
	}

	o, err := parseOptions(args, os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		os.Exit(2) // the flag package has said why
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	beFrugal()
	if err := run(ctx, o); err != nil {
		slog.Error("workyd stopped", "err", err)
		os.Exit(1)
	}
}

func help(w io.Writer) {
	fmt.Fprint(w, usage)
	flags, _ := newFlags(w)
	flags.PrintDefaults()
}

// options is how the daemon is started.
type options struct {
	addr         string
	dir          string
	tokenFile    string
	share        string
	teamShare    string
	relay        string
	allowOrigins string
	search       string
	runSlots     int
	idleExit     time.Duration
	// given has the flags that start another daemon the same way, whatever
	// directory and environment that starts in.
	given []string
}

func newFlags(w io.Writer) (*flag.FlagSet, *options) {
	o := &options{}
	flags := flag.NewFlagSet("workyd", flag.ContinueOnError)
	flags.SetOutput(w)
	flags.Usage = func() { help(w) }
	flags.StringVar(&o.addr, "addr", "127.0.0.1:7433", "address to listen on")
	flags.StringVar(&o.dir, "config-dir", "", "directory for the daemon's own files (default: worky in the user's config directory)")
	flags.StringVar(&o.tokenFile, "token-file", "", "path to the token file (default: token in the config directory)")
	flags.StringVar(&o.share, "share", "", "does nothing any more; workyd link connects other devices")
	flags.StringVar(&o.teamShare, "team-share", "all", "comma-separated network interfaces on which other devices and the members of a team reach this one, such as tailscale; all: every private one, none: this machine only")
	flags.StringVar(&o.relay, "relay", "", "comma-separated host names of the relays through which they reach it when they are in no network with it, in place of Worky's own; none: without")
	flags.StringVar(&o.allowOrigins, "allow-origin", "", "comma-separated web origins that may connect besides the app, such as a dev server")
	flags.StringVar(&o.search, "search", "all", "where folders are looked for by name: on all disks of this machine, or in the user's home only")
	flags.IntVar(&o.runSlots, "run-slots", 2, "maximum simultaneous active workers and verifiers (1-16)")
	flags.DurationVar(&o.idleExit, "idle-exit", 0, "end after this long without a client or a session (0: never)")
	return flags, o
}

// parseOptions reads the daemon's flags. What is wrong with them is written
// to w, as the flag package does.
func parseOptions(args []string, w io.Writer) (*options, error) {
	flags, o := newFlags(w)
	if err := flags.Parse(args); err != nil {
		return nil, err
	}
	err := o.complete(flags)
	if err != nil {
		fmt.Fprintln(w, "workyd:", err)
		return nil, err
	}
	return o, nil
}

// complete fills in what the flags leave open.
func (o *options) complete(flags *flag.FlagSet) (err error) {
	if o.runSlots < 1 || o.runSlots > 16 {
		return fmt.Errorf("-run-slots must be between 1 and 16")
	}
	if o.search != "all" && o.search != "home" {
		return errors.New("-search must be all or home")
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	if o.relay != "none" {
		if err := peer.CheckRelays(list(o.relay)); err != nil {
			return fmt.Errorf("-relay: %w", err)
		}
	}
	if o.idleExit < 0 {
		return errors.New("idle-exit must not be negative")
	}
	if o.dir, err = configDir(o.dir); err != nil {
		return err
	}
	if o.tokenFile == "" {
		o.tokenFile = filepath.Join(o.dir, "token")
	} else if o.tokenFile, err = filepath.Abs(o.tokenFile); err != nil {
		return err
	}
	// Always there: what is the default here need not be the default where
	// the other daemon starts.
	o.given = []string{"-config-dir=" + o.dir}
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "config-dir", "share":
		case "token-file":
			o.given = append(o.given, "-token-file="+o.tokenFile)
		default:
			o.given = append(o.given, "-"+f.Name+"="+f.Value.String())
		}
	})
	return nil
}

// configDir returns the directory with the daemon's files. dir is what the
// user said, or "".
func configDir(dir string) (string, error) {
	if dir != "" {
		return filepath.Abs(dir)
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("locate config directory: %w", err)
	}
	return filepath.Join(base, "worky"), nil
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

// localAddr returns where a program on this machine reaches the daemon that
// listens on addr.
func localAddr(addr net.Addr) string {
	host, port, err := net.SplitHostPort(addr.String())
	if err != nil {
		return ""
	}
	if ip := net.ParseIP(host); ip == nil || ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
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

// beFrugal has Go take less memory than it would for a server. The daemon runs
// all day next to what the user is working with, and mostly waits. What it does
// takes little computing, so collecting garbage more often, and for four
// processors rather than all there are, is not felt.
func beFrugal() {
	if os.Getenv("GOMAXPROCS") == "" {
		runtime.GOMAXPROCS(min(runtime.GOMAXPROCS(0), 4))
	}
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(50)
	}
}

// run is the daemon. It ends with ctx, or when a client asks for that.
func run(ctx context.Context, o *options) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	dir := o.dir
	version := buildVersion()
	logPath := filepath.Join(dir, logName)
	if file, err := logTo(logPath); err != nil {
		slog.Warn("logging to standard error only", "err", err)
	} else {
		defer file.Close()
	}
	token, err := auth.LoadOrCreateToken(o.tokenFile)
	if err != nil {
		return err
	}

	ln, err := net.Listen("tcp", o.addr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	defer ln.Close()
	lock, err := acquire(filepath.Join(dir, lockName))
	if err != nil {
		return err
	}
	defer lock.Release()
	// For the commands and the app, which look here for the daemon.
	runFile := filepath.Join(dir, runName)
	// One that crashed can have left an address there that is another program's now.
	_ = statefile.Remove(runFile)
	if err := statefile.Write(runFile, running{PID: os.Getpid(), Addr: localAddr(ln.Addr()), TokenFile: o.tokenFile, Service: o.idleExit == 0}); err != nil {
		if o.idleExit != 0 {
			return fmt.Errorf("the app will not find this daemon: %w", err)
		}
		slog.Warn("workyd status and stop will not find this daemon", "err", err)
	}
	defer func() { _ = statefile.Remove(runFile) }()
	// Before anything is run, git included. A client that connects meanwhile
	// waits.
	account.ForgetInherited()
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
	// They end after the terminals that show them.
	codexes := codex.NewServers(filepath.Join(dir, "codex"))
	defer codexes.Close()
	sessions, err := session.Open(filepath.Join(dir, "sessions.json"), termlog.Options{})
	if err != nil {
		return fmt.Errorf("load sessions: %w", err)
	}
	defer sessions.Shutdown()
	sessions.SetEnvironment(environment)
	sessions.SetHold(outputHold)
	go sessions.Doze(ctx)
	if executable, err := os.Executable(); err == nil {
		sessions.SetReporting("http://"+localAddr(ln.Addr())+"/v1/report/", executable)
		sessions.SetHooks("http://"+localAddr(ln.Addr())+"/v1/hook", claude.Works)
		go claude.Prepare()
	}
	sessions.SetCodex(codexes.Start)
	// The agents that the app can show, each by its own source.
	agents := agentview.New(sessions, filepath.Join(dir, "sent"), claude.New, codexes.New)
	sessions.SetFiles(filepath.Join(dir, "sent"))
	defer agents.Close()
	accounts, err := account.Open(account.Options{
		File: filepath.Join(dir, "accounts.json"), Dir: filepath.Join(dir, "accounts"), Projects: projects,
	})
	if err != nil {
		return fmt.Errorf("load accounts: %w", err)
	}
	defer accounts.Close()
	runs, err := orchestration.Open(dir, projects, sessions, o.runSlots)
	if err != nil {
		return fmt.Errorf("open run store: %w", err)
	}
	defer runs.Close()
	runs.BindWorkerAPI(ln.Addr())

	teamShare := list(o.teamShare)
	if slices.Contains(teamShare, "none") {
		teamShare = nil
	}
	if o.share != "" {
		slog.Warn("-share does nothing any more: workyd link connects other devices, over an encrypted connection")
	}
	// Nothing else depends on these three.
	var teams *team.Manager
	var devices *device.Manager
	reach := peer.Options{File: filepath.Join(dir, "teams", "identity.json"), Share: teamShare}
	switch relays := list(o.relay); {
	case len(relays) == 0:
		reach.Relays, reach.RelayFile = peer.OwnRelays, filepath.Join(dir, "relays.json")
	case o.relay != "none":
		reach.Relays = relays
	}
	port, err := peer.New(reach)
	if err != nil {
		slog.Error("teams and other devices are not available", "err", err)
	} else {
		defer port.Close()
		if teams, err = team.Open(team.Options{
			Dir: filepath.Join(dir, "teams"), Projects: projects, Port: port, Origin: project.Origin, UserName: project.UserName,
		}); err != nil {
			slog.Error("teams are not available", "err", err)
		} else {
			defer teams.Close()
		}
		if devices, err = device.Open(device.Options{File: filepath.Join(dir, "devices.json"), Port: port}); err != nil {
			slog.Error("other devices are not available", "err", err)
		} else {
			defer devices.Close()
		}
	}

	finder := folders.New
	if o.search == "home" {
		finder = folders.AtHome
	}
	srv := &http.Server{
		Handler: server.New(server.Options{
			Runs:           runs,
			Accounts:       accounts,
			Teams:          teams,
			Devices:        devices,
			Agents:         agents,
			Token:          token,
			Version:        version,
			Sessions:       sessions,
			Projects:       projects,
			Watcher:        watcher,
			Folders:        finder,
			AllowedOrigins: list(o.allowOrigins),
			Stop:           cancel,
		}),
		// These end with the handshake of a WebSocket.
		ReadTimeout: 10 * time.Second,
		IdleTimeout: time.Minute,
	}

	if o.idleExit > 0 {
		gate := &idleGate{next: srv.Handler, last: time.Now()}
		srv.Handler = gate
		go gate.wait(ctx, o.idleExit, func() bool {
			return len(sessions.List()) > 0 || runs.Busy() || teams != nil && teams.Busy() || devices != nil && devices.Busy()
		}, cancel)
	}

	errc := make(chan error, 1)
	runs.Start()
	go func() { errc <- srv.Serve(ln) }()
	slog.Info("workyd listening", "addr", ln.Addr().String(), "version", version, "token_file", o.tokenFile, "log_file", logPath)
	if devices != nil {
		devices.Start(srv.Handler)
	}

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}

	if devices != nil {
		devices.Close()
	}
	slog.Info("workyd is stopping")
	runs.Stop()
	agents.Close() // which ends the calls of hooks that wait for an answer
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelShutdown()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Warn("requests were cut off", "err", err)
		_ = srv.Close()
	}
	if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
