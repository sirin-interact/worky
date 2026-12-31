// Package claudetest is a stand-in for Claude Code. It draws an input and
// dialogs, takes keys the way Claude Code 2.1.354 does, calls the hooks it is
// given, and writes conversations and output files where Claude does. Whatever
// it says is invented. See scripts.go for what it can be told.
package claudetest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/x/term"
)

// Version is the Claude Code that this behaves like.
const Version = "2.1.354"

const (
	// EnvSpeed makes everything go faster by this factor.
	EnvSpeed = "WORKY_STANDIN_SPEED"
	// EnvTrust has it ask first whether to trust the directory, or something else
	// when it is a question.
	EnvTrust = "WORKY_STANDIN_TRUST"
	// EnvAuto gives it the auto mode.
	EnvAuto = "WORKY_STANDIN_AUTO"
	// EnvCached has it ask before another model reads the conversation.
	EnvCached = "WORKY_STANDIN_CACHED"
	// EnvSlow names a mode that takes long to be drawn the first time.
	EnvSlow = "WORKY_STANDIN_SLOW"
	// EnvPlain gives it a list of models from which none can be taken for one
	// session.
	EnvPlain = "WORKY_STANDIN_PLAIN"
	// EnvContext is how long claude -p /context takes, such as "2s".
	EnvContext = "WORKY_STANDIN_CONTEXT"
	// AskedFile is written in Claude's directory by claude -p /context. It has a
	// line with the model for each time.
	AskedFile = "asked"
	// ChosenFile is written in Claude's directory when a key has chosen
	// something in a menu, which no test wants.
	ChosenFile = "chosen"
)

type object = map[string]any

type standin struct {
	speed    float64
	settings struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Type, Command, URL string
				Timeout            int
				Headers            map[string]string
			}
		}
	}
	home, cwd string

	mu         sync.Mutex
	id         string
	parent     map[string]string // the last record of a conversation, by agent
	mode       string
	modes      []string // that Shift+Tab goes through
	slowed     bool
	model      int // in the list of models
	effort     int
	list       *models  // while it is open
	shown      []string // the conversation on the screen
	working    string
	drawn      string // what the screen has, and its size
	box        string
	images     int
	pictures   [][]byte // of the last message that had some
	shell      bool
	dialogs    []*dialog
	cols, rows int
	chord      bool
	pasting    bool
	paste      []byte
	n          int

	vim     bool // the input has the keys of vim, and normal is in their other mode
	normal  bool
	checked string        // a prompt that hooks look at, before it begins a turn
	unmade  chan struct{} // closed by Escape while the conversation is made shorter

	turnID  string
	cutOff  object             // the hook of a text that was stopped in the middle
	trails  object             // the hook of a text that is shown after the turn
	cancel  context.CancelFunc // of the turn
	queue   []string
	nowRead chan struct{} // closed by send-now
	tasks   map[string]*running
}

// running is a subagent or a command in the background.
type running struct {
	id, kind, what string
	cancel         context.CancelFunc
	shell          bool
}

// dialog takes keys while there is nothing in the input.
type dialog struct {
	title   string
	options []string
	at      int
	esc     int    // what Escape chooses
	folder  string // that the question is about, which has no numbers then
	menu    bool   // one that has nothing to do with a tool, and takes no paste
	chosen  chan int
}

// Main runs the stand-in and returns its exit code.
func Main(args []string) int {
	s := &standin{
		speed: 1, mode: "default", modes: []string{"default", "acceptEdits", "plan"}, effort: 2, parent: make(map[string]string), tasks: make(map[string]*running), cols: 100, rows: 30,
		id: newUUID(), nowRead: make(chan struct{}),
	}
	resumed := false
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--version", "-v":
			fmt.Println(Version + " (Claude Code)")
			return 0
		case "--help-scripts":
			for _, word := range Words() {
				fmt.Printf("%-12s %s\n", word, Script[word])
			}
			return 0
		case "auth":
			fmt.Println(`{"loggedIn":true,"email":"me@example.com","orgName":"","subscriptionType":"max"}`)
			return 0
		case "-p":
			return printed(args)
		case "--settings":
			i++
			data, err := os.ReadFile(args[i])
			if err != nil || json.Unmarshal(data, &s.settings) != nil {
				fmt.Fprintln(os.Stderr, "cannot read the settings:", err)
				return 1
			}
		case "--model":
			i++
			s.model = max(0, slices.Index(modelIDs, args[i]))
		case "--permission-mode":
			i++
			s.mode = args[i]
		case "--dangerously-skip-permissions":
			s.mode, s.modes = "bypassPermissions", append(s.modes, "bypassPermissions")
		case "--resume":
			i++
			s.id, resumed = args[i], true
		}
	}
	if v, err := strconv.ParseFloat(os.Getenv(EnvSpeed), 64); err == nil && v > 0 {
		s.speed = v
	}
	s.cwd, _ = os.Getwd()
	if s.home = os.Getenv("CLAUDE_CONFIG_DIR"); s.home == "" {
		// Never the directory of a real one.
		fmt.Fprintln(os.Stderr, "the stand-in needs CLAUDE_CONFIG_DIR")
		return 1
	}
	var mine struct{ EditorMode string }
	if data, err := os.ReadFile(filepath.Join(s.home, "settings.json")); err == nil && json.Unmarshal(data, &mine) == nil {
		s.vim = mine.EditorMode == "vim"
	}
	if state, err := term.MakeRaw(os.Stdin.Fd()); err == nil {
		defer func() { _ = term.Restore(os.Stdin.Fd(), state) }()
	}
	read := make(chan []byte)
	go func() {
		defer close(read)
		buf := make([]byte, 64<<10)
		for {
			n, err := os.Stdin.Read(buf)
			if n > 0 {
				read <- slices.Clone(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	if os.Getenv(EnvAuto) != "" {
		s.modes = append(s.modes, "auto")
	}
	keys := whole(read)
	fmt.Print("\x1b[?2004h\x1b]0;Claude Code\a")
	if asks := os.Getenv(EnvTrust); asks != "" {
		d := &dialog{title: "Trust this folder?", options: []string{"No, exit", "Yes, I trust this folder"}, menu: true, chosen: make(chan int, 1)}
		if strings.HasSuffix(asks, "?") {
			d.title = asks
		} else {
			d.folder = s.cwd
		}
		s.open(d)
		again := time.NewTicker(300 * time.Millisecond)
		defer again.Stop()
		for trusted := false; !trusted; {
			select {
			case <-again.C:
				s.draw() // the size can have changed
			case p, ok := <-keys:
				if !ok {
					return 0
				}
				s.keys(p)
			case n := <-d.chosen:
				if n != 1 {
					return 1
				}
				trusted = true
				s.shut(d)
			}
		}
	}
	source := "startup"
	if resumed {
		source = "resume"
		s.last("")
	}
	go func() {
		s.start(source)
		// The task of a session, which has a guide in front of it.
		if n := len(args); n > 0 && strings.Contains(args[n-1], "\n") {
			s.mu.Lock()
			s.box = args[n-1]
			s.mu.Unlock()
			s.submit(false)
		}
	}()
	s.draw()
	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case p, ok := <-keys:
			if !ok || s.keys(p) {
				s.hook(context.Background(), "", "SessionEnd", object{"reason": "prompt_input_exit"})
				return 0
			}
		case <-tick.C:
			s.draw() // a spinner, and a size that has changed
		}
	}
}

func (s *standin) wait(ctx context.Context, d time.Duration) bool {
	select {
	case <-time.After(time.Duration(float64(d) / s.speed)):
		return ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}

// start says which conversation this is.
func (s *standin) start(source string) {
	s.hook(context.Background(), "", "SessionStart", object{"source": source})
}

// --- The screen.

func (s *standin) open(d *dialog) {
	s.mu.Lock()
	s.dialogs = append(s.dialogs, d)
	s.mu.Unlock()
	s.draw()
}

func (s *standin) shut(d *dialog) {
	s.mu.Lock()
	s.dialogs = slices.DeleteFunc(s.dialogs, func(o *dialog) bool { return o == d })
	s.mu.Unlock()
	s.draw()
}

func (s *standin) say(line string) {
	s.mu.Lock()
	s.shown = append(s.shown, strings.Split(line, "\n")...)
	if len(s.shown) > 200 {
		s.shown = s.shown[len(s.shown)-200:]
	}
	s.mu.Unlock()
	s.draw()
}

// visible returns what the input shows of its text. Pastes that are long are a
// mark there.
func (s *standin) visible() string {
	return longPaste.ReplaceAllStringFunc(s.box, func(m string) string {
		return fmt.Sprintf("[Pasted text #1 +%d lines]", strings.Count(m, "\n"))
	})
}

var longPaste = regexp.MustCompile("(?s)\x01.*?\x02")

func (s *standin) draw() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cols, rows, err := term.GetSize(os.Stdout.Fd()); err == nil && cols > 0 && rows > 0 {
		s.cols, s.rows = cols, rows
	}
	rule := strings.Repeat("─", s.cols)
	var bottom []string
	if len(s.dialogs) > 0 {
		d := s.dialogs[0]
		bottom = append(bottom, rule, " "+d.title)
		if d.folder != "" {
			bottom = append(bottom, "")
			bottom = append(bottom, wrap(" "+d.folder, s.cols-1)...)
			bottom = append(bottom, "", " Files here can run code without asking.", "")
		}
		for i, o := range d.options {
			mark := "   "
			if i == d.at && (s.box == "" || d.menu) {
				mark = " ❯ "
			}
			if d.folder != "" {
				bottom = append(bottom, mark+o)
				continue
			}
			bottom = append(bottom, fmt.Sprintf("%s%d. %s", mark, i+1, o))
		}
	}
	cursorX, cursorY := -1, 0
	if s.list != nil {
		bottom = append([]string{rule}, s.list.lines()...)
	} else if len(s.dialogs) == 0 || s.box != "" && !s.dialogs[0].menu {
		bottom = append(bottom, rule)
		first := "❯"
		if s.shell {
			first = "!"
		}
		if s.box == "" {
			bottom = append(bottom, first+"\u00a0\x1b[2mTry \"fix the tests\"\x1b[22m")
			cursorX, cursorY = 2, len(bottom)-1
		} else {
			for i, line := range wrap(s.visible(), s.cols-3) {
				if i == 0 {
					line = first + "\u00a0" + line
				} else {
					line = "  " + line
				}
				bottom = append(bottom, line)
				cursorX, cursorY = min(places(line), s.cols-1), len(bottom)-1
			}
		}
		hint := "  " + modeHints[s.mode]
		if s.vim && !s.normal {
			hint = "  -- INSERT --" + hint
		}
		if s.cancel != nil {
			hint += " · esc to interrupt"
		}
		bottom = append(bottom, rule, hint)
	}
	if s.working != "" {
		bottom = append([]string{"✻ " + s.working, ""}, bottom...)
		cursorY += 2
	}
	above := max(0, s.rows-1-len(bottom))
	var shown []string
	for _, line := range s.shown {
		shown = append(shown, wrap(line, s.cols-1)...)
	}
	lines := shown[max(0, len(shown)-above):]
	all := append(slices.Clone(lines), bottom...)
	// What has more lines than the terminal loses its start.
	gone := max(0, len(all)-s.rows)
	all = all[gone:]
	var out strings.Builder
	out.WriteString("\x1b[?25l\x1b[H")
	for i, line := range all {
		if i > 0 {
			out.WriteString("\r\n")
		}
		out.WriteString(line + "\x1b[K")
	}
	out.WriteString("\x1b[J")
	if cursorX >= 0 && os.Getenv("CLAUDE_CODE_ACCESSIBILITY") != "" {
		fmt.Fprintf(&out, "\x1b[%d;%dH\x1b[?25h", len(lines)+cursorY+1-gone, cursorX+1)
	}
	// While it has nothing to do it puts nothing out, as Claude Code does.
	if now := fmt.Sprint(s.cols, " ", s.rows, " ", out.String()); s.cancel != nil || s.working != "" || now != s.drawn {
		s.drawn = now
		_, _ = os.Stdout.WriteString(out.String())
	}
}

func places(text string) (n int) {
	for _, r := range text {
		if r >= 0x1160 && r < 0x1200 {
			continue // a part of a Korean syllable, which is there already
		}
		if n++; r >= 0x1100 && r < 0xffe7 && !(r >= 0x2000 && r < 0x2e80) {
			n++
		}
	}
	return n
}

func wrap(text string, cols int) (out []string) {
	for line := range strings.SplitSeq(text, "\n") {
		now, n := "", 0
		for _, r := range line {
			if w := places(string(r)); n+w > cols {
				out, now, n = append(out, now), "", 0
			}
			now, n = now+string(r), n+places(string(r))
		}
		out = append(out, now)
	}
	return out
}

// --- The keys.

var (
	pasteBegin = []byte("\x1b[200~")
	pasteEnd   = []byte("\x1b[201~")
)

// whole joins what a terminal has cut in two in the middle of a key, as it does
// on a Mac after 1024 bytes. An Escape on its own is one after a moment.
func whole(read <-chan []byte) <-chan []byte {
	out := make(chan []byte)
	go func() {
		defer close(out)
		var p []byte
		for {
			var late <-chan time.Time
			if len(p) > 0 {
				late = time.After(50 * time.Millisecond)
			}
			select {
			case more, ok := <-read:
				if !ok {
					return
				}
				if p = append(p, more...); isCut(p) {
					continue
				}
			case <-late:
			}
			out <- p
			p = nil
		}
	}()
	return out
}

// isCut reports whether a key at the end of p has more to come.
func isCut(p []byte) bool {
	i := bytes.LastIndexByte(p, '\x1b')
	if i < 0 {
		return false
	}
	key := p[i:]
	return len(key) == 1 || key[1] == '[' && !bytes.ContainsFunc(key[2:], func(r rune) bool { return r >= 0x40 && r <= 0x7e })
}

// keys takes what was typed. It reports whether that ends the program.
func (s *standin) keys(p []byte) (exit bool) {
	defer s.draw()
	for len(p) > 0 {
		if s.pasting {
			if i := bytes.Index(p, pasteEnd); i >= 0 {
				s.paste = append(s.paste, p[:i]...)
				s.pasting, p = false, p[i+len(pasteEnd):]
				s.pasted(strings.ReplaceAll(string(s.paste), "\r", "\n"))
			} else {
				s.paste, p = append(s.paste, p...), nil
			}
			continue
		}
		if bytes.HasPrefix(p, pasteBegin) {
			s.pasting, s.paste, p = true, nil, p[len(pasteBegin):]
			continue
		}
		if len(p) >= 3 && p[0] == '\x1b' && (p[1] == '[' || p[1] == 'O') {
			i := 2
			for i < len(p)-1 && (p[i] < 0x40 || p[i] > 0x7e) {
				i++
			}
			s.special(string(p[:i+1]))
			p = p[i+1:]
			continue
		}
		// A great many of a key at once do nothing. Ten do, a hundred do not.
		if n := len(p) - len(bytes.TrimLeft(p, string(p[:1]))); n > 32 && p[0] < ' ' {
			p = p[n:]
			continue
		}
		if s.key(p[0]) {
			return true
		}
		p = p[1:]
	}
	return false
}

// focus returns the dialog that has it, or nil when the input has.
func (s *standin) focus() *dialog {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.dialogs) > 0 && (s.box == "" || s.dialogs[0].menu) {
		return s.dialogs[0]
	}
	return nil
}

func (s *standin) choose(d *dialog, n int) {
	if d.menu && d.title == "Menu" {
		_ = os.WriteFile(filepath.Join(s.home, ChosenFile), []byte(strconv.Itoa(n)), 0o600)
	}
	select {
	case d.chosen <- n:
	default:
	}
}

func (s *standin) special(key string) {
	d := s.focus()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.list != nil {
		s.list.move(key)
		return
	}
	switch key {
	case "\x1b[A", "\x1b[B":
		if d != nil && key == "\x1b[A" {
			d.at = max(0, d.at-1)
		} else if d != nil {
			d.at = min(len(d.options)-1, d.at+1)
		} else if key == "\x1b[A" && len(s.queue) > 0 {
			for _, text := range s.queue {
				s.record("", object{"type": "queue-operation", "operation": "popAll", "content": text})
			}
			s.box, s.queue = strings.Join(s.queue, "\n")+s.box, nil
		}
	case "\x1b[Z":
		if d == nil {
			s.mode = s.modes[(slices.Index(s.modes, s.mode)+1)%len(s.modes)]
			if s.mode == os.Getenv(EnvSlow) && !s.slowed {
				s.slowed = true
				time.Sleep(slowDraw)
			}
		}
	}
}

func (s *standin) key(b byte) (exit bool) {
	s.mu.Lock()
	list := s.list
	s.mu.Unlock()
	if list != nil {
		if b == 's' || b == '\r' || b == '\x1b' {
			select {
			case list.chosen <- b:
			default:
			}
		}
		return false
	}
	if s.chord {
		s.chord = false
		if d := s.focus(); d != nil {
			// A question for leave knows chords of its own, and this is none of
			// them. A menu has none, so the second key is one like any other.
			if d.menu && b == '\r' {
				s.choose(d, d.at)
			}
			return false
		}
		switch b {
		case '\r':
			s.submit(false)
		case 0x13:
			s.submit(true)
		}
		return false
	}
	if b == 0x18 {
		s.chord = true
		return false
	}
	if d := s.focus(); d != nil {
		switch {
		case b == '\r':
			s.choose(d, d.at)
		case b == '\x1b', b == 0x03:
			s.choose(d, d.esc)
		case b >= '1' && int(b-'1') < len(d.options):
			s.choose(d, int(b-'1'))
		}
		return false
	}
	s.mu.Lock()
	cancel := s.cancel
	switch {
	case b == '\r':
		s.mu.Unlock()
		s.submit(false)
		return false
	case b == '\n':
		s.box += "\n"
	case b == '\x1b':
		if s.vim && !s.normal {
			s.normal = true // which is all that it does
		} else if s.checked != "" {
			s.box, s.checked, s.working = s.checked, "", "" // no hook tells of that
		} else if s.unmade != nil {
			close(s.unmade)
			s.unmade = nil
		} else if cancel != nil {
			cancel()
		}
	case s.normal && b != 0x03:
		s.normal = b != 'i' && b != 'a' // and the other keys do other things
	case b == 0x03:
		if cancel != nil {
			cancel()
		} else if s.box == "" && !s.shell {
			s.mu.Unlock()
			return true
		}
		s.box, s.shell = "", false
	case b == 0x15:
		if text, ok := strings.CutSuffix(s.box, "\n"); ok {
			s.box = text
		} else {
			s.box = s.box[:strings.LastIndexByte(s.box, '\n')+1]
		}
	case b == 0x7f:
		if s.box == "" {
			s.shell = false
		} else {
			r := []rune(s.box)
			s.box = string(r[:len(r)-1])
		}
	case b == '!' && s.box == "" && !s.shell:
		s.shell = true
	case b >= ' ':
		s.box += string([]byte{b})
	}
	s.mu.Unlock()
	return false
}

func (s *standin) pasted(text string) {
	if d := s.focus(); d != nil && d.menu {
		// A menu can take a paste for keys.
		if len(text) == 1 {
			s.key(text[0])
		}
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if ext := strings.ToLower(filepath.Ext(text)); ext == ".png" && !strings.Contains(text, "\n") {
		data, _ := os.ReadFile(text)
		if s.images++; s.images == 1 {
			s.pictures = nil
		}
		s.pictures = append(s.pictures, data)
		s.box += fmt.Sprintf("[Image #%d]", s.images)
		return
	}
	if utf8.RuneCountInString(text) > 800 || strings.Count(text, "\n") > 3 {
		text = "\x01" + text + "\x02"
	}
	if s.box == "" && !s.shell && strings.HasPrefix(text, "!") {
		s.shell, text = true, text[1:]
	}
	s.box += text
}

func (s *standin) submit(now bool) {
	s.mu.Lock()
	text := strings.TrimSpace(s.box)
	if text == "" {
		s.mu.Unlock()
		return
	}
	text = strings.NewReplacer("\x01", "<pasted_content id=\"1\">\n", "\x02", "\n</pasted_content id=\"1\">").Replace(text)
	if s.shell {
		text = "!" + text
	}
	if strings.HasPrefix(text, "stall") {
		s.mu.Unlock()
		time.Sleep(4400 * time.Millisecond) // nothing is drawn, and no key read
		s.mu.Lock()
	}
	s.box, s.images, s.shell = "", 0, false
	busy := s.cancel != nil
	s.mu.Unlock()
	if strings.HasPrefix(text, "/") {
		go s.command(text)
		return
	}
	go func() {
		s.hook(context.Background(), "", "UserPromptSubmit", object{"prompt": text})
		if strings.HasPrefix(text, "blocked") {
			return // by another hook, and nothing tells of it
		}
		if strings.HasPrefix(text, "checked") && !s.check(text) {
			return
		}
		if !busy {
			s.turn(text)
			return
		}
		if strings.HasPrefix(text, "lost") {
			return
		}
		s.enqueue(text)
		if now {
			s.mu.Lock()
			close(s.nowRead)
			s.nowRead = make(chan struct{})
			s.mu.Unlock()
		}
	}()
}

// check is a hook of the user's that takes its time with a prompt. It reports
// whether the prompt goes on, and not back to the input.
func (s *standin) check(text string) bool {
	s.mu.Lock()
	s.checked, s.working = text, "Running a hook…"
	s.mu.Unlock()
	s.wait(context.Background(), 12*time.Second)
	s.mu.Lock()
	defer s.mu.Unlock()
	goesOn := s.checked == text
	s.checked = ""
	return goesOn
}

func (s *standin) enqueue(text string) {
	s.mu.Lock()
	idle := s.cancel == nil
	s.queue = append(s.queue, text)
	s.record("", object{"type": "queue-operation", "operation": "enqueue", "content": text})
	s.mu.Unlock()
	if idle {
		s.next()
	}
}

// --- Hooks and records.

// hook calls the hooks of an event and returns the answer of the last one.
func (s *standin) hook(ctx context.Context, agent, event string, data object) object {
	s.mu.Lock()
	body := object{
		"session_id": s.id, "transcript_path": s.file(""), "cwd": s.cwd, "hook_event_name": event, "permission_mode": s.mode,
		"model": modelIDs[s.model], "effort": object{"level": effortNames[s.effort]}, "context_window": object{"context_window_size": 1000000},
		"prompt_id": s.turnID,
	}
	if t := s.tasks[agent]; agent != "" && t != nil {
		body["agent_id"], body["agent_type"] = agent, t.kind
	}
	s.mu.Unlock()
	for k, v := range data {
		body[k] = v
	}
	raw, _ := json.Marshal(body)
	var answer object
	for _, group := range s.settings.Hooks[event] {
		for _, h := range group.Hooks {
			ctx, cancel := context.WithTimeout(ctx, time.Duration(max(h.Timeout, 1))*time.Second)
			switch h.Type {
			case "http":
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.URL, bytes.NewReader(raw))
				if err == nil {
					for k, v := range h.Headers {
						req.Header.Set(k, v)
					}
					if resp, err := http.DefaultClient.Do(req); err == nil {
						out, _ := io.ReadAll(resp.Body)
						resp.Body.Close()
						_ = json.Unmarshal(out, &answer)
					}
				}
			case "command":
				if words := split(h.Command); len(words) > 0 {
					cmd := exec.CommandContext(ctx, words[0], words[1:]...)
					cmd.Stdin = bytes.NewReader(raw)
					_ = cmd.Run()
				}
			}
			cancel()
		}
	}
	return answer
}

// split takes a command line apart, as far as the daemon quotes one.
func split(command string) (words []string) {
	word, quoted, some := "", false, false
	for i := 0; i < len(command); i++ {
		switch c := command[i]; {
		case c == '"':
			quoted, some = !quoted, true
		case c == '\\' && quoted && i+1 < len(command):
			i++
			word += string(command[i])
		case c == ' ' && !quoted:
			if some {
				words = append(words, word)
			}
			word, some = "", false
		default:
			word, some = word+string(c), true
		}
	}
	if some {
		words = append(words, word)
	}
	return words
}

var notPlain = regexp.MustCompile(`[^A-Za-z0-9]`)

// file returns the file of a conversation. The caller holds s.mu.
func (s *standin) file(agent string) string {
	path := filepath.Join(s.home, "projects", notPlain.ReplaceAllString(s.cwd, "-"), s.id)
	if agent != "" {
		return filepath.Join(path, "subagents", "agent-"+agent+".jsonl")
	}
	return path + ".jsonl"
}

// outputs returns the directory of the output files. The caller holds s.mu.
func (s *standin) outputs() string {
	base := os.Getenv("CLAUDE_CODE_TMPDIR")
	if base == "" {
		base = os.TempDir()
	}
	name := "claude"
	if os.Getuid() >= 0 {
		name += "-" + strconv.Itoa(os.Getuid())
	}
	dir := filepath.Join(base, name, "0123456789abcdef", s.id, "tasks")
	_ = os.MkdirAll(dir, 0o700)
	return dir
}

func newUUID() string {
	h := randomHex(32)
	return h[:8] + "-" + h[8:12] + "-4" + h[13:16] + "-8" + h[17:20] + "-" + h[20:]
}

// record adds a line to a conversation. The caller holds s.mu.
func (s *standin) record(agent string, r object) {
	path := s.file(agent)
	if _, special := r["operation"]; !special && r["type"] != "permission-mode" && r["type"] != "call-started" && r["type"] != "ai-title" {
		if _, ok := r["parentUuid"]; !ok {
			if p := s.parent[agent]; p != "" {
				r["parentUuid"] = p
			} else {
				r["parentUuid"] = nil
			}
		}
		id := newUUID()
		r["uuid"], s.parent[agent] = id, id
		r["isSidechain"] = agent != ""
		if agent != "" {
			r["agentId"] = agent
		}
	}
	r["sessionId"] = s.id
	if r["timestamp"] == nil {
		r["timestamp"] = time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	}
	kind := r["type"]
	delete(r, "type")
	line, err := json.Marshal(r)
	if err != nil {
		return
	}
	// Claude Code has this first where a line is no part of the conversation.
	line = append(fmt.Appendf(nil, `{"type":%q,`, kind), line[1:]...)
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	if f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		_, _ = f.Write(append(line, '\n'))
		f.Close()
	}
}

func (s *standin) write(agent string, r object) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.record(agent, r)
}

// last finds the record that a conversation goes on from.
func (s *standin) last(agent string) {
	data, _ := os.ReadFile(s.file(agent))
	for line := range bytes.Lines(data) {
		var r struct{ UUID string }
		if json.Unmarshal(line, &r) == nil && r.UUID != "" {
			s.parent[agent] = r.UUID
		}
	}
}
