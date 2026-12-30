package codex

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/sirin-interact/worky/daemon/internal/guard"
)

// Codex speaks JSON-RPC over a WebSocket, without the field jsonrpc.

// maxMessage is the largest message taken. A list of steps has the output of
// their commands in it.
const maxMessage = 64 << 20

// message is anything the server sends: an answer, a notification or, with
// both an ID and a method, a request.
type message struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return e.Message }

var errGone = errors.New("the connection to Codex is gone")

// conn is a connection to a server.
type conn struct {
	ws   *websocket.Conn
	ctx  context.Context
	stop context.CancelFunc
	done chan struct{} // closed when reading has ended

	mu    sync.Mutex
	over  bool
	last  int64
	waits map[int64]func(message)
}

// dial connects to a server. network and address are those of its listener,
// and token what it wants to see, or "".
func dial(ctx context.Context, network, address, token string) (*conn, error) {
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, address)
		},
	}}
	header := http.Header{}
	if token != "" {
		header.Set("Authorization", "Bearer "+token)
	}
	ws, _, err := websocket.Dial(ctx, "ws://localhost/", &websocket.DialOptions{
		HTTPClient: client, HTTPHeader: header, CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(maxMessage)
	c := &conn{ws: ws, done: make(chan struct{}), waits: make(map[int64]func(message))}
	c.ctx, c.stop = context.WithCancel(context.Background())
	return c, nil
}

// read passes on what the server says until the connection ends. tell gets
// requests and notifications. It and the answers are called one after the
// other, in the order of the messages, and must not wait for an answer.
func (c *conn) read(tell func(message)) {
	defer close(c.done)
	for {
		_, data, err := c.ws.Read(c.ctx)
		if err != nil {
			break
		}
		var m message
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		if m.Method != "" {
			guard.Do("a message of Codex", func() { tell(m) })
			continue
		}
		id, err := strconv.ParseInt(string(m.ID), 10, 64)
		if err != nil {
			continue
		}
		c.mu.Lock()
		then := c.waits[id]
		delete(c.waits, id)
		c.mu.Unlock()
		if then != nil {
			guard.Do("an answer of Codex", func() { then(m) })
		}
	}
	c.stop()
	c.mu.Lock()
	c.over = true
	waits := c.waits
	c.waits = nil
	c.mu.Unlock()
	for _, then := range waits {
		then(message{Error: &rpcError{Message: errGone.Error()}})
	}
}

func (c *conn) close() {
	c.stop()
	_ = c.ws.CloseNow()
}

func (c *conn) write(ctx context.Context, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := c.ws.Write(ctx, websocket.MessageText, data); err != nil {
		return errGone
	}
	return nil
}

type object = map[string]any

// call sends a request and waits for the answer. then, if there is one, is
// called with the answer before any message that came after it.
func (c *conn) call(ctx context.Context, method string, params any, then func(result json.RawMessage)) error {
	answer := make(chan error, 1)
	c.mu.Lock()
	if c.over {
		c.mu.Unlock()
		return errGone
	}
	c.last++
	id := c.last
	c.waits[id] = func(m message) {
		if m.Error != nil {
			answer <- m.Error
			return
		}
		if then != nil {
			then(m.Result)
		}
		answer <- nil
	}
	c.mu.Unlock()
	forget := func() {
		c.mu.Lock()
		delete(c.waits, id)
		c.mu.Unlock()
	}
	// Not with ctx: when that ends within a write, the connection is lost.
	if err := c.write(c.ctx, object{"id": id, "method": method, "params": params}); err != nil {
		forget()
		return err
	}
	select {
	case err := <-answer:
		return err
	case <-ctx.Done():
		forget()
		return ctx.Err()
	}
}

// ask is call with the answer decoded into out.
func (c *conn) ask(ctx context.Context, method string, params, out any) error {
	var decoding error
	err := c.call(ctx, method, params, func(result json.RawMessage) { decoding = json.Unmarshal(result, out) })
	if err != nil {
		return err
	}
	return decoding
}

// answer answers a request of the server's.
func (c *conn) answer(id json.RawMessage, result any) error {
	return c.write(c.ctx, object{"id": id, "result": result})
}

// refused reports whether the server said no, rather than nothing.
func refused(err error) bool {
	var e *rpcError
	return errors.As(err, &e) && e.Message != errGone.Error()
}

// known returns the methods that a server names when it is asked for one that
// does not exist.
func known(err error) []string {
	var e *rpcError
	if !errors.As(err, &e) || !strings.Contains(e.Message, "unknown variant") {
		return nil
	}
	_, list, _ := strings.Cut(e.Message, "expected one of ")
	var out []string
	for i, part := range strings.Split(list, "`") {
		if i%2 == 1 {
			out = append(out, part)
		}
	}
	return out
}
