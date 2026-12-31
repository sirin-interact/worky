package device

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/sirin-interact/worky/daemon/internal/peer"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

const (
	linkPrefix = "worky://device/"
	// A QR code of more than this has modules that are too small to read when
	// it is shown at 160 pixels.
	maxLink = 300
	// The ways to this device that a link has. All of them come with the
	// welcome.
	maxLinkRoutes = 4
	maxName       = 60 // characters
	maxLinkName   = 36 // bytes
	minLinkName   = 12
	// The port that a link does not spell out.
	usualPort = 7434
)

// invitation is what a link says.
type invitation struct {
	Version int      `json:"v"`
	Key     string   `json:"k"` // the fingerprint of the key of the device it leads to
	Secret  string   `json:"s"`
	Name    string   `json:"n"`
	Routes  []string `json:"r"`
}

var secretPattern = regexp.MustCompile(`^[A-Z2-7]{26}$`)

// link writes the invitation down. When it is too long, the unlikeliest ways
// are left out, and then the end of the name.
func (i invitation) link() string {
	for len(i.Name) > maxLinkName {
		_, last := utf8.DecodeLastRuneInString(i.Name)
		i.Name = i.Name[:len(i.Name)-last]
	}
	// A relay is always in it: it works when none of the others does.
	var routes, relays []string
	for _, route := range i.Routes {
		if peer.ThroughRelay(route) {
			relays = append(relays, route)
		} else {
			routes = append(routes, brief(route))
		}
	}
	relays = relays[:min(len(relays), 2)]
	routes = routes[:min(len(routes), maxLinkRoutes-len(relays))]
	for {
		i.Routes = append(slices.Clone(routes), relays...)
		data, err := json.Marshal(i)
		if err != nil {
			panic(err) // it is a plain struct
		}
		link := linkPrefix + base64.RawURLEncoding.EncodeToString(data)
		switch {
		case len(link) <= maxLink:
			return link
		case len(routes) > 1:
			routes = routes[:len(routes)-1]
		case len(i.Name) > minLinkName:
			_, last := utf8.DecodeLastRuneInString(i.Name)
			i.Name = i.Name[:len(i.Name)-last]
		case len(relays) > 1:
			relays = relays[:1]
		case len(relays) > 0 && len(routes) > 0:
			routes = nil
		default:
			return link
		}
	}
}

// brief shortens a route for a link: tcp and the usual port go without saying.
func brief(route string) string {
	address, tcp := strings.CutPrefix(route, "tcp://")
	if !tcp {
		return route
	}
	if to, err := netip.ParseAddrPort(address); err == nil && to.Port() == usualPort {
		return to.Addr().String()
	}
	return address
}

func full(route string) string {
	if strings.Contains(route, "://") {
		return route
	}
	if addr, err := netip.ParseAddr(route); err == nil {
		route = netip.AddrPortFrom(addr, usualPort).String()
	}
	return "tcp://" + route
}

func parseLink(link string) (invitation, *protocol.Error) {
	var i invitation
	// Messengers break long lines.
	link = strings.Join(strings.Fields(link), "")
	raw, ok := strings.CutPrefix(link, linkPrefix)
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if !ok || len(link) > 4096 || err != nil || json.Unmarshal(data, &i) != nil {
		return i, protocol.Errorf(protocol.ErrInvalidRequest, "this is not a link to a device")
	}
	if i.Version != 1 {
		return i, protocol.Errorf(protocol.ErrUnsupportedProtocol, "the link is from a newer Worky")
	}
	if !peer.KeyPattern.MatchString(i.Key) || !secretPattern.MatchString(i.Secret) {
		return i, protocol.Errorf(protocol.ErrInvalidRequest, "this is not a link to a device")
	}
	i.Name = peer.Shorten(i.Name, maxName)
	for n, route := range i.Routes {
		i.Routes[n] = full(route)
	}
	i.Routes = peer.CleanRoutes(i.Routes)
	return i, nil
}

// String keeps the secret out of a log.
func (i invitation) String() string { return fmt.Sprintf("a link to %s", i.Key) }
