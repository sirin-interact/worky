package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const unitName = "workyd.service"

// unitPath returns where the user's systemd looks for units. That need not be
// where this shell's variables point.
func unitPath() (string, error) {
	env, err := ask("systemctl", "--user", "show-environment")
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(env) {
		if config, ok := strings.CutPrefix(strings.TrimSpace(line), "XDG_CONFIG_HOME="); ok && filepath.IsAbs(config) {
			return filepath.Join(config, "systemd", "user", unitName), nil
		}
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".config", "systemd", "user", unitName), err
}

// stopService stops the service and reports whether it was installed.
func stopService() (was bool, err error) {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return false, errors.New("this needs systemd; run workyd from your own init system instead")
	}
	path, err := unitPath()
	if err != nil {
		return false, err
	}
	if _, err := os.Stat(path); err != nil {
		return false, nil
	}
	// This fails for a unit systemd has not read yet, which does not run.
	_ = tell("systemctl", "--user", "stop", unitName)
	return true, nil
}

func restartService() error {
	path, err := unitPath()
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); err != nil {
		return errNotInstalled
	}
	return tell("systemctl", "--user", "restart", unitName)
}

func installService(command []string, w io.Writer) error {
	path, err := unitPath()
	if err != nil {
		return err
	}
	if err := writeUnit(path, systemdUnit(command)); err != nil {
		return err
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", unitName}, {"restart", unitName}} {
		if err := tell("systemctl", append([]string{"--user"}, args...)...); err != nil {
			return err
		}
	}
	fmt.Fprintf(w, "workyd is the user service %s, described in %s\n", unitName, path)
	fmt.Fprintln(w, "It ends when you log out. To keep it running, and to start it with the machine:")
	fmt.Fprintln(w, "  loginctl enable-linger")
	return nil
}

func uninstallService(w io.Writer) error {
	was, err := stopService()
	if err != nil {
		return err
	}
	if !was {
		fmt.Fprintln(w, "workyd is not installed as a service")
		return nil
	}
	path, err := unitPath()
	if err != nil {
		return err
	}
	// This fails for a unit that was never enabled.
	_ = tell("systemctl", "--user", "disable", unitName)
	if err := os.Remove(path); err != nil {
		return err
	}
	if err := tell("systemctl", "--user", "daemon-reload"); err != nil {
		return err
	}
	fmt.Fprintln(w, "workyd is no longer a service")
	return nil
}
