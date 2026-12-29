package team

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/statefile"
)

// identity is the key this daemon proves itself with, to members and to
// hosts. What it proves holds whatever the connection goes through.
type identity struct {
	cert tls.Certificate
	// id is the fingerprint of the key. Members go by it.
	id string
	// port is where the lists kept here are served.
	port uint16
}

type storedIdentity struct {
	Cert []byte `json:"cert"`
	Key  []byte `json:"key"`
	Port uint16 `json:"port"`
}

// loadIdentity reads the identity, or returns nil when there is none yet.
func loadIdentity(file string) (*identity, error) {
	var saved storedIdentity
	// A broken file is not replaced: every team knows this daemon by its key.
	if err := statefile.Read(file, &saved); err != nil || len(saved.Key) == 0 {
		return nil, err
	}
	key, err := x509.ParsePKCS8PrivateKey(saved.Key)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", file, err)
	}
	cert, err := x509.ParseCertificate(saved.Cert)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", file, err)
	}
	return &identity{
		cert: tls.Certificate{Certificate: [][]byte{saved.Cert}, PrivateKey: key, Leaf: cert},
		id:   fingerprint(cert), port: saved.Port,
	}, nil
}

func createIdentity(file string, port uint16) (*identity, error) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	// Nobody looks at anything but the key.
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "worky"},
		NotBefore: time.Unix(0, 0), NotAfter: time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC),
	}
	cert, err := x509.CreateCertificate(rand.Reader, template, template, public, private)
	if err != nil {
		return nil, err
	}
	key, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		return nil, err
	}
	if err := statefile.Write(file, storedIdentity{Cert: cert, Key: key, Port: port}); err != nil {
		return nil, err
	}
	return loadIdentity(file)
}

func fingerprint(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func equal(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// peer returns who is at the other end, once the handshake is done.
func peer(c *tls.Conn) string {
	certs := c.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return ""
	}
	return fingerprint(certs[0])
}

// tlsConfig has both ends show their keys. The certificates are signed by
// nobody else, and TLS itself makes sure that a peer has the key of the one it
// shows. want is the only peer that will do, or "" for any.
func (i *identity) tlsConfig(want string) *tls.Config {
	return &tls.Config{
		MinVersion:             tls.VersionTLS13,
		Certificates:           []tls.Certificate{i.cert},
		ClientAuth:             tls.RequireAnyClientCert,
		InsecureSkipVerify:     true, // VerifyConnection does it, by the key
		SessionTicketsDisabled: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 {
				return errors.New("no certificate")
			}
			if want != "" && !equal(fingerprint(state.PeerCertificates[0]), want) {
				return errOther
			}
			return nil
		},
	}
}

var errOther = errors.New("another device answers there")

// A route is a way to a host: "tcp://" and an address. Other kinds can be
// added, such as one through a relay. A relay would only pass the bytes on:
// what goes over a route is encrypted between the two daemons. A daemon leaves
// out the routes it does not know.
var dialers = map[string]func(ctx context.Context, address string) (net.Conn, error){
	"tcp": func(ctx context.Context, address string) (net.Conn, error) {
		return (&net.Dialer{KeepAlive: 30 * time.Second}).DialContext(ctx, "tcp", address)
	},
}

const (
	maxRoutes = 12
	// How long reaching a host may take, and how long one route is ahead of
	// the next.
	dialLimit = 10 * time.Second
	dialGap   = 200 * time.Millisecond
)

// dial reaches the host with the given key over whichever route is first.
func (i *identity) dial(ctx context.Context, host string, routes []string) (*tls.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, dialLimit)
	defer cancel()
	type result struct {
		conn *tls.Conn
		err  error
	}
	results := make(chan result)
	tried := 0
	for _, route := range routes {
		scheme, address, _ := strings.Cut(route, "://")
		connect := dialers[scheme]
		if connect == nil || tried == maxRoutes {
			continue
		}
		wait := time.Duration(tried) * dialGap
		tried++
		go func() {
			conn, err := func() (*tls.Conn, error) {
				select {
				case <-time.After(wait):
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				raw, err := connect(ctx, address)
				if err != nil {
					return nil, err
				}
				conn := tls.Client(raw, i.tlsConfig(host))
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
				return r.conn, nil
			}
			err = r.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return nil, err
}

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

var (
	teamPattern = regexp.MustCompile(`^t_[A-Z2-7]{16}$`)
	keyPattern  = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
)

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
	if !teamPattern.MatchString(i.Team) || !keyPattern.MatchString(i.Host) || !idPattern.MatchString(i.Secret) {
		return i, protocol.Errorf(protocol.ErrInvalidRequest, "this is not an invitation")
	}
	i.Name, i.Routes = cleanName(i.Name), cleanRoutes(i.Routes)
	return i, nil
}

// cleanRoutes bounds what another daemon says about where it is.
func cleanRoutes(routes []string) []string {
	routes = slices.DeleteFunc(slices.Clone(routes), func(r string) bool { return len(r) > 255 || !strings.Contains(r, "://") })
	return routes[:min(len(routes), maxRoutes)]
}
