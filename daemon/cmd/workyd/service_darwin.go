package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func plistPath() (string, error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", launchdLabel+".plist"), err
}

// domains are where a user's services live: with the desktop, or without one
// when the user has only logged in over ssh.
func domains() (gui, user string) {
	uid := strconv.Itoa(os.Getuid())
	return "gui/" + uid, "user/" + uid
}

// stopService stops the service and reports whether it was installed.
func stopService() (was bool, err error) {
	gui, user := domains()
	for _, domain := range []string{gui, user} {
		service := domain + "/" + launchdLabel
		if tell("launchctl", "print", service) != nil {
			continue // it is not there
		}
		was = true
		_ = tell("launchctl", "bootout", service)
		// launchd lets go of it a while after the program is gone, and takes
		// no new one before that.
		for deadline := time.Now().Add(stopLimit); tell("launchctl", "print", service) == nil; {
			if time.Now().After(deadline) {
				return was, fmt.Errorf("launchd does not let go of %s", service)
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	return was, nil
}

func restartService() error {
	gui, user := domains()
	for _, domain := range []string{gui, user} {
		service := domain + "/" + launchdLabel
		if tell("launchctl", "print", service) != nil {
			continue
		}
		// launchd can do all of it in one go, and may kill the daemon for
		// that. Asked to end first, the daemon gets to end its sessions. But
		// one of those can be where this command runs, and nobody would be
		// left to start the daemon again.
		if inSession() || !endGently(service) {
			return tell("launchctl", "kickstart", "-k", service)
		}
		return tell("launchctl", "kickstart", service)
	}
	return errNotInstalled
}

// endGently asks the service's program to end and reports whether it did.
func endGently(service string) bool {
	_ = tell("launchctl", "kill", "SIGTERM", service)
	for deadline := time.Now().Add(stopLimit); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if state, err := ask("launchctl", "print", service); err != nil || !strings.Contains(state, "state = running") {
			return true
		}
	}
	return false
}

func installService(command []string, w io.Writer) error {
	path, err := plistPath()
	if err != nil {
		return err
	}
	gui, user := domains()
	domain, session := gui, "Aqua"
	if tell("launchctl", "print", gui) != nil {
		domain, session = user, "Background"
	}
	if err := writeUnit(path, launchdPlist(command, session)); err != nil {
		return err
	}
	// Someone may have turned it off, which launchd remembers.
	if err := tell("launchctl", "enable", domain+"/"+launchdLabel); err != nil {
		return err
	}
	// Right after another one was taken out, this can fail for a moment.
	for attempt := 1; ; attempt++ {
		err := tell("launchctl", "bootstrap", domain, path)
		if err == nil {
			break
		}
		if attempt == 5 {
			return err
		}
		time.Sleep(time.Second)
	}
	fmt.Fprintf(w, "workyd is the launch agent %s, described in %s\n", launchdLabel, path)
	return nil
}

func uninstallService(w io.Writer) error {
	path, err := plistPath()
	if err != nil {
		return err
	}
	was, err := stopService()
	if err != nil {
		return err
	}
	if err := os.Remove(path); errors.Is(err, os.ErrNotExist) && !was {
		fmt.Fprintln(w, "workyd is not installed as a service")
		return nil
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	fmt.Fprintln(w, "workyd is no longer a service")
	return nil
}
