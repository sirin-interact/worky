package team

import (
	"encoding/base64"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/sirin-interact/worky/daemon/internal/peer"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// invitation is what a link says.
type invitation struct {
	Version int      `json:"v"`
	Team    string   `json:"t"`
	Name    string   `json:"n"`
	Host    string   `json:"k"` // the fingerprint of the host's key
	Secret  string   `json:"s"`
	Routes  []string `json:"r"`
}

const linkPrefix = "worky://team/"

var teamPattern = regexp.MustCompile(`^t_[A-Z2-7]{16}$`)

func (i invitation) link() string {
	return linkPrefix + base64.RawURLEncoding.EncodeToString(encode(i))
}

func parseLink(link string) (invitation, *protocol.Error) {
	var i invitation
	// Messengers break long lines.
	link = strings.Join(strings.Fields(link), "")
	raw, ok := strings.CutPrefix(link, linkPrefix)
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if !ok || len(link) > 4096 || err != nil || json.Unmarshal(data, &i) != nil {
		return i, protocol.Errorf(protocol.ErrInvalidRequest, "this is not an invitation")
	}
	if i.Version != 1 {
		return i, protocol.Errorf(protocol.ErrUnsupportedProtocol, "the invitation is from a newer Worky")
	}
	// The ID becomes the name of a directory.
	if !teamPattern.MatchString(i.Team) || !peer.KeyPattern.MatchString(i.Host) || !idPattern.MatchString(i.Secret) {
		return i, protocol.Errorf(protocol.ErrInvalidRequest, "this is not an invitation")
	}
	i.Name, i.Routes = cleanName(i.Name), peer.CleanRoutes(i.Routes)
	return i, nil
}
