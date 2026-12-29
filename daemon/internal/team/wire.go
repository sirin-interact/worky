package team

import (
	"bufio"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// What members' daemons and the host's say to each other. It is not part of
// the protocol with the app, which only talks to its own daemon. Fields that
// are not known are ignored, so both can be of different versions. What cannot
// be ignored takes a new number.
const wireVersion = 1

const (
	maxFrame = 1 << 20
	// The most that is read from someone who is not known yet.
	maxGreeting = 4 << 10
	// The most a member may send: one command.
	maxCommand = 128 << 10

	writeLimit = 30 * time.Second
)

// Tests lower these. A member says something at least every pingEvery, and
// either end gives up on the other after silence.
var (
	pingEvery = 25 * time.Second
	silence   = 70 * time.Second
	greeting  = 10 * time.Second
)

type hello struct {
	Version int    `json:"version"`
	Team    string `json:"team"`
	Name    string `json:"name"`
	Secret  string `json:"secret,omitempty"`
	// What the member's copy is at.
	Epoch int64 `json:"epoch"`
	Rev   int64 `json:"rev"`
}

type welcome struct {
	Name   string   `json:"name"`
	Repo   string   `json:"repo"`
	Routes []string `json:"routes"`
}

type reply struct {
	ID    string          `json:"id"`
	Error *protocol.Error `json:"error,omitempty"`
}

// said is what a member says. A host reads nothing else, as a list can take
// much more memory than the text it comes in.
type said struct {
	Hello   *hello                `json:"hello,omitempty"`
	Command *protocol.TeamCommand `json:"command,omitempty"`
	Leave   bool                  `json:"leave,omitempty"`
}

// frame is a message of either end. An empty one is a ping, or its answer.
type frame struct {
	said

	// From the host.
	Welcome *welcome            `json:"welcome,omitempty"`
	Delta   *protocol.TeamDelta `json:"delta,omitempty"`
	Online  []string            `json:"online,omitempty"`
	Reply   *reply              `json:"reply,omitempty"`
	// Refused comes before the host closes the connection.
	Refused *protocol.Error `json:"refused,omitempty"`
}

var errFrame = errors.New("a frame is too large")

// link is a connection with frames on it: their length in four bytes, and
// JSON.
type link struct {
	net.Conn
	reader *bufio.Reader
	mu     sync.Mutex // held while a frame is written
}

func newLink(c net.Conn) *link { return &link{Conn: c, reader: bufio.NewReaderSize(c, 4<<10)} }

// cut ends the connection without a goodbye, for which the other end would
// have to listen.
func (l *link) cut() {
	if c, ok := l.Conn.(*tls.Conn); ok {
		c.NetConn().Close()
		return
	}
	l.Close()
}

func (l *link) read(limit int, wait time.Duration) (f frame, err error) {
	return f, l.readInto(&f, limit, wait)
}

func (l *link) readInto(f any, limit int, wait time.Duration) error {
	if err := l.SetReadDeadline(time.Now().Add(wait)); err != nil {
		return err
	}
	var size [4]byte
	if _, err := io.ReadFull(l.reader, size[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(size[:])
	if n > uint32(limit) {
		return errFrame
	}
	// Decoded from the connection, so that what is announced takes no memory
	// before it is there.
	body := io.LimitReader(l.reader, int64(n))
	if err := json.NewDecoder(body).Decode(f); err != nil {
		return err
	}
	_, err := io.Copy(io.Discard, body)
	return err
}

func (l *link) write(f frame) error {
	data := encode(f)
	if len(data) > maxFrame {
		return errFrame
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.SetWriteDeadline(time.Now().Add(writeLimit)); err != nil {
		return err
	}
	buffers := net.Buffers{binary.BigEndian.AppendUint32(nil, uint32(len(data))), data}
	_, err := buffers.WriteTo(l.Conn)
	return err
}
