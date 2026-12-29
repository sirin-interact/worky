package account

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/statefile"
)

// Limit is how much of one limit is used, the way Claude tells its status line.
type Limit struct {
	Used  *float64 `json:"used_percentage"`
	Reset int64    `json:"resets_at,omitempty"`
}

// Snapshot is what is kept of what Claude tells its status line. That may carry
// private paths, so nothing else of it is decoded.
type Snapshot struct {
	Limits struct {
		Five *Limit `json:"five_hour,omitempty"`
		Week *Limit `json:"seven_day,omitempty"`
	} `json:"rate_limits"`
	Updated int64 `json:"updatedAt"`
}

// UsageFile returns where the Snapshot of an account is, or that of the user's
// own login when id is "". home is the user's home directory.
func UsageFile(home, id string) (string, error) {
	name := "claude.json"
	if id != "" {
		if !validID(id) {
			return "", fmt.Errorf("no account %q", id)
		}
		name = "claude-" + id + ".json"
	}
	return filepath.Join(home, ".worky", "usage", name), nil
}

// Usage returns how much of its limits an account has used. Claude says so
// while it works, so for an account that has not been used for a while that is
// from then. Codex is asked, and asks its provider.
func (m *Manager) Usage(ctx context.Context, id string) (protocol.AccountUsage, *protocol.Error) {
	m.mu.Lock()
	a := m.find(id)
	m.mu.Unlock()
	if a == nil {
		return protocol.AccountUsage{}, protocol.Errorf(protocol.ErrNotFound, "no account %q", id)
	}
	if a.Agent == protocol.AgentCodex {
		return m.codexUsage(ctx, a)
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return protocol.AccountUsage{}, protocol.Errorf(protocol.ErrIO, "%v", err)
	}
	if a.own {
		id = ""
	}
	path, err := UsageFile(home, id)
	if err != nil {
		return protocol.AccountUsage{}, protocol.Errorf(protocol.ErrInternal, "%v", err)
	}
	var known Snapshot
	if err := statefile.Read(path, &known); err != nil {
		return protocol.AccountUsage{}, protocol.Errorf(protocol.ErrIO, "read what is known of the limits: %v", err)
	}
	var usage protocol.AccountUsage
	usage.Primary, usage.Secondary = known.Limits.Five.window(5*60), known.Limits.Week.window(7*24*60)
	if usage.Primary != nil || usage.Secondary != nil {
		usage.At = at(time.UnixMilli(known.Updated))
	}
	return usage, nil
}

func at(t time.Time) *string {
	text := t.UTC().Format(time.RFC3339)
	return &text
}

func (l *Limit) window(minutes int) *protocol.RateWindow {
	if l == nil || l.Used == nil {
		return nil
	}
	return &protocol.RateWindow{UsedPercent: l.Used, Duration: minutes, Reset: l.Reset}
}

func (m *Manager) codexUsage(ctx context.Context, a *account) (protocol.AccountUsage, *protocol.Error) {
	// One at a time, and not in a directory that is being removed.
	m.askMu.Lock()
	defer m.askMu.Unlock()
	m.mu.Lock()
	removing, out := a.removing, a.State == protocol.AccountSignedOut
	m.mu.Unlock()
	if removing {
		return protocol.AccountUsage{}, protocol.Errorf(protocol.ErrNotFound, "the account %q is being removed", a.ID)
	}
	if out || ctx.Err() != nil {
		return protocol.AccountUsage{}, nil
	}
	limits, perr := m.Limits(ctx, m.loginOf(a))
	if perr != nil {
		return protocol.AccountUsage{}, perr
	}
	return protocol.AccountUsage{RateLimits: limits, At: at(time.Now())}, nil
}
