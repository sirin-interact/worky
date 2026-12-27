package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// How long a service that was just installed may take to answer. The user's
// login shell is asked for its environment first.
const startLimit = 20 * time.Second

// service has the system start the daemon when the user logs in, and start
// it again when it crashes. args after install are the daemon's flags.
func service(args []string, w io.Writer) error {
	const say = "say install, restart or uninstall"
	if len(args) == 0 {
		return errors.New(say)
	}
	command := args[0]
	if command != "install" && len(args) > 1 {
		return fmt.Errorf("unexpected argument %q", args[1])
	}
	switch command {
	case "install", "uninstall":
	case "restart":
		return restartService()
	default:
		return fmt.Errorf("no such command %q; %s", command, say)
	}
	// Both end the daemon that runs, and with it this very command, half way
	// through.
	if inSession() {
		return errors.New("this terminal is a session of the daemon and ends with it; use another one")
	}
	if command == "uninstall" {
		return uninstallService(w)
	}

	// Checked here, where the user sees what is wrong with them.
	o, err := parseOptions(args[1:], w)
	if err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(self); err == nil {
		self = resolved
	}
	was, err := stopService()
	if err != nil {
		return err
	}
	wait := time.Duration(0)
	if was {
		wait = stopLimit
	}
	// A daemon that is not a service would keep the new one from starting.
	if !awaitGone(o.dir, wait) {
		return errors.New("a daemon runs already; end it with workyd stop first, which ends the programs in its sessions")
	}
	if err := installService(append([]string{self}, o.given...), w); err != nil {
		return err
	}
	if !awaitAnswer(o.dir, startLimit) {
		return fmt.Errorf("the service is installed and does not answer; %s may say why", filepath.Join(o.dir, logName))
	}
	return nil
}

// inSession reports whether this command runs in a session of a daemon.
func inSession() bool { return os.Getenv("WORKY_REPORT") != "" }

var errNotInstalled = errors.New("workyd is not installed as a service")

// tell runs one of the system's own commands.
func tell(name string, args ...string) error {
	_, err := ask(name, args...)
	return err
}

// ask runs one of the system's own commands and returns what it prints.
func ask(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

// writeUnit writes the file that describes the service.
func writeUnit(path, text string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(text), 0o644)
}

// systemdUnit describes the service to systemd. command is the program and
// its arguments.
func systemdUnit(command []string) string {
	quoted := make([]string, len(command))
	for i, arg := range command {
		arg = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%", "\n", `\n`).Replace(arg)
		if i > 0 { // variables are not looked for in the program's path
			arg = strings.ReplaceAll(arg, "$", "$$")
		}
		quoted[i] = `"` + arg + `"`
	}
	// Only the daemon is told to stop, and ends its sessions itself. When the
	// machine runs out of memory and the system kills what an agent built,
	// the others go on.
	return `[Unit]
Description=Worky daemon
StartLimitIntervalSec=60
StartLimitBurst=5

[Service]
ExecStart=` + strings.Join(quoted, " ") + `
Restart=on-failure
RestartSec=2
KillMode=mixed
OOMPolicy=continue
TimeoutStopSec=30

[Install]
WantedBy=default.target
`
}

const launchdLabel = "com.worky.workyd"

// launchdPlist describes the service to launchd. session is the kind of login
// it belongs to: Aqua with a desktop, Background without.
func launchdPlist(command []string, session string) string {
	var args strings.Builder
	for _, arg := range command {
		args.WriteString("\t\t<string>")
		args.WriteString(strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(arg))
		args.WriteString("</string>\n")
	}
	// Without a ProcessType, the agents would be slowed down like background
	// work.
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + launchdLabel + `</string>
	<key>ProgramArguments</key>
	<array>
` + args.String() + `	</array>
	<key>LimitLoadToSessionType</key>
	<string>` + session + `</string>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<dict>
		<key>SuccessfulExit</key>
		<false/>
	</dict>
	<key>ProcessType</key>
	<string>Interactive</string>
	<key>ExitTimeOut</key>
	<integer>30</integer>
</dict>
</plist>
`
}
