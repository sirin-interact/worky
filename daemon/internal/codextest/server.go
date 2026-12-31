package codextest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// methods are the ones that the server names when it is asked for another.
var methods = []string{
	"initialize", "thread/start", "thread/resume", "thread/unsubscribe", "thread/read", "thread/loaded/list", "thread/turns/list",
	"thread/items/list", "thread/items/read", "thread/settings/update", "thread/compact/start", "thread/backgroundTerminals/list",
	"thread/backgroundTerminals/terminate", "thread/backgroundTerminals/clean", "thread/fork", "turn/start", "turn/steer", "turn/interrupt", "review/start",
	"skills/list", "model/list", "account/read", "config/read", "config/value/write", "windowsSandbox/readiness",
}

type server struct {
	mu      sync.Mutex
	clients []*client
	threads map[string]*thread
	asks    map[int64]*ask
	last    int64
}

type client struct {
	ws      *websocket.Conn
	out     chan []byte
	follows map[string]bool
}

type thread struct {
	ID       string   `json:"id"`
	Cwd      string   `json:"cwd"`
	Parent   string   `json:"parent"`
	Path     string   `json:"path"`
	Attached string   `json:"attached,omitempty"` // to the one it is beside
	Spawned  string   `json:"spawned,omitempty"`  // by this turn of its parent
	Items    []object `json:"items"`              // with the field turnId
	Settings object   `json:"settings"`
	Total    int64    `json:"total"`
	Size     int64    `json:"size"`

	loaded  bool
	turn    *turn
	ended   object   // the last turn that is over
	running []object // items that have begun
	shells  map[string]context.CancelFunc
}

type turn struct {
	id     string
	ctx    context.Context
	cancel context.CancelFunc
	kind   string        // that takes no messages: Compact or Review
	steer  []object      // messages that were sent meanwhile
	moved  chan struct{} // closed when there is one
}

type ask struct {
	id     int64
	thread string
	method string
	params object
	answer chan json.RawMessage
}

func randomHex(n int) string {
	b := make([]byte, n/2)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func newID() string {
	h := fmt.Sprintf("%012x", time.Now().UnixMilli()) + "7" + randomHex(4)[:3] + "a" + randomHex(4)[:3] + randomHex(12)
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

func serve(args []string) int {
	like, address := os.Getenv(EnvLike), option(args, "--listen")
	network, where, ok := strings.Cut(address, "://")
	switch {
	case like == Old || !ok:
		fmt.Fprintf(os.Stderr, "error: invalid value '%s' for '--listen <URL>'\n\nUsage: codex app-server [OPTIONS]\n\nFor more information, try '--help'.\n", address)
		return 2
	case like == Breaks || like == Ports && network == "unix":
		fmt.Fprintln(os.Stderr, "Error: path is not private to the current user")
		return 1
	case like == Hangs:
		time.Sleep(time.Hour)
	}
	if conf := readConfig(); conf.Fails > 0 {
		conf.Fails--
		_ = conf.write()
		fmt.Fprintln(os.Stderr, "Error: it does not start this time")
		return 1
	}
	if network == "ws" {
		network = "tcp"
	}
	token, _ := os.ReadFile(option(args, "--ws-token-file"))
	if network == "tcp" && len(token) == 0 {
		fmt.Fprintln(os.Stderr, "Error: the stand-in wants a token on a port")
		return 1
	}
	l, err := net.Listen(network, where)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		return 1
	}
	s := &server{threads: make(map[string]*thread), asks: make(map[int64]*ask)}
	err = http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if network == "tcp" && r.Header.Get("Authorization") != "Bearer "+string(token) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		s.client(ws)
	}))
	fmt.Fprintln(os.Stderr, "Error:", err)
	return 1
}

func (s *server) client(ws *websocket.Conn) {
	ws.SetReadLimit(16 << 20)
	c := &client{ws: ws, out: make(chan []byte, 100000), follows: make(map[string]bool)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for {
			select {
			case p := <-c.out:
				if ws.Write(ctx, websocket.MessageText, p) != nil {
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	s.mu.Lock()
	s.clients = append(s.clients, c)
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.clients = slices.DeleteFunc(s.clients, func(o *client) bool { return o == c })
		s.mu.Unlock()
	}()
	for {
		_, data, err := ws.Read(ctx)
		if err != nil {
			return
		}
		var m struct {
			ID     *int64          `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
		}
		if json.Unmarshal(data, &m) != nil || m.ID == nil {
			continue
		}
		s.mu.Lock()
		if m.Method == "" {
			s.answered(*m.ID, m.Result)
			s.mu.Unlock()
			continue
		}
		result, then, err := s.request(c, m.Method, m.Params)
		if err != nil {
			code := -32600
			if strings.HasSuffix(err.Error(), "not supported yet") {
				code = -32601
			}
			c.send(object{"id": *m.ID, "error": object{"code": code, "message": err.Error()}})
		} else {
			c.send(object{"id": *m.ID, "result": result})
		}
		if then != nil {
			then()
		}
		s.mu.Unlock()
	}
}

func (c *client) send(v any) {
	data, _ := json.Marshal(v)
	select {
	case c.out <- data:
	default:
	}
}

// tell sends a notification to those who follow a conversation, and everybody
// with "". The caller holds s.mu, as for all that follows.
func (s *server) tell(id, method string, params object) {
	for _, c := range s.clients {
		if id == "" || c.follows[id] {
			c.send(object{"method": method, "params": params, "emittedAtMs": time.Now().UnixMilli()})
		}
	}
}

// answered takes the first answer to a request, and drops any other.
func (s *server) answered(id int64, result json.RawMessage) {
	if a := s.asks[id]; a != nil {
		s.resolve(a)
		a.answer <- result
	}
}

func (s *server) resolve(a *ask) {
	delete(s.asks, a.id)
	s.tell(a.thread, "serverRequest/resolved", object{"threadId": a.thread, "requestId": a.id})
	s.status(s.threads[a.thread])
}

func (s *server) status(t *thread) {
	is := object{"type": "idle"}
	if t.turn != nil {
		flags := []string{}
		for _, a := range s.asks {
			if a.thread == t.ID {
				flags = append(flags, "waitingOnApproval")
			}
		}
		is = object{"type": "active", "activeFlags": flags}
	}
	s.tell("", "thread/status/changed", object{"threadId": t.ID, "status": is})
}

func (t *thread) info() object {
	is := object{"type": "idle"}
	if t.turn != nil {
		is = object{"type": "active", "activeFlags": []string{}}
	}
	out := object{
		"id": t.ID, "cwd": t.Cwd, "ephemeral": false, "parentThreadId": nil, "threadSource": "user", "model": t.Settings["model"],
		"reasoningEffort": t.Settings["effort"], "status": is, "source": "vscode", "preview": "", "turns": []any{},
	}
	if t.Parent != "" {
		out["parentThreadId"], out["threadSource"] = t.Parent, "subagent"
		out["source"] = object{"subAgent": object{"thread_spawn": object{"parent_thread_id": t.Parent, "agent_path": t.Path}}}
	}
	out["attachedToThreadId"] = nil
	if t.Attached != "" {
		out["attachedToThreadId"] = t.Attached
	}
	return out
}

// putAway forgets a conversation some time after the last client has left it,
// and tells everybody.
func (s *server) putAway(t *thread) {
	go func() {
		<-after(3 * time.Second)
		s.mu.Lock()
		defer s.mu.Unlock()
		if !t.loaded || t.turn != nil || slices.ContainsFunc(s.clients, func(c *client) bool { return c.follows[t.ID] }) {
			return
		}
		t.loaded = false
		s.tell("", "thread/status/changed", object{"threadId": t.ID, "status": object{"type": "notLoaded"}})
		s.tell("", "thread/closed", object{"threadId": t.ID})
	}()
}

// Conversations are kept in files, for a server that comes later.
func threadFile(id string) string { return filepath.Join(home(), "threads", id+".json") }

func (t *thread) save() {
	_ = os.MkdirAll(filepath.Join(home(), "threads"), 0o700)
	data, _ := json.Marshal(t)
	_ = os.WriteFile(threadFile(t.ID)+".new", data, 0o600)
	_ = os.Rename(threadFile(t.ID)+".new", threadFile(t.ID))
}

func (s *server) thread(id string) *thread {
	if t := s.threads[id]; t != nil {
		return t
	}
	data, err := os.ReadFile(threadFile(id))
	t := &thread{}
	if err != nil || json.Unmarshal(data, t) != nil {
		return nil
	}
	t.shells = make(map[string]context.CancelFunc)
	s.threads[id] = t
	return t
}

func (s *server) newThread(cwd, model string) *thread {
	t := &thread{ID: newID(), Cwd: cwd, loaded: true, shells: make(map[string]context.CancelFunc), Settings: object{
		"model": model, "effort": "low", "approvalPolicy": "on-request", "approvalsReviewer": "user",
		"sandboxPolicy":     object{"type": "workspaceWrite", "writableRoots": []any{}, "networkAccess": false, "excludeSlashTmp": false, "excludeTmpdirEnvVar": false},
		"collaborationMode": object{"mode": "default", "settings": object{"model": model, "reasoning_effort": "low", "developer_instructions": "Any"}},
	}}
	s.threads[t.ID] = t
	return t
}

type params struct {
	ThreadID, TurnID, ExpectedTurnID, ClientUserMessageID string
	Cwd, Model, KeyPath, ProcessID, SortDirection         string
	AttachToSource                                        bool
	Value                                                 any
	Input                                                 []object
	ItemIDs                                               []string
	Cursor                                                string
	Limit                                                 int
	Target                                                object
}

func (s *server) request(c *client, method string, raw json.RawMessage) (result any, then func(), err error) {
	var p params
	_ = json.Unmarshal(raw, &p)
	has := methods
	if os.Getenv(EnvLike) == Lacks {
		has = slices.DeleteFunc(slices.Clone(methods), func(m string) bool { return m == "thread/items/read" })
	}
	if !slices.Contains(has, method) {
		return nil, nil, fmt.Errorf("Invalid request: unknown variant `%s`, expected one of `%s`", method, strings.Join(has, "`, `"))
	}
	switch method {
	case "initialize":
		return object{"userAgent": "worky/" + version() + " (stand-in)", "codexHome": home(), "platformOs": "none"}, nil, nil
	case "config/read":
		return object{"config": object{"projects": readConfig().Projects, "sandbox_workspace_write": nil}, "origins": object{}}, nil, nil
	case "config/value/write":
		path, ok := strings.CutPrefix(p.KeyPath, `projects."`)
		path, ok2 := strings.CutSuffix(path, `".trust_level`)
		if !ok || !ok2 {
			return nil, nil, fmt.Errorf("Invalid request: no such key")
		}
		conf := readConfig()
		conf.Projects[strings.NewReplacer(`\\`, `\`, `\"`, `"`).Replace(path)] = map[string]string{"trust_level": fmt.Sprint(p.Value)}
		return object{"status": "ok"}, nil, conf.write()
	case "account/read":
		if os.Getenv(EnvLike) == Nobody {
			return object{"account": nil, "requiresOpenaiAuth": true}, nil, nil
		}
		return object{"account": object{"type": "chatgpt"}, "requiresOpenaiAuth": true}, nil, nil
	case "windowsSandbox/readiness":
		if os.Getenv(EnvLike) == Bare {
			return object{"status": "notConfigured"}, nil, nil
		}
		return object{"status": "ready"}, nil, nil
	case "model/list":
		list := []any{}
		for _, name := range []string{"gpt-6.3-astra", "gpt-6-luna"} {
			list = append(list, object{"id": name, "model": name, "supportedReasoningEfforts": []any{object{"reasoningEffort": "low"}, object{"reasoningEffort": "high"}}})
		}
		return object{"data": list}, nil, nil
	case "skills/list":
		return object{"data": []any{object{"skills": []any{object{"name": "tidy", "description": "Tidy up", "path": filepath.Join(home(), "skills", "tidy", "SKILL.md"), "enabled": true}}}}}, nil, nil
	case "thread/start":
		t := s.newThread(p.Cwd, p.Model)
		c.follows[t.ID] = true
		return object{"thread": t.info(), "model": p.Model}, func() { s.tell("", "thread/started", object{"thread": t.info()}) }, nil
	case "thread/loaded/list":
		ids := []string{}
		for id, t := range s.threads {
			if t.loaded {
				ids = append(ids, id)
			}
		}
		return object{"data": ids}, nil, nil
	}
	t := s.thread(p.ThreadID)
	if t == nil {
		return nil, nil, fmt.Errorf("thread not found: %s", p.ThreadID)
	}
	switch method {
	case "thread/read":
		return object{"thread": t.info()}, nil, nil
	case "thread/resume":
		if len(t.Items) == 0 && t.Parent == "" {
			return nil, nil, fmt.Errorf("no rollout found for thread id %s", t.ID)
		}
		first := !t.loaded
		if first && p.Model != "" { // one that is open takes no options
			t.Settings["model"] = p.Model
		}
		t.loaded, c.follows[t.ID] = true, true
		out := object{"thread": t.info(), "sandbox": t.Settings["sandboxPolicy"], "reasoningEffort": t.Settings["effort"]}
		for _, key := range []string{"model", "approvalPolicy", "approvalsReviewer", "collaborationMode"} {
			out[key] = t.Settings[key]
		}
		return out, func() {
			if first {
				s.status(t)
			}
			for _, it := range t.running {
				if t.turn != nil && it["turnId"] == t.turn.id || os.Getenv(EnvLike) == Replays {
					c.send(object{"method": "item/started", "params": object{"threadId": t.ID, "turnId": it["turnId"], "item": it}})
				}
			}
			s.tell("", "thread/goal/cleared", object{"threadId": t.ID})
			for _, a := range s.asks {
				if a.thread == t.ID {
					c.send(object{"id": a.id, "method": a.method, "params": a.params})
				}
			}
		}, nil
	case "thread/unsubscribe":
		delete(c.follows, t.ID)
		s.putAway(t)
		return object{"status": "unsubscribed"}, nil, nil
	case "thread/fork":
		// Only one that is on its own is announced.
		side := s.newThread(t.Cwd, t.Settings["model"].(string))
		side.Items = slices.Clone(t.Items)
		c.follows[side.ID] = true
		if p.AttachToSource {
			side.Attached = t.ID
			return object{"thread": side.info()}, nil, nil
		}
		return object{"thread": side.info()}, func() { s.tell("", "thread/started", object{"thread": side.info()}) }, nil
	case "thread/turns/list":
		list := []any{}
		if t.turn != nil {
			list = append(list, object{"id": t.turn.id, "status": "inProgress", "items": []any{}})
		} else if t.ended != nil {
			list = append(list, t.ended)
		}
		return object{"data": list}, nil, nil
	case "thread/items/list":
		return t.list(p)
	case "thread/items/read":
		list := []any{}
		for _, it := range t.Items {
			if slices.Contains(p.ItemIDs, it["id"].(string)) && it["turnId"] == p.TurnID {
				list = append(list, object{"turnId": it["turnId"], "item": it})
			}
		}
		return object{"data": list}, nil, nil
	case "thread/settings/update":
		var change object
		_ = json.Unmarshal(raw, &change)
		delete(change, "threadId")
		for key, value := range change {
			t.Settings[key] = value
		}
		return object{}, func() {
			s.tell(t.ID, "thread/settings/updated", object{"threadId": t.ID, "threadSettings": t.Settings})
		}, nil
	case "thread/compact/start":
		return object{}, func() { s.play(t, nil, "/compact") }, nil
	case "review/start":
		id := s.begin(t)
		t.turn.kind = "Review"
		return object{"turn": object{"id": id, "status": "inProgress"}}, func() { s.begun(t); s.go_(t, "review") }, nil
	case "turn/start":
		if t.turn != nil && t.turn.kind != "" {
			return nil, nil, fmt.Errorf("failed to submit turn input: ActiveTurnNotSteerable { turn_kind: %s }", t.turn.kind)
		}
		if t.turn != nil { // it is said into that one
			t.turn.take(p)
			return object{"turn": object{"id": t.turn.id, "status": "inProgress"}}, nil, nil
		}
		id := s.begin(t)
		return object{"turn": object{"id": id, "status": "inProgress"}}, func() {
			s.begun(t)
			s.user(t, p.ClientUserMessageID, p.Input)
			s.go_(t, words(p.Input))
		}, nil
	case "turn/steer":
		if t.turn == nil || t.turn.id != p.ExpectedTurnID {
			return nil, nil, fmt.Errorf("no active turn to steer")
		}
		if t.Parent != "" {
			return nil, nil, fmt.Errorf("this agent takes no direct input")
		}
		if t.turn.kind != "" {
			return nil, nil, fmt.Errorf("cannot steer a %s turn", strings.ToLower(t.turn.kind))
		}
		if words(p.Input) != "lost" {
			t.turn.take(p)
		}
		return object{"turnId": t.turn.id}, nil, nil
	case "turn/interrupt":
		if t.turn == nil || t.turn.id != p.TurnID {
			return nil, nil, fmt.Errorf("no active turn to interrupt")
		}
		t.turn.cancel()
		return object{}, nil, nil
	case "thread/backgroundTerminals/clean", "thread/backgroundTerminals/terminate":
		for id, end := range t.shells {
			if p.ProcessID == "" || p.ProcessID == id {
				end()
			}
		}
		return object{"terminated": true}, nil, nil
	case "thread/backgroundTerminals/list":
		list := []any{}
		for id := range t.shells {
			list = append(list, object{"processId": id})
		}
		return object{"data": list}, nil, nil
	}
	return nil, nil, fmt.Errorf("the stand-in has no %s", method)
}

// list gives a page of the items, from the end on. The cursor is how many
// there are before it.
func (t *thread) list(p params) (any, func(), error) {
	if len(t.Items) == 0 {
		return nil, nil, fmt.Errorf("thread/items/list is not supported yet")
	}
	if p.SortDirection != "desc" {
		return nil, nil, fmt.Errorf("the stand-in lists from the end only")
	}
	at := len(t.Items)
	if p.Cursor != "" {
		var err error
		if at, err = strconv.Atoi(p.Cursor); err != nil || at > len(t.Items) {
			return nil, nil, fmt.Errorf("invalid cursor: %s", p.Cursor)
		}
	}
	list := []any{}
	for ; at > 0 && len(list) < max(1, p.Limit); at-- {
		it := t.Items[at-1]
		list = append(list, object{"turnId": it["turnId"], "item": it})
	}
	out := object{"data": list, "nextCursor": nil}
	if at > 0 {
		out["nextCursor"] = strconv.Itoa(at)
	}
	return out, nil, nil
}

func words(input []object) string {
	var out []string
	for _, part := range input {
		if text, ok := part["text"].(string); ok {
			out = append(out, text)
		}
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// take puts a message down that the turn has still to read.
func (t *turn) take(p params) {
	t.steer = append(t.steer, object{"clientId": p.ClientUserMessageID, "input": p.Input})
	if len(t.steer) == 1 {
		close(t.moved)
	}
}

// begin makes a turn, which begun tells of and go_ fills.
func (s *server) begin(t *thread) string {
	ctx, cancel := context.WithCancel(context.Background())
	t.turn = &turn{id: newID(), ctx: ctx, cancel: cancel, moved: make(chan struct{})}
	return t.turn.id
}

func (s *server) begun(t *thread) {
	s.status(t)
	s.tell(t.ID, "turn/started", object{"threadId": t.ID, "turn": object{"id": t.turn.id, "status": "inProgress"}})
}

func (s *server) go_(t *thread, text string) { go s.play(t, t.turn, text) }

func (s *server) user(t *thread, client string, input []object) {
	it := s.start(t, object{"type": "userMessage", "clientId": client, "content": input})
	s.finish(t, it)
}

// start tells that an item has begun.
func (s *server) start(t *thread, it object) object {
	if it["id"] == nil {
		it["id"] = "item_" + randomHex(12)
	}
	if it["turnId"] == nil && t.turn != nil {
		it["turnId"] = t.turn.id
	} else if it["turnId"] == nil {
		it["turnId"] = newID()
	}
	it["startedAtMs"] = time.Now().UnixMilli()
	t.running = append(t.running, it)
	s.tell(t.ID, "item/started", object{"threadId": t.ID, "turnId": it["turnId"], "item": it})
	return it
}

// finish tells that it has ended. From then on it is in the list.
func (s *server) finish(t *thread, it object) {
	it["completedAtMs"] = time.Now().UnixMilli()
	t.running = slices.DeleteFunc(t.running, func(o object) bool { return o["id"] == it["id"] })
	t.Items = append(t.Items, it)
	s.tell(t.ID, "item/completed", object{"threadId": t.ID, "turnId": it["turnId"], "item": it})
	t.save()
}
