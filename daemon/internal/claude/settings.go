package claude

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/vt"
)

// The mode and the model of a Claude that runs are changed with the keys that
// its user has for it: Shift+Tab goes from one mode to the next, and /model
// opens a list. As with messages, each key waits for the screen to show what the
// one before has done, and Claude is kept from its next tool meanwhile. So it
// does nothing in a mode that is only passed on the way.
const (
	keyMode  = "\x1b[Z" // Shift+Tab
	keyUp    = "\x1b[A"
	keyDown  = "\x1b[B"
	keyRight = "\x1b[C"
	keyLeft  = "\x1b[D"
	// Takes what the list of models is at for this session only. Enter would
	// have the sessions to come begin with it as well.
	keyHere = "s"
)

var (
	errMode     = errors.New("Claude Code did not change its mode")
	errNoMode   = fmt.Errorf("this mode: %w", agentview.ErrNotFound)
	errModel    = errors.New("Claude Code did not change its model")
	errNoModel  = fmt.Errorf("this model: %w", agentview.ErrNotFound)
	errNoEffort = fmt.Errorf("this effort for the model: %w", agentview.ErrNotFound)
)

// footers are the modes as they stand below the input.
var footers = []struct{ shown, mode string }{
	{"manual mode on", "default"}, {"accept edits on", "acceptEdits"}, {"plan mode on", "plan"},
	{"auto mode on", "auto"}, {"bypass permissions on", "bypassPermissions"}, {"don't ask on", "dontAsk"},
}

// findMode returns the mode that a screen shows while the input has the focus.
func findMode(s *vt.Screen) (mode string, ok bool) {
	if _, ok := findInput(s); !ok {
		return "", false
	}
	for y := s.Rows - 1; y > s.Y && !isRule(s, y); y-- {
		text := s.Text(y)
		for _, f := range footers {
			if strings.Contains(text, f.shown) {
				return f.mode, true
			}
		}
	}
	return "", false
}

// await looks at the screen until find is content with it.
func await[T any](ctx context.Context, c *Source, look screen, limit time.Duration, find func(*vt.Screen) (T, bool)) (is T, ok bool) {
	for end := time.Now().Add(limit); ; {
		if is, ok = find(look.Screen()); ok || time.Now().After(end) {
			return is, ok
		}
		select {
		case <-time.After(lookEvery):
		case <-ctx.Done():
			return is, false
		case <-c.ctx.Done():
			return is, false
		}
	}
}

// offered returns the modes there are to change to. Whether Claude has its auto
// mode turns out when it is looked for, and it does without asking anything only
// where its user has started it so. The caller holds c.mu.
func (c *Source) offered() []protocol.AgentMode {
	all := []protocol.AgentMode{protocol.ModeAsk, protocol.ModeEdits, protocol.ModePlan, protocol.ModeAuto}
	if c.free {
		all = append(all, protocol.ModeAll)
	}
	return slices.DeleteFunc(all, func(m protocol.AgentMode) bool { return slices.Contains(c.without, m) })
}

// startsFree reports whether a command lets Claude do without asking.
func startsFree(command []string) bool {
	for i, arg := range command {
		switch arg {
		case "--dangerously-skip-permissions", "--allow-dangerously-skip-permissions", "--permission-mode=bypassPermissions":
			return true
		case "--permission-mode":
			if i+1 < len(command) && command[i+1] == "bypassPermissions" {
				return true
			}
		}
	}
	return false
}

// SetMode goes through the modes until Claude is in the one that is wanted.
func (c *Source) SetMode(ctx context.Context, want protocol.AgentMode) error {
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
	now, ok := await(keys, c, look, focusLimit, findMode)
	if !ok {
		return c.unseen(look, errMode)
	}
	var seen []string
	for modes[now] != want && !slices.Contains(seen, now) {
		seen = append(seen, now)
		c.sess.Moded()
		c.type_(keyMode)
		next, ok := await(keys, c, look, drawLimit, func(s *vt.Screen) (string, bool) {
			mode, ok := findMode(s)
			return mode, ok && mode != now
		})
		if !ok {
			c.inMode(now)
			return c.unseen(look, errMode)
		}
		now = next
	}
	c.inMode(now)
	if modes[now] == want {
		return nil
	}
	// All around, and back where it was.
	c.mu.Lock()
	c.without = append(c.without, want)
	offered := c.offered()
	c.mu.Unlock()
	c.a.Set(func(s *agentview.State) { s.Modes = offered })
	return errNoMode
}

// inMode notes the mode that the screen shows, since no hook tells of a change.
func (c *Source) inMode(mode string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.setMode(mode)
}

// unseen returns the error for a screen that is not as expected.
func (c *Source) unseen(look screen, other error) error {
	if in, ok := findInput(look.Screen()); !ok {
		return agentview.ErrDialog
	} else if in.text != "" {
		return agentview.ErrDraft // a list for it can stand where the mode does
	}
	return other
}

// picker is the list of models that /model opens.
type picker struct {
	names, about []string
	at           int
	effort       string // "" where there is none to choose
}

var (
	pickerRow = regexp.MustCompile(`^\s*(❯)?\s*\d+\.\s+(\S.*)$`)
	// The name and what is said about it are apart, with a mark on the one in use.
	pickerGap    = regexp.MustCompile(`\s*✔\s*|\s{2,}`)
	pickerEffort = regexp.MustCompile(`(?i)\b(low|medium|high|x-?high|max) effort\b`)
	modelNamed   = regexp.MustCompile(`\b([A-Z][a-z]+) (\d+)(?:\.(\d+))?\b`)
)

var efforts = []string{"low", "medium", "high", "xhigh", "max"}

// findPicker finds the list on a screen, if a key takes from it for the session.
func findPicker(s *vt.Screen) (p picker, ok bool) {
	if s == nil {
		return p, false
	}
	y := s.Rows - 1
	for y >= 0 && strings.TrimSpace(s.Text(y)) != "Select model" {
		y--
	}
	if y < 0 {
		return p, false
	}
	p.at = -1
	for y++; y < s.Rows; y++ {
		text := s.Text(y)
		if m := pickerRow.FindStringSubmatch(text); m != nil {
			parts := pickerGap.Split(m[2], 2)
			if m[1] != "" {
				p.at = len(p.names)
			}
			p.names = append(p.names, parts[0])
			p.about = append(p.about, strings.Join(parts[1:], ""))
		} else if m := pickerEffort.FindStringSubmatch(text); m != nil {
			p.effort = strings.ReplaceAll(strings.ToLower(m[1]), "-", "")
		}
		ok = ok || strings.Contains(text, keyHere+" to use this session only")
	}
	return p, ok && p.at >= 0
}

// find returns the row for a model: one with its name, or else the one that says
// what Claude uses by itself, when that is the same.
func (p picker) find(name string) int {
	kind := strings.TrimPrefix(strings.ToLower(name), "claude-")
	kind, _, _ = strings.Cut(kind, "-")
	if i := slices.IndexFunc(p.names, func(n string) bool { return strings.EqualFold(n, kind) }); i >= 0 {
		return i
	}
	return slices.IndexFunc(p.about, func(about string) bool {
		return strings.Contains(strings.ToLower(about), "currently "+kind+" ")
	})
}

// model returns the ID of the model that a row is about, or "".
func (p picker) model(i int) string {
	m := modelNamed.FindStringSubmatch(p.about[i])
	if m == nil {
		return ""
	}
	id := "claude-" + strings.ToLower(m[1]) + "-" + m[2]
	if m[3] != "" {
		id += "-" + m[3]
	}
	return id
}

// SetModel takes a model, and an effort if there is one, for this session.
func (c *Source) SetModel(ctx context.Context, name, effort string) error {
	if effort != "" && !slices.Contains(efforts, effort) {
		return errNoEffort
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
	const command = "/model"
	c.type_(pastes(command))
	if _, err := c.see(keys, look, drawLimit, func(in input) bool { return in.holds(command) }); err != nil {
		_ = c.undo(ctx, look, err)
		return errModel
	}
	c.sess.Submits(command)
	c.type_(keySubmit)
	p, ok := await(keys, c, look, drawLimit, findPicker)
	if !ok {
		if _, ok := findInput(look.Screen()); ok {
			_ = c.undo(ctx, look, errOther)
			return errModel
		}
		return agentview.ErrDialog
	}

	c.mu.Lock()
	c.a.Set(func(s *agentview.State) {
		if name == s.Model {
			name = "" // the list is at it
		}
	})
	c.mu.Unlock()
	p, err = c.pick(keys, look, p, name, effort)
	if err != nil {
		// The list has the focus still, so this does not end a turn.
		if _, ok := findPicker(look.Screen()); ok {
			c.type_(keyInterrupt)
			_, _ = c.see(ctx, look, focusLimit, isEmpty)
		}
		return err
	}
	c.type_(keyHere)
	// Claude can ask whether to go on, since a model has to read all of the
	// conversation first. That is for its user to say.
	if _, err := c.see(ctx, look, drawLimit, isEmpty); err != nil {
		return err
	}
	c.a.Set(func(s *agentview.State) {
		if id := p.model(p.at); name != "" && id != "" {
			s.Model = id
		}
		s.Effort = first(p.effort, s.Effort)
	})
	return nil
}

// pick goes to a model in the list, or stays if name is "", and to an effort.
func (c *Source) pick(ctx context.Context, look screen, p picker, name, effort string) (picker, error) {
	to := p.at
	if name != "" {
		if to = p.find(name); to < 0 {
			return p, errNoModel
		}
	}
	for p.at != to {
		key, before := keyDown, p.at
		if to < p.at {
			key = keyUp
		}
		c.type_(key)
		next, ok := await(ctx, c, look, drawLimit, func(s *vt.Screen) (picker, bool) {
			p, ok := findPicker(s)
			return p, ok && p.at != before
		})
		if !ok || len(next.names) != len(p.names) {
			return p, errModel
		}
		p = next
	}
	for effort != "" && p.effort != effort {
		key, before := keyRight, p.effort
		if slices.Index(efforts, effort) < slices.Index(efforts, before) {
			key = keyLeft
		}
		if before == "" {
			return p, errNoEffort
		}
		c.type_(key)
		next, ok := await(ctx, c, look, echoLimit, func(s *vt.Screen) (picker, bool) {
			p, ok := findPicker(s)
			return p, ok && p.effort != before
		})
		if !ok {
			return p, errNoEffort
		}
		p = next
	}
	return p, nil
}
