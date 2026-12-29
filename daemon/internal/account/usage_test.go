package account

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/session"
)

func TestUsageOfClaude(t *testing.T) {
	f := start(t, nil)
	id := f.add(protocol.AgentClaude, "")
	usage := func(id string) protocol.AccountUsage {
		t.Helper()
		u, perr := f.Usage(context.Background(), id)
		if perr != nil {
			t.Fatal(perr)
		}
		return u
	}
	if u := usage(id); u.Primary != nil || u.Secondary != nil || u.At != nil {
		t.Errorf("before Claude has said anything: %+v", u)
	}
	for id, used := range map[string]int{"": 10, id: 90} {
		path, err := UsageFile(os.Getenv("HOME"), id)
		if err != nil {
			t.Fatal(err)
		}
		put(t, path, fmt.Sprintf(`{"rate_limits":{"seven_day":{"used_percentage":%d,"resets_at":2100000000}},"updatedAt":1766966400000}`, used))
	}
	for id, used := range map[string]float64{"claude": 10, id: 90} {
		u := usage(id)
		if u.Primary != nil || u.Secondary == nil || *u.Secondary.UsedPercent != used || u.Secondary.Duration != 10080 ||
			u.Secondary.Reset != 2100000000 || u.At == nil || *u.At != "2025-12-29T00:00:00Z" {
			t.Errorf("%s: %+v", id, u)
		}
	}
	_, perr := f.Usage(context.Background(), "a_0000000000000000")
	wantCode(t, "no such account", perr, protocol.ErrNotFound)
}

func TestUsageOfCodex(t *testing.T) {
	f := start(t, nil)
	used, asked := 40.0, ""
	f.Limits = func(_ context.Context, login session.Login) (protocol.RateLimits, *protocol.Error) {
		asked = login.Env[envCodexHome]
		return protocol.RateLimits{Primary: &protocol.RateWindow{UsedPercent: &used}}, nil
	}
	id := f.add(protocol.AgentCodex, "")
	if u, perr := f.Usage(context.Background(), id); perr != nil || u.At != nil || asked != "" {
		t.Errorf("with nobody signed in: %+v, %v, asked %q", u, perr, asked)
	}
	f.agents.set(id, session.Identity{SignedIn: true})
	f.List(protocol.AccountListParams{Check: true})
	wait(t, "signed in", func() bool { return f.account(id).State == protocol.AccountSignedIn })
	u, perr := f.Usage(context.Background(), id)
	if perr != nil || u.Primary == nil || *u.Primary.UsedPercent != used || u.At == nil || asked != filepath.Join(f.Dir, id) {
		t.Errorf("got %+v, %v, asked %q", u, perr, asked)
	}
}
