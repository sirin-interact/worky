package claude

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/vt"
)

// In a directory that its user has not decided about, Claude asks whether to
// trust it before anything else. No hook tells of that and no hook can answer, so
// the question is read off the screen, and its answer is chosen there with keys.
// Nothing is typed unless the screen has exactly this question, and it is never
// answered by itself.

// The words of the question, as of 2.1.354.
const (
	trustTitle = "Trust this folder?"
	trustAbout = "Files here can run code"
	trustYes   = "Yes, I trust this folder"
	trustNo    = "No, exit"
)

// trustEvery is how often the screen is looked at while Claude starts.
const trustEvery = 100 * time.Millisecond

var trustChoices = []protocol.AgentChoice{
	{ID: "trust", Decision: protocol.Allow, Scope: protocol.ScopeUser}, // its Rule is the folder
	{ID: "leave", Decision: protocol.Deny},
}

// trusting is the question as the screen shows it.
type trusting struct {
	folder string
	yes    bool // the mark is at the yes, and not at the no
}

// findTrust finds the question on a screen, if it is there as a whole.
func findTrust(s *vt.Screen) (q trusting, ok bool) {
	if s == nil {
		return q, false
	}
	y := s.Rows - 1
	for y >= 0 && strings.TrimSpace(s.Text(y)) != trustTitle {
		y--
	}
	if y < 1 || !isRule(s, y-1) {
		return q, false
	}
	about, marks := false, 0
	var options []string
	for y++; y < s.Rows; y++ {
		text := strings.TrimSpace(s.Text(y))
		option, marked := strings.CutPrefix(text, "❯ ")
		switch {
		case option == trustYes || option == trustNo:
			options = append(options, option)
			if marked {
				marks++
				q.yes = option == trustYes
			}
		case marked:
			return q, false // something else can be chosen
		case strings.HasPrefix(text, trustAbout):
			about = true
		case !about:
			q.folder += strings.TrimPrefix(text, "│ ") // in a narrow terminal it goes on in the next line
		}
	}
	slices.Sort(options)
	return q, about && marks == 1 && slices.Equal(options, []string{trustNo, trustYes})
}

// watchTrust passes the question on when Claude asks it, until that says which
// conversation it is in. It has the source to itself: nothing else types before.
func (c *Source) watchTrust() {
	look := c.sess.Look()
	id, gone := "", 0
	for tick := time.NewTicker(trustEvery); ; {
		select {
		case <-tick.C:
		case <-c.ctx.Done():
			tick.Stop()
			return
		}
		heard, runs := c.sess.Heard(), c.sess.Info().Status == protocol.StatusRunning
		q, asks := findTrust(look.Screen())
		if asks && runs && !heard {
			if gone = 0; id == "" {
				id = c.askTrust(q)
			}
			continue
		}
		// More than once, as the screen can be in the middle of being drawn.
		if gone++; id != "" && (gone > 2 || heard || !runs) {
			c.a.Settled(id) // whoever answered it
			c.a.Set(func(s *agentview.State) { s.Shown = false })
			none, model := protocol.StateNone, c.sess.Info().Model
			c.sess.Report(protocol.Report{State: &none, Model: &model}) // it does not wait any more
			id = ""
		}
		if heard || !runs {
			tick.Stop()
			return
		}
	}
}

func (c *Source) askTrust(q trusting) (id string) {
	folder := q.folder
	for _, name := range c.in {
		if letters(folder) == letters(name) {
			folder = name // with the spaces that a line on the screen ends with
		}
	}
	ask := protocol.AgentAsk{
		ID: agentview.NewID("q_"), Kind: protocol.AskTrust, At: agentview.Now(), Here: true,
		Text: agentview.Cut(folder, agentview.MaxInOut, ""), Choices: slices.Clone(trustChoices),
	}
	ask.Choices[0].Rule = folder
	c.a.Set(func(s *agentview.State) { s.Shown = true })
	c.a.Converse("new") // also of one that goes on, which is read once Claude has it
	c.a.Ask(ask)
	return ask.ID
}

// answerTrust chooses an answer on the screen. The mark has to be at it before the
// key that takes it.
func (c *Source) answerTrust(ctx context.Context, choice string) error {
	c.typeMu.Lock()
	defer c.typeMu.Unlock()
	yes := choice == trustChoices[0].ID
	look := c.sess.Look()
	q, ok := findTrust(look.Screen())
	if !ok || c.sess.Heard() {
		return agentview.ErrOver
	}
	if q.yes != yes {
		// The no is the first of the two.
		key := keyUp
		if yes {
			key = keyDown
		}
		c.type_(key)
		if _, ok := await(ctx, c, look, drawLimit, func(s *vt.Screen) (trusting, bool) {
			q, ok := findTrust(s)
			return q, ok && q.yes == yes
		}); !ok {
			return errNotTaken
		}
	}
	c.type_("\r")
	c.mu.Lock()
	c.declined = !yes
	c.mu.Unlock()
	return nil
}
