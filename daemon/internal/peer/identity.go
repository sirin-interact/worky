// Package peer connects this daemon with those on other machines, for whatever
// they have to do with each other: a team's list, or the devices of one user.
//
// Every daemon has a key, and knows the others by theirs. The connections are
// TLS 1.3 with both keys shown. This package finds out who is at the other end.
// Whether that one may come in is for the packages that use it to say.
package peer

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/statefile"
)

// KeyPattern matches the fingerprint of a key.
var KeyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

// Identity is the key this daemon proves itself with, to those that connect
// and to those it connects to. What it proves holds whatever the connection
// goes through.
type Identity struct {
	cert tls.Certificate
	// ID is the fingerprint of the key. The others go by it.
	ID string
	// port is where they reach this daemon.
	port uint16
}

type storedIdentity struct {
	Cert []byte `json:"cert"`
	Key  []byte `json:"key"`
	Port uint16 `json:"port"`
}

// LoadIdentity reads the identity, or returns nil when there is none yet.
func LoadIdentity(file string) (*Identity, error) {
	var saved storedIdentity
	// A broken file is not replaced: all the others know this daemon by its key.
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
	return &Identity{
		cert: tls.Certificate{Certificate: [][]byte{saved.Cert}, PrivateKey: key, Leaf: cert},
		ID:   fingerprint(cert), port: saved.Port,
	}, nil
}

// CreateIdentity makes a key and writes it to a file.
func CreateIdentity(file string) (*Identity, error) {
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
	if err := statefile.Write(file, storedIdentity{Cert: cert, Key: key}); err != nil {
		return nil, err
	}
	return LoadIdentity(file)
}

func fingerprint(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// Equal compares secrets, in the same time whatever they have in common.
func Equal(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// NewSecret returns what an invitation or a link proves itself with: 130
// random bits.
func NewSecret() string { return rand.Text() }

// other returns who is at the other end, once the handshake is done.
func other(c *tls.Conn) string {
	certs := c.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return ""
	}
	return fingerprint(certs[0])
}

// config has both ends show their keys. The certificates are signed by nobody
// else, and TLS itself makes sure that a peer has the key of the one it shows.
// want is the only peer that will do, or "" for any.
func (i *Identity) config(want string) *tls.Config {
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
			if want != "" && !Equal(fingerprint(state.PeerCertificates[0]), want) {
				return errOther
			}
			return nil
		},
	}
}

var errOther = errors.New("another device answers there")
