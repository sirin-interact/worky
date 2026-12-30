package team

import (
	"time"

	"github.com/sirin-interact/worky/daemon/internal/peer"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// What members' daemons and the host's say to each other. It is not part of
// the protocol with the app, which only talks to its own daemon. Fields that
// are not known are ignored, so both can be of different versions. What cannot
// be ignored takes a new number.
const wireVersion = 1

const (
	maxFrame = peer.MaxFrame
	// The most a member may send: one command.
	maxCommand = 128 << 10

	// How long an answer may wait until the one before is sent.
	writeLimit = 30 * time.Second
)

// Tests lower these. A member says something at least every pingEvery, and
// either end gives up on the other after silence.
var (
	pingEvery = 25 * time.Second
	silence   = 70 * time.Second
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

// said is what a member says. The first one is its hello, which is how the
// port knows that a connection is about a team. A host reads nothing else, as a
// list can take much more memory than the text it comes in.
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

// link is a connection to a member or a host.
type link struct{ *peer.Link }

func (l *link) read(limit int, wait time.Duration) (f frame, err error) {
	return f, l.ReadFrame(&f, limit, wait)
}

func (l *link) write(f frame) error { return l.WriteFrame(f) }
