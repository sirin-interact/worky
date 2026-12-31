package peer

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"slices"
	"strings"
	"time"
)

// A route is a way to another daemon: "tcp://" and an address, or "relay://"
// and a relay at which the one with the key waits. What goes over a route is
// encrypted between the two daemons. A daemon leaves out the routes it does not
// know.
var dialers = map[string]func(ctx context.Context, address, key string) (net.Conn, error){
	"tcp": func(ctx context.Context, address, _ string) (net.Conn, error) {
		return (&net.Dialer{KeepAlive: 30 * time.Second}).DialContext(ctx, "tcp", address)
	},
	relayScheme: dialRelay,
}

const (
	maxRoutes = 12
	// DialLimit is how long reaching another daemon may take.
	DialLimit = 10 * time.Second
	// How long one route is ahead of the next.
	dialGap = 200 * time.Millisecond
)

// Dial reaches the daemon with the given key over whichever route is first.
// Nothing is said to any other that answers there.
func (i *Identity) Dial(ctx context.Context, key string, routes []string) (*Link, error) {
	ctx, cancel := context.WithTimeout(ctx, DialLimit)
	defer cancel()
	type result struct {
		conn *tls.Conn
		err  error
	}
	results := make(chan result)
	tried, direct, relays := 0, 0, 0
	for _, route := range routes {
		scheme, address, _ := strings.Cut(route, "://")
		connect := dialers[scheme]
		if connect == nil || tried == maxRoutes {
			continue
		}
		// A relay is the longer way, so the direct ones go first. When none of
		// them leads there, that shows only after a long time.
		wait := time.Duration(direct) * dialGap
		if scheme == relayScheme {
			wait = min(wait, relayHead) + time.Duration(relays)*relayGap
			relays++
		} else {
			direct++
		}
		tried++
		go func() {
			conn, err := func() (*tls.Conn, error) {
				select {
				case <-time.After(wait):
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				raw, err := connect(ctx, address, key)
				if err != nil {
					return nil, err
				}
				conn := tls.Client(raw, i.config(key))
				if err := conn.HandshakeContext(ctx); err != nil {
					raw.Close()
					return nil, err
				}
				return conn, nil
			}()
			select {
			case results <- result{conn, err}:
			case <-ctx.Done():
				if conn != nil {
					conn.Close()
				}
			}
		}()
	}
	err := errors.New("no way to the host is known")
	for ; tried > 0; tried-- {
		select {
		case r := <-results:
			if r.err == nil {
				return newLink(r.conn), nil
			}
			err = r.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return nil, err
}

// CleanRoutes bounds what another daemon says about where it is.
func CleanRoutes(routes []string) []string {
	routes = slices.DeleteFunc(slices.Clone(routes), func(r string) bool { return len(r) > 255 || !strings.Contains(r, "://") })
	return routes[:min(len(routes), maxRoutes)]
}
