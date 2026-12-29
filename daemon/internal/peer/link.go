package peer

import (
	"bufio"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	// MaxFrame is the most that one message takes.
	MaxFrame = 1 << 20

	writeLimit = 30 * time.Second
)

var (
	errFrame = errors.New("a frame is too large")
	errEnded = errors.New("the other end has hung up")
)

// Link is a connection with frames on it: their length in four bytes, and
// JSON.
type Link struct {
	net.Conn
	reader *bufio.Reader
	mu     sync.Mutex // held while a frame is written
}

func newLink(c net.Conn) *Link { return &Link{Conn: c, reader: bufio.NewReaderSize(c, 4<<10)} }

// Cut ends the connection without a goodbye, for which the other end would
// have to listen.
func (l *Link) Cut() {
	if c, ok := l.Conn.(*tls.Conn); ok {
		c.NetConn().Close()
		return
	}
	l.Close()
}

// ReadFrame reads a message of at most limit bytes into v.
func (l *Link) ReadFrame(v any, limit int, wait time.Duration) error {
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
	if err := json.NewDecoder(body).Decode(v); err != nil {
		return err
	}
	_, err := io.Copy(io.Discard, body)
	return err
}

// WriteFrame sends a message.
func (l *Link) WriteFrame(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(data) > MaxFrame {
		return errFrame
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.SetWriteDeadline(time.Now().Add(writeLimit)); err != nil {
		return err
	}
	buffers := net.Buffers{binary.BigEndian.AppendUint32(nil, uint32(len(data))), data}
	_, err = buffers.WriteTo(l.Conn)
	return err
}

// stream is what comes after the frames, for something else to go on with.
type stream struct{ *Link }

func (s stream) Read(p []byte) (int, error) {
	n, err := s.reader.Read(p)
	if err == io.EOF {
		// Whatever is sent over it says by itself when it is complete. An
		// ordinary end would let half a message pass for a whole one.
		err = &net.OpError{Op: "read", Net: "tcp", Err: errEnded}
	}
	return n, err
}

// Stream returns the connection without the frames. Both ends have to be at the
// same place: no more frames are read or written.
func (l *Link) Stream() (net.Conn, error) {
	if err := l.SetDeadline(time.Time{}); err != nil {
		return nil, err
	}
	return stream{l}, nil
}

// OneLine cleans what is shown in one line: a title or a name.
func OneLine(s string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return Printable(r)
	}, strings.ToValidUTF8(s, ""))), " ")
}

// Printable drops the characters that turn the direction of a text around, and
// the tags that are never drawn. With them a text could show something else
// than an agent gets to read.
func Printable(r rune) rune {
	if r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 || r >= 0xe0000 && r <= 0xe007f {
		return -1
	}
	return r
}

// Shorten makes one line of a text, of so many characters at most.
func Shorten(s string, most int) string {
	s = OneLine(s)
	if runes := []rune(s); len(runes) > most {
		s = strings.TrimSpace(string(runes[:most]))
	}
	return s
}
