//go:build !linux && !darwin

package main

import (
	"errors"
	"io"
)

var errNoService = errors.New("not on this system; the desktop app starts workyd here")

func stopService() (was bool, err error) { return false, errNoService }

func restartService() error { return errNoService }

func installService([]string, io.Writer) error { return errNoService }

func uninstallService(io.Writer) error { return errNoService }
