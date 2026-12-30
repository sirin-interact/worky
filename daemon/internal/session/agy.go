package session

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"strings"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// The most that Antigravity may say about its limits.
const maxAgyUsage = 64 << 10

var agyUsageSlot = make(chan struct{}, 1)

// ReadAgy asks the Antigravity CLI how much of its limits is used. That takes it
// a few seconds and no tokens. It is only done on request, and nothing about the
// account is passed on.
func ReadAgy(parent context.Context) (protocol.RateLimits, *protocol.Error) {
	var empty protocol.RateLimits
	select {
	case agyUsageSlot <- struct{}{}:
		defer func() { <-agyUsageSlot }()
	default:
		return empty, protocol.Errorf(protocol.ErrBusy, "an Antigravity usage request is in progress")
	}
	ctx, cancel := context.WithTimeout(parent, 25*time.Second)
	defer cancel()
	// Without a server of its own it leaves nothing running.
	cmd, err := agentProcess(ctx, Login{}, "agy", "--no-server", "usage", "--json")
	if errors.Is(err, exec.ErrNotFound) {
		return empty, protocol.Errorf(protocol.ErrNotFound, "Antigravity CLI not found")
	}
	var answer []byte
	if err == nil {
		answer, err = outputOf(cmd, maxAgyUsage)
	}
	if err == nil {
		var limits protocol.RateLimits
		if limits, err = agyLimits(answer); err == nil {
			return limits, nil
		}
	}
	return empty, protocol.Errorf(protocol.ErrIO, "could not read Antigravity limits; verify the CLI version and sign-in")
}

// outputOf runs a program and returns what it prints. More than limit bytes are
// an error.
func outputOf(cmd *exec.Cmd, limit int64) ([]byte, error) {
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(out, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = errors.New("too much output")
	}
	if err != nil {
		_ = cmd.Process.Kill()
	}
	return data, errors.Join(err, cmd.Wait())
}

// agyLimits takes the two windows for Google's own models out of the answer.
// Models of others that Antigravity offers have limits of their own.
func agyLimits(answer []byte) (protocol.RateLimits, error) {
	var limits protocol.RateLimits
	var result struct {
		Command struct {
			Data struct {
				Groups []struct {
					Buckets []struct {
						ID        string    `json:"id"`
						Window    string    `json:"window"`
						Remaining *float64  `json:"remaining_fraction"`
						Reset     time.Time `json:"reset_time"`
					} `json:"buckets"`
				} `json:"groups"`
			} `json:"data"`
		} `json:"command"`
	}
	if err := json.Unmarshal(answer, &result); err != nil {
		return limits, err
	}
	for _, group := range result.Command.Data.Groups {
		for _, bucket := range group.Buckets {
			if !strings.HasPrefix(bucket.ID, "gemini-") || bucket.Remaining == nil {
				continue
			}
			if *bucket.Remaining < 0 || *bucket.Remaining > 1 {
				return protocol.RateLimits{}, errors.New("invalid window")
			}
			used := 100 * (1 - *bucket.Remaining)
			window := &protocol.RateWindow{UsedPercent: &used}
			if !bucket.Reset.IsZero() {
				window.Reset = bucket.Reset.Unix()
			}
			switch bucket.Window {
			case "5h":
				window.Duration = 5 * 60
				limits.Primary = window
			case "weekly":
				window.Duration = 7 * 24 * 60
				limits.Secondary = window
			}
		}
	}
	if limits.Primary == nil && limits.Secondary == nil {
		return limits, errors.New("no limits")
	}
	return limits, nil
}
