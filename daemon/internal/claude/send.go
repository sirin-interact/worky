package claude

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// Messages go to Claude as keys, since only what comes from the terminal is the
// user's own word to it. The danger in that is a dialog that has the focus, or
// opens under the keys, and takes one for an answer. Against that:
//
//   - The screen has to show the input with the focus before the first key, and
//     with the message in it before the one that sends it. See input.go.
//   - Claude is kept from its next tool while the keys go, since a dialog
//     about a tool comes after its hook.
//   - A dialog that comes all the same waits as long as there is text in the
//     input. That is Claude Code's own doing, since 2.1.299.
//   - Text goes as pastes, and is sent off with a chord. A question for leave
//     takes neither for an answer, which was tried with 2.1.354.
//
// When any of this does not hold, nothing more is typed.
const (
	pasteBegin = "\x1b[200~"
	pasteEnd   = "\x1b[201~"
	// Sends the input, or has it wait for the next step while Claude works.
	keySubmit = "\x18\r" // Ctrl+X Enter
	// Has Claude read it now. What it waits for goes on in the background.
	keyNow       = "\x18\x13" // Ctrl+X Ctrl+S
	keyInterrupt = "\x1b"
	keyBefore    = "\x15"     // Ctrl+U takes away what is before the cursor in a line
	keysAfter    = "\x05\x0b" // Ctrl+E Ctrl+K, and what is after it
)

const (
	// Claude marks a paste of more than this as something that is not the
	// user's own text, so a message goes in smaller ones.
	pasteRunes = 400
	// One this long is hardly typed. It goes as one, with the mark.
	longLines = 200
	longText  = 24 << 10

	// How long Claude is kept from a tool, and how long the keys may take. A
	// hook that takes longer than hookWait in package session is not waited for.
	typingLimit = 4 * time.Second
	keysLimit   = 3500 * time.Millisecond
	backLimit   = 1200 * time.Millisecond // of it, to go back in when they fail
	// A call that has just passed its hook can still open a dialog.
	youngCall = 250 * time.Millisecond

	cameLimit  = 4 * time.Second
	clearLimit = 5 * time.Second
	overLimit  = 4 * time.Second
	// How long the hook takes after a message that was gone late.
	lateLimit = 300 * time.Millisecond
	// How long a turn goes on after an Escape that was for vim.
	vimLimit = 600 * time.Millisecond
)

var errNotTaken = errors.New("Claude Code did not take the message")

// expected is a message that is on its way.
type expected struct {
	id    string
	start string // of its text, without spaces
	came  chan struct{}
	quiet bool // it is a command
}

func squeeze(text string) string {
	text = strings.Join(strings.Fields(joined(text)), "")
	if r := []rune(text); len(r) > 40 {
		text = string(r[:40])
	}
	return text
}

func (x *expected) fits(prompt string) bool {
	return x.start == "" || strings.Contains(strings.Join(strings.Fields(joined(prompt)), ""), x.start)
}

// typable returns a text as it can be pasted. An escape would end the paste.
func typable(text string) string {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	text = strings.ReplaceAll(text, "\t", "    ")
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < ' ' && r != '\n' || r >= 0x7f && r <= 0x9f {
			return -1
		}
		return r
	}, strings.ToValidUTF8(text, "")))
}

// pastes returns the keys for a text.
func pastes(text string) string {
	if text == "" {
		return ""
	}
	if len(text) > longText || strings.Count(text, "\n") >= longLines {
		return pasteBegin + text + pasteEnd
	}
	var out strings.Builder
	for line := range strings.SplitAfterSeq(text, "\n") {
		for piece := range slices.Chunk([]rune(line), pasteRunes) {
			out.WriteString(pasteBegin + string(piece) + pasteEnd)
		}
	}
	return out.String()
}

// mention returns how a file is named in a message.
func mention(path string) string {
	if strings.ContainsAny(path, " \t") {
		return `@"` + path + `"`
	}
	return "@" + path
}

// hold keeps Claude from its next tool until release is called. The caller
// holds c.typeMu.
func (c *Source) hold(ctx context.Context) (release func(), err error) {
	c.mu.Lock()
	if c.closed || !c.live {
		c.mu.Unlock()
		return nil, agentview.ErrOver
	}
	typing := make(chan struct{})
	c.typing = typing
	c.mu.Unlock()
	release = sync.OnceFunc(func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.typing = nil
		close(typing)
	})
	for {
		c.mu.Lock()
		wait := time.Duration(0)
		for _, now := range c.calls {
			if !now.over {
				wait = max(wait, youngCall-time.Since(now.at))
			}
		}
		asks := false
		for _, a := range c.asks {
			// One of a subagent can have its answer there, and nothing tells of a
			// yes before the tool is through. By now the screen has it, if it is
			// open still.
			asks = asks || a.shown() && (a.agent == "" || time.Since(a.given) < drawLimit)
		}
		c.mu.Unlock()
		if wait <= 0 && !asks {
			return release, nil
		}
		if asks {
			release()
			return nil, agentview.ErrDialog
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			release()
			return nil, ctx.Err()
		case <-c.ctx.Done():
			release()
			return nil, agentview.ErrOver
		}
	}
}

func (c *Source) type_(keys string) { c.sess.Input([]byte(keys)) }

func isEmpty(in input) bool { return in.text == "" && in.start && in.first != '!' }

// Send types a message.
func (c *Source) Send(ctx context.Context, m agentview.Message) error {
	text := typable(m.Text)
	var images []string
	for _, path := range m.Files {
		if agentview.PictureType(path) != "" {
			images = append(images, path)
		} else {
			text = strings.TrimSpace(text + " " + mention(path))
		}
	}
	c.typeMu.Lock()
	defer c.typeMu.Unlock()
	keys, cancel := context.WithTimeout(ctx, keysLimit)
	defer cancel()
	release, err := c.hold(keys)
	if err != nil {
		return err
	}
	defer release()

	look := c.sess.Look()
	if _, err := c.see(keys, look, focusLimit, isEmpty); err != nil {
		if errors.Is(err, errOther) {
			c.leave(true)
			return agentview.ErrDraft
		}
		return err
	}
	x := &expected{id: m.ID, start: squeeze(text), came: make(chan struct{})}
	x.quiet = isCommand(text)
	c.mu.Lock()
	c.expect = x
	submit := keySubmit
	if m.Now {
		c.sent[text] = m.ID
		// It would wait for a subagent that Claude waits for.
		if slices.ContainsFunc(c.mine(), func(now *call) bool { return isAgent(now.name) }) {
			submit = keyNow
		}
	}
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		if c.expect == x {
			c.expect = nil
		}
		c.mu.Unlock()
	}()

	for i, path := range images {
		c.type_(pasteBegin + path + pasteEnd)
		if _, err := c.see(keys, look, drawLimit, func(in input) bool { return strings.Count(in.text, "[Image") > i }); err != nil {
			return c.undo(ctx, look, err)
		}
	}
	if len(images) > 0 && text != "" {
		c.type_(pasteBegin + " " + pasteEnd)
	}
	c.type_(pastes(text))
	holds := func(in input) bool { return in.holds(text) }
	if _, err := c.see(keys, look, drawLimit, holds); err != nil {
		return c.undo(ctx, look, err)
	}
	c.sess.Submits(text)
	c.type_(submit)
	return c.sentOff(ctx, look, x, holds, release)
}

// sentOff waits until Claude has a message, which its hook says. No hook tells
// of a command, or if the user has none run. So it is also enough when the
// message is not in the input any more, for a command at once.
func (c *Source) sentOff(ctx context.Context, look screen, x *expected, holds func(input) bool, release func()) error {
	gone := 0
	for end := time.Now().Add(cameLimit); time.Now().Before(end); {
		select {
		case <-x.came:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		case <-c.ctx.Done():
			return agentview.ErrOver
		case <-time.After(2 * lookEvery):
		}
		if in, ok := findInput(look.Screen()); ok && holds(in) {
			gone = 0
			continue
		}
		// More than once, as the screen can be in the middle of being drawn.
		if gone++; gone == 5 {
			release()
		} else if gone > 10 && x.quiet {
			return nil
		}
	}
	if gone > 10 {
		return nil
	}
	err := c.undo(ctx, look, errOther)
	// Claude can have stood still, and taken the message before the keys that
	// were to take it back. Then it must not be sent again.
	select {
	case <-x.came:
		return nil
	case <-time.After(lateLimit):
	case <-c.ctx.Done():
	}
	return err
}

// undo takes a message back out of the input, if that has the focus still.
func (c *Source) undo(ctx context.Context, look screen, why error) error {
	err := c.empty(ctx, look)
	c.leave(err != nil)
	if err == nil && errors.Is(why, agentview.ErrDialog) {
		return why
	}
	return errNotTaken
}

// leave notes whether there is text in the input.
func (c *Source) leave(draft bool) {
	if draft {
		c.sess.Undelivered()
	} else {
		c.sess.Discarded()
	}
	c.a.Set(func(s *agentview.State) { s.Draft = draft })
}

// empty clears the input. Each line takes two keys, and one write no more than a
// few: Claude does nothing at all for a hundred of them at once.
func (c *Source) empty(ctx context.Context, look screen) error {
	nothing := func(in input) bool { return in.text == "" && in.first != '!' }
	in, err := c.see(ctx, look, focusLimit, func(input) bool { return true })
	stuck := 0
	for end := time.Now().Add(clearLimit); err == nil && !nothing(in) && time.Now().Before(end); {
		keys := strings.Repeat(keyBefore, 10)
		if in.first == '!' && in.text == "" {
			keys = "\x7f" // which leaves the input for shell commands
		} else if stuck%3 == 2 {
			keys = strings.Repeat(keysAfter, 5)
		}
		before := in
		c.type_(keys)
		in, err = c.see(ctx, look, 10*lookEvery, func(in input) bool { return in != before })
		if stuck++; err == nil {
			stuck = 0
		} else if errors.Is(err, errOther) {
			err = nil // the same to look at, which lines that are alike are as well
		}
	}
	if err == nil && !nothing(in) {
		return errOther
	}
	return err
}

// Drafted looks whether there is text in the input, after keys that say so. It
// can take a moment until those are to be seen.
func (c *Source) Drafted(ctx context.Context) (bool, error) {
	look := c.sess.Look()
	if _, err := c.see(ctx, look, focusLimit, func(input) bool { return true }); err != nil {
		return false, err
	}
	in, err := c.see(ctx, look, echoLimit, func(in input) bool { return in.text != "" || in.first == '!' })
	if err != nil && !errors.Is(err, errOther) {
		return false, err
	}
	draft := in.text != "" || in.first == '!'
	c.leave(draft)
	return draft, nil
}

// Discard throws away what is in the input.
func (c *Source) Discard(ctx context.Context) error {
	c.typeMu.Lock()
	defer c.typeMu.Unlock()
	release, err := c.hold(ctx)
	if err != nil {
		return err
	}
	defer release()
	if err := c.empty(ctx, c.sess.Look()); err != nil {
		if errors.Is(err, errOther) {
			return agentview.ErrDraft
		}
		return err
	}
	c.leave(false)
	return nil
}

// Interrupt ends the turn. At a dialog the same key says no, so none is typed
// without the input to be seen.
func (c *Source) Interrupt(ctx context.Context, _ string) error {
	c.typeMu.Lock()
	defer c.typeMu.Unlock()
	release, err := c.hold(ctx)
	if err != nil {
		return err
	}
	defer release()
	c.mu.Lock()
	over, prompt := c.over, ""
	for _, m := range c.queue {
		if m.begun && !c.proved {
			prompt = m.typed
		}
	}
	c.mu.Unlock()
	if over == nil {
		return agentview.ErrOver
	}
	look := c.sess.Look()
	if _, err := c.see(ctx, look, focusLimit, func(in input) bool { return !in.tall }); err != nil {
		return agentview.ErrDialog
	}
	select {
	case <-over:
		return agentview.ErrOver // by itself, just now
	default:
	}
	c.type_(keyInterrupt)
	vim, begun := c.sess.Vim(), time.Now()
	for time.Since(begun) < overLimit {
		select {
		case <-over:
			return nil
		case <-c.ctx.Done():
			return agentview.ErrOver
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * lookEvery):
		}
		in, ok := findInput(look.Screen())
		if !ok {
			continue
		}
		if prompt != "" && in.holds(prompt) && c.stops(over, c.notBegun) {
			// The hooks for it were not through. Claude puts it back into the
			// input then, and there has been no turn.
			c.leave(true)
			return nil
		}
		if vim && !in.tall && time.Since(begun) > vimLimit {
			// The first one was for the mode of the input. In that mode another
			// one does nothing to it.
			vim = false
			c.type_(keyInterrupt)
		}
	}
	if c.stops(over, func() { c.compacted(false) }) {
		return nil // no hook tells of that
	}
	return errors.New("Claude Code did not end its turn")
}

// stops ends a turn in some way, if it goes on. It reports whether it is over.
func (c *Source) stops(turn chan struct{}, end func()) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.over == turn {
		end()
	}
	return c.over != turn
}

var _ interface {
	agentview.Source
	agentview.Answerer
	agentview.Sender
	agentview.Discarder
	agentview.Interrupter
	agentview.ModeSetter
	agentview.ModelSetter
	agentview.Follower
	agentview.Commander
	agentview.ContextReader
	agentview.Pictured
	agentview.HookReceiver
	agentview.SessionWatcher
} = (*Source)(nil)

// Commands returns the commands that a message can begin with.
func (c *Source) Commands(ctx context.Context) ([]protocol.AgentCommand, error) {
	return commands(ctx, c.home, c.cwd), nil
}
