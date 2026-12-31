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
// mode turns out when it is looked for, which has to end where it began. It does
// without asking anything only where its user has started it so. The caller holds
// c.mu.
func (c *Source) offered() []protocol.AgentMode {
	all := []protocol.AgentMode{protocol.ModeAsk, protocol.ModeEdits, protocol.ModePlan}
	if c.mode != noWayBack {
		all = append(all, protocol.ModeAuto)
	}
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

// SetMode goes through the modes until Claude is in the one that is wanted. Once
// it has begun it goes to an end, also when who asked for it is gone: one of the
// modes on the way can be one in which Claude asks nothing.
func (c *Source) SetMode(ctx context.Context, want protocol.AgentMode) error {
	c.typeMu.Lock()
	defer c.typeMu.Unlock()
	hold, cancel := context.WithTimeout(ctx, keysLimit)
	defer cancel()
	release, err := c.hold(hold)
	if err != nil {
		return err
	}
	defer release()

	ctx = context.WithoutCancel(ctx)
	end := time.Now().Add(keysLimit)
	keys, cancel := context.WithDeadline(ctx, end.Add(-backLimit))
	defer cancel()
	look := c.sess.Look()
	began, ok := await(keys, c, look, focusLimit, findMode)
	if !ok {
		return c.unseen(look, errMode)
	}
	if began == noWayBack && want == protocol.ModeAuto {
		return errNoMode // which is not known, and looking for it would leave this one
	}
	now, late, err := c.cycle(keys, look, began, func(mode string) bool { return modes[mode] == want })
	if err != nil {
		back, cancel := context.WithDeadline(ctx, end)
		defer cancel()
		now = c.goBack(back, look, began, now, late)
	}
	c.inMode(now)
	if errors.Is(err, errNoMode) {
		c.mu.Lock()
		c.without = append(c.without, want)
		c.offer()
		c.mu.Unlock()
	}
	return err
}

// noWayBack is the one mode that Shift+Tab leaves and does not come to.
const noWayBack = "dontAsk"

// cycle goes from one mode to the next until to is content with the one on the
// screen. It returns the last one that it has seen, and whether a key was typed
// since then that did not show yet.
func (c *Source) cycle(ctx context.Context, look screen, now string, to func(string) bool) (is string, late bool, err error) {
	var seen []string
	for !to(now) {
		if slices.Contains(seen, now) {
			return now, false, errNoMode
		}
		seen = append(seen, now)
		c.sess.Moded()
		c.type_(keyMode)
		next, ok := await(ctx, c, look, drawLimit, after(now))
		if !ok {
			return now, true, c.unseen(look, errMode)
		}
		now = next
	}
	return now, false, nil
}

// after finds the mode that comes after another.
func after(mode string) func(*vt.Screen) (string, bool) {
	return func(s *vt.Screen) (string, bool) {
		is, ok := findMode(s)
		return is, ok && is != mode
	}
}

// goBack returns to the mode that a change began in, or else to the one that asks
// about everything, and returns the one that Claude is in: "" if nothing tells.
func (c *Source) goBack(ctx context.Context, look screen, began, now string, late bool) string {
	if began == noWayBack {
		began = "default"
	}
	if late {
		next, ok := await(ctx, c, look, drawLimit, after(now))
		if !ok {
			now, _ = findMode(look.Screen())
			return now
		}
		now = next
	}
	if now, late, _ = c.cycle(ctx, look, now, func(mode string) bool { return mode == began }); late {
		now, _ = findMode(look.Screen())
	}
	return now
}

// offer tells which modes there are to change to. The caller holds c.mu.
func (c *Source) offer() {
	offered := c.offered()
	c.a.Set(func(s *agentview.State) {
		if len(s.Can) > 0 {
			s.Modes = offered
		}
	})
}

// changes notes that Claude uses another model from now on, which can have a mode
// that the last one had not. The caller holds c.mu.
func (c *Source) changes(model string) {
	was := ""
	c.a.Set(func(s *agentview.State) { was, s.Model = s.Model, model })
	was, model = plain(was), plain(model)
	if was != "" && was != model && c.sized == "" {
		c.sized = was
	}
	if was != "" && was != model && len(c.without) > 0 {
		c.without = nil
		c.offer()
	}
}

// plain returns the name of a model without the size of its window, as in
// "[1m]", which not all that tell of it add.
func plain(model string) string {
	name, _, _ := strings.Cut(model, "[")
	return name
}

// inMode notes the mode that the screen shows, since no hook tells of a change.
func (c *Source) inMode(mode string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if mode == "" { // until a hook tells
		c.mode = ""
		c.a.Set(func(s *agentview.State) { s.Mode = nil })
		return
	}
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
	y := pickerTop(s)
	if y < 0 {
		return p, false
	}
	p.at = -1
	below := ""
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
		below += " " + strings.TrimSpace(text) // the hint can be on two lines
	}
	return p, p.at >= 0 && strings.Contains(below, keyHere+" to use this session only")
}

// pickerTop returns the line that the list begins on, or -1 if it is not open.
func pickerTop(s *vt.Screen) int {
	if s == nil {
		return -1
	}
	y := s.Rows - 1
	for y >= 0 && strings.TrimSpace(s.Text(y)) != "Select model" {
		y--
	}
	return y
}

// version is the whole name of one version of a model.
var version = regexp.MustCompile(`^claude-[a-z]+-\d+(?:-\d{1,2})?$`)

// find returns the row for a model: one with its name, or else the one that says
// what Claude uses by itself, when that is the same. A version of a model is only
// in a row that is about this version.
func (p picker) find(name string) int {
	if version.MatchString(name) {
		for i := range p.names {
			if p.model(i) == name {
				return i
			}
		}
		return -1
	}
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

// SetModel takes a model, and an effort if there is one, for this session. Like
// SetMode it goes to an end, so that no list stays open.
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

	ctx = context.WithoutCancel(ctx)
	keys, cancel = context.WithTimeout(ctx, keysLimit)
	defer cancel()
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
		if c.shut(ctx, look) {
			return errModel // a list without the key for this session, say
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
	if version.MatchString(name) && p.find(name) < 0 {
		if !c.shut(ctx, look) {
			return agentview.ErrDialog
		}
		return c.nameModel(ctx, look, name)
	}
	p, err = c.pick(keys, look, p, name, effort)
	if err != nil {
		c.shut(ctx, look)
		return err
	}
	c.sess.Tuned()
	c.type_(keyHere)
	// Claude can ask whether to go on, since a model has to read all of the
	// conversation first. That is for its user to say.
	if _, err := c.see(ctx, look, drawLimit, isEmpty); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if id := p.model(p.at); name != "" && id != "" {
		c.changes(id)
	}
	c.a.Set(func(s *agentview.State) { s.Effort = first(p.effort, s.Effort) })
	return nil
}

// nameModel takes a version that the list does not have. Claude has no way to do
// that for this session only: the sessions to come begin with it as well, which
// the app says before. The effort is the one that Claude keeps for the model.
func (c *Source) nameModel(ctx context.Context, look screen, name string) error {
	keys, cancel := context.WithTimeout(ctx, keysLimit)
	defer cancel()
	command := "/model " + name
	c.type_(pastes(command))
	if _, err := c.see(keys, look, drawLimit, func(in input) bool { return in.holds(command) }); err != nil {
		_ = c.undo(ctx, look, err)
		return errModel
	}
	c.sess.Submits(command)
	c.sess.Tuned()
	c.type_(keySubmit)
	if _, err := c.see(ctx, look, drawLimit, isEmpty); err != nil {
		return err
	}
	// It asks its provider for the model first, and says what came of it.
	if took, _ := await(ctx, c, look, modelLimit, func(s *vt.Screen) (took, ok bool) { return tookModel(s, command) }); !took {
		return errNoModel
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.changes(name)
	c.a.Set(func(s *agentview.State) { s.Effort = "" }) // which a hook tells
	return nil
}

// modelLimit is how long Claude may take to find out about a model.
const modelLimit = 12 * time.Second

// tookModel reads under a command on the screen whether that has set the model.
// ok is false while it says nothing. What is further up is about earlier ones.
func tookModel(s *vt.Screen, command string) (took, ok bool) {
	if s == nil {
		return false, false
	}
	said := ""
	for y := s.Rows - 1; y >= 0; y-- {
		text := strings.TrimSpace(s.Text(y))
		if strings.HasSuffix(text, command) {
			return strings.Contains(said, "Set model to"), strings.HasPrefix(said, "⎿")
		}
		if text != "" {
			said = text
		}
	}
	return false, false
}

// shut closes the list of models if it is open. It has the focus then, so the key
// does not end a turn.
func (c *Source) shut(ctx context.Context, look screen) bool {
	if pickerTop(look.Screen()) < 0 {
		return false
	}
	c.type_(keyInterrupt)
	_, err := c.see(ctx, look, focusLimit, isEmpty)
	return err == nil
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
