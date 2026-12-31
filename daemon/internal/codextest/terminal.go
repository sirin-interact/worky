package codextest

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/x/term"
	"github.com/coder/websocket"
)

// What the terminal says at its end.
const exitWords = "Disconnected."

func exit() { os.Exit(1) }

// screen is the terminal of Codex: an input, what was said, and one dialog at
// a time.
type screen struct {
	mu      sync.Mutex
	shown   []string
	box     string
	thread  string
	main    string // the one that a chat on the side is beside, or ""
	given   string // the model that its user asked for, or ""
	turn    string
	working string
	asks    []object
	ws      *websocket.Conn
	last    int64
	waits   map[int64]func(json.RawMessage)
	model   string
	cwd     string
}

// show runs the terminal, with a server or without.
func show(args []string) int {
	s := &screen{waits: make(map[int64]func(json.RawMessage)), model: modelOf(args), given: option(args, "-m")}
	s.cwd, _ = os.Getwd()
	remote := option(args, "--remote")
	if state, err := term.MakeRaw(os.Stdin.Fd()); err == nil {
		defer func() { _ = term.Restore(os.Stdin.Fd(), state) }()
	}
	keys := make(chan []byte)
	go func() {
		defer close(keys)
		buf := make([]byte, 4096)
		for {
			n, err := os.Stdin.Read(buf)
			if n > 0 {
				keys <- slices.Clone(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	fmt.Print("\x1b[?2004h\x1b]0;Codex\a")
	resume, prompt := "", ""
	for i, arg := range args {
		if arg == "resume" && i+1 < len(args) {
			resume = args[i+1]
		} else if i == len(args)-1 && !strings.HasPrefix(arg, "-") && i > 0 && !strings.HasPrefix(args[i-1], "-") && args[i-1] != "resume" || len(args) == 1 && !strings.HasPrefix(arg, "-") {
			prompt = arg
		}
	}
	if remote == "" {
		return s.alone(keys, prompt)
	}
	if resume != "" && option(args, "-s")+option(args, "-a") != "" {
		fmt.Print("\r\nError: Permission overrides are not supported when resuming a remote task.\r\n")
		return 1
	}
	if err := s.connect(remote, os.Getenv(option(args, "--remote-auth-token-env"))); err != nil {
		fmt.Printf("\r\nError: failed to connect to remote app server at `%s`: %v\r\n", remote, err)
		return 1
	}
	go s.stay(remote, os.Getenv(option(args, "--remote-auth-token-env")))
	if readConfig().Hooks {
		fmt.Print("\x1b[H\x1b[2JHooks need review\r\n2 hooks are new or changed.\r\n\r\n› 1. Review hooks\r\n  2. Trust all and continue\r\n  3. Continue without trusting (hooks won't run)\r\n")
		for p := range keys {
			if strings.ContainsAny(string(p), "\r123") {
				break
			}
		}
	}
	if resume != "" {
		s.resume(resume)
	} else {
		s.new()
	}
	if prompt != "" {
		go func() {
			for range 100 {
				if time.Sleep(20 * time.Millisecond); s.has() {
					s.send(prompt)
					return
				}
			}
		}()
	}
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case p, ok := <-keys:
			if !ok || s.key(string(p)) {
				fmt.Print("\r\n" + exitWords + "\r\n")
				return 0
			}
		case <-tick.C:
		}
		s.draw()
	}
}

// alone is a Codex without a server that anybody else can talk to. It asks
// about the folder, and repeats what it is told.
func (s *screen) alone(keys <-chan []byte, prompt string) int {
	if _, known := readConfig().Projects[s.cwd]; !known {
		fmt.Printf("\x1b[H\x1b[2JTrust this folder? %s\r\n\r\n› 1. Trust and continue\r\n  2. Back\r\n", s.cwd)
		for p := range keys {
			if string(p) == "\r" || string(p) == "1" {
				break
			}
			if string(p) == "\x03" {
				return 1
			}
		}
		_ = Trust(home(), s.cwd)
	}
	s.shown = append(s.shown, ">_ OpenAI Codex (v"+version()+"), without a server")
	if prompt != "" {
		s.shown = append(s.shown, "› "+prompt)
	}
	s.draw()
	for p := range keys {
		// Keys that were sent one by one can come together.
		text, enter := strings.CutSuffix(string(p), "\r")
		if text == "\x03" {
			return 0
		}
		if s.box += text; enter {
			s.shown, s.box = append(s.shown, "› "+s.box, "• You said: "+s.box), ""
		}
		s.draw()
	}
	return 0
}

func (s *screen) connect(url, token string) error {
	network, address, _ := strings.Cut(url, "://")
	if network == "ws" {
		network = "tcp"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	header := http.Header{}
	if token != "" {
		header.Set("Authorization", "Bearer "+token)
	}
	ws, _, err := websocket.Dial(ctx, "ws://localhost/", &websocket.DialOptions{HTTPHeader: header, HTTPClient: &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, address)
		},
	}}})
	if err != nil {
		return err
	}
	ws.SetReadLimit(16 << 20)
	s.mu.Lock()
	s.ws, s.asks, s.turn, s.working = ws, nil, "", ""
	s.mu.Unlock()
	s.call("initialize", object{"clientInfo": object{"name": "codex-tui"}}, nil)
	return nil
}

// stay hears the server, and connects again when it is gone.
func (s *screen) stay(url, token string) {
	for {
		s.hear()
		s.mu.Lock()
		s.working = "Reconnecting to server…"
		s.mu.Unlock()
		for s.connect(url, token) != nil {
			time.Sleep(100 * time.Millisecond)
		}
		s.mu.Lock()
		id := s.thread
		s.mu.Unlock()
		if id != "" {
			s.call("thread/resume", object{"threadId": id}, nil)
			s.call("thread/items/list", object{"threadId": id, "sortDirection": "desc", "limit": 50}, s.redraw)
		}
	}
}

func (s *screen) call(method string, params object, then func(json.RawMessage)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.last++
	if then != nil {
		s.waits[s.last] = then
	}
	data, _ := json.Marshal(object{"id": s.last, "method": method, "params": params})
	_ = s.ws.Write(context.Background(), websocket.MessageText, data)
}

func (s *screen) hear() {
	for {
		_, data, err := s.ws.Read(context.Background())
		if err != nil {
			return
		}
		var m struct {
			ID     *int64
			Method string
			Params object
			Result json.RawMessage
		}
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		if m.Method == "" && m.ID != nil {
			s.mu.Lock()
			then := s.waits[*m.ID]
			delete(s.waits, *m.ID)
			s.mu.Unlock()
			if then != nil {
				then(m.Result)
			}
			continue
		}
		s.mu.Lock()
		mine := m.Params["threadId"] == s.thread
		switch {
		case m.ID != nil:
			m.Params["request"], m.Params["method"] = *m.ID, m.Method
			s.asks = append(s.asks, m.Params)
		case m.Method == "serverRequest/resolved" && mine:
			// The one of a subagent stays, as it does in Codex.
			s.asks = slices.DeleteFunc(s.asks, func(a object) bool { return float64(a["request"].(int64)) == m.Params["requestId"] })
		case !mine:
		case m.Method == "turn/started":
			s.turn, _ = m.Params["turn"].(object)["id"].(string)
			s.working = "Working"
		case m.Method == "turn/completed":
			s.turn, s.working = "", ""
			if m.Params["turn"].(object)["status"] == "interrupted" {
				s.say("■ Conversation interrupted")
			}
		case m.Method == "error":
			s.say("■ " + m.Params["error"].(object)["message"].(string))
		case m.Method == "item/completed":
			s.item(m.Params["item"].(object))
		}
		s.mu.Unlock()
		s.draw()
	}
}

// redraw shows what was said, after the connection was lost.
func (s *screen) redraw(result json.RawMessage) {
	var is struct{ Data []struct{ Item object } }
	_ = json.Unmarshal(result, &is)
	s.mu.Lock()
	s.shown = s.shown[:min(1, len(s.shown))]
	for _, e := range slices.Backward(is.Data) {
		s.item(e.Item)
	}
	s.mu.Unlock()
}

func (s *screen) say(text string) {
	s.shown = append(s.shown, strings.Split(strings.TrimRight(text, "\n"), "\n")...)
	s.shown = s.shown[max(0, len(s.shown)-200):]
}

func (s *screen) item(it object) {
	switch it["type"] {
	case "userMessage":
		var parts []string
		list, _ := it["content"].([]any)
		for _, part := range list {
			if text, ok := part.(object)["text"].(string); ok {
				parts = append(parts, text)
			}
		}
		s.say("› " + strings.Join(parts, "\n  "))
	case "agentMessage", "plan":
		s.say("• " + it["text"].(string))
	case "commandExecution":
		s.say(fmt.Sprintf("▸ Ran %s", it["command"]))
	case "fileChange":
		s.say("• Edited files")
	case "contextCompaction":
		s.say("• Context compacted")
	}
}

func (s *screen) has() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.thread != ""
}

func (s *screen) new() {
	s.call("thread/start", object{"cwd": s.cwd, "model": s.model}, func(result json.RawMessage) { s.turnTo(result, "") })
}

func (s *screen) resume(id string) {
	params := object{"threadId": id}
	if s.given != "" {
		params["model"] = s.given
	}
	s.call("thread/resume", params, func(result json.RawMessage) { s.turnTo(result, id) })
}

// aside opens a chat beside the conversation, or goes back to that. The server
// is told nothing of the way back. The terminal of 0.180.0 begins one that is
// ephemeral. This is one that is kept, as its server can do as well.
func (s *screen) aside(open bool) {
	s.mu.Lock()
	id, main := s.thread, s.main
	if s.main = ""; open {
		s.main = id
	} else if main != "" {
		s.thread, s.shown = main, nil
	}
	s.mu.Unlock()
	if open {
		s.call("thread/fork", object{"threadId": id, "attachToSource": true}, func(result json.RawMessage) { s.turnTo(result, id) })
	}
}

func (s *screen) turnTo(result json.RawMessage, id string) {
	var is struct{ Thread struct{ ID string } }
	_ = json.Unmarshal(result, &is)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.thread = is.Thread.ID; s.thread == "" {
		s.say("■ no such conversation: " + id)
		return
	}
	s.turn, s.working = "", ""
	s.shown = []string{">_ OpenAI Codex (v" + version() + ")"}
}

// send is Enter: a message, or a word more for the turn that goes on.
func (s *screen) send(text string) {
	s.mu.Lock()
	thread, turn := s.thread, s.turn
	s.mu.Unlock()
	input := []object{{"type": "text", "text": text}}
	switch id, back := strings.CutPrefix(text, "/resume "); {
	case text == "/new":
		s.call("thread/unsubscribe", object{"threadId": thread}, nil)
		s.new()
	case back:
		s.call("thread/unsubscribe", object{"threadId": thread}, nil)
		s.resume(id)
	case text == "/side", text == "/back":
		s.aside(text == "/side")
	case text == "/compact":
		s.call("thread/compact/start", object{"threadId": thread}, nil)
	case turn != "":
		s.call("turn/steer", object{"threadId": thread, "expectedTurnId": turn, "clientUserMessageId": "typed", "input": input}, nil)
	default:
		s.call("turn/start", object{"threadId": thread, "clientUserMessageId": "typed", "input": input}, nil)
	}
}

// key takes keys, and reports whether they end the terminal.
func (s *screen) key(p string) bool {
	s.mu.Lock()
	if len(s.asks) > 0 {
		a := s.asks[0]
		word := map[string]string{"y": "accept", "\r": "accept", "1": "accept", "3": "cancel", "\x1b": "cancel"}[p]
		if word == "" {
			s.mu.Unlock()
			return p == "\x03"
		}
		s.asks = s.asks[1:]
		answer := object{"decision": word}
		switch a["method"] {
		case "item/tool/requestUserInput":
			answer = object{"answers": object{"count": object{"answers": []string{"On the day of the refund"}}, "name": object{"answers": []string{"typed"}}}}
		case "mcpServer/elicitation/request":
			answer = object{"action": "accept", "content": object{}}
		}
		data, _ := json.Marshal(object{"id": a["request"], "result": answer})
		_ = s.ws.Write(context.Background(), websocket.MessageText, data)
		s.mu.Unlock()
		return false
	}
	text := ""
	switch {
	case p == "\x03" && s.box == "" && s.turn == "":
		s.mu.Unlock()
		return true
	case (p == "\x1b" || p == "\x03") && s.turn != "":
		thread, turn := s.thread, s.turn
		s.mu.Unlock()
		s.call("turn/interrupt", object{"threadId": thread, "turnId": turn}, nil)
		return false
	case p == "\x7f":
		_, n := utf8.DecodeLastRuneInString(s.box)
		s.box = s.box[:len(s.box)-n]
	case p == "\x15" || p == "\x03":
		s.box = ""
	case strings.HasPrefix(p, "\x1b"):
	default:
		line, more := strings.CutSuffix(p, "\r")
		s.box += line
		if more && s.box != "" {
			text, s.box = s.box, ""
		}
	}
	s.mu.Unlock()
	if text != "" {
		s.send(text)
	}
	return false
}

func (s *screen) draw() {
	s.mu.Lock()
	defer s.mu.Unlock()
	cols, rows, err := term.GetSize(os.Stdout.Fd())
	if err != nil || cols < 20 || rows < 8 {
		cols, rows = 100, 30
	}
	rule := strings.Repeat("─", cols-1)
	bottom := []string{rule, "› " + s.box, rule, "  " + s.model + " · " + filepath.Base(s.cwd)}
	if len(s.asks) > 0 {
		what, _ := s.asks[0]["command"].(string)
		bottom = []string{"  Would you like to run or change this? " + what, "› 1. Yes, proceed (y)", "  3. No, and tell Codex what to do differently (esc)"}
	} else if s.working != "" {
		bottom = append([]string{"• " + s.working + " (esc to interrupt)"}, bottom...)
	}
	lines := s.shown[max(0, len(s.shown)-(rows-1-len(bottom))):]
	fmt.Print("\x1b[?25l\x1b[H")
	for i, line := range append(slices.Clone(lines), bottom...) {
		if i > 0 {
			fmt.Print("\r\n")
		}
		if r := []rune(line); len(r) > cols-1 {
			line = string(r[:cols-1])
		}
		fmt.Print(line + "\x1b[K")
	}
	fmt.Print("\x1b[J\x1b[?25h")
}
