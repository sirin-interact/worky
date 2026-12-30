package agentview

import (
	"slices"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// feed is a conversation that at least one view shows. It brings together what
// is told while it happens and what the conversation says later, and gives
// every step its place. Agent.mu guards it.
type feed struct {
	views []*View
	stop  func() // ends the watch
	at    string // the place behind the last settled step

	// begun is set once the steps before the watch are known. What is told
	// earlier waits in early.
	begun bool
	early []func()

	// last is the highest Pos of a settled step, and born the one that the
	// watch began with.
	last, born float64
	lives      map[string]*protocol.AgentStep
	// full has the live steps that a piece had no room in. What comes after it
	// must not close up the hole.
	full map[string]bool
	// moved has the settled steps that are shown otherwise than History gives
	// them, because they were shown before: by the Pos that History gives.
	// settled has their IDs, and order is for forgetting them.
	moved   map[float64]place
	settled map[string]bool
	order   []float64
}

// place is how a step is shown.
type place struct {
	id  string
	pos float64
}

const (
	// maxMoved is how many of these places are kept. They matter only to a view
	// that is opened beside another one, and to steps that go on.
	maxMoved = 1000
	// ahead is how far a live step is put before the settled ones, so that all
	// that is settled meanwhile has its place in between. It is more than a
	// conversation grows by. So the Pos of a view is never less than that of
	// History, and what was forgotten is where it was.
	ahead = 1e9
)

func newFeed() *feed {
	return &feed{lives: make(map[string]*protocol.AgentStep), full: make(map[string]bool), moved: make(map[float64]place), settled: make(map[string]bool)}
}

// begin has the feed go on from a page.
func (f *feed) begin(at string, page Page) {
	f.at, f.begun = at, true
	if n := len(page.Steps); n > 0 {
		f.last = page.Steps[n-1].Pos
	}
	f.born = f.last
	early := f.early
	f.early = nil
	for _, tell := range early {
		tell()
	}
}

// clear makes the feed a new one with the same views.
func (f *feed) clear() {
	views := f.views
	*f = *newFeed()
	f.views = views
}

// maxEarly is how much can wait. A page takes a moment to read, no more.
const maxEarly = 10000

// waits puts something off until the feed has begun.
func (f *feed) waits(tell func()) bool {
	if f.begun {
		return false
	}
	if len(f.early) < maxEarly {
		f.early = append(f.early, tell)
	}
	return true
}

// liveSteps returns the live steps in their order.
func (f *feed) liveSteps() []protocol.AgentStep {
	out := make([]protocol.AgentStep, 0, len(f.lives))
	for _, s := range f.lives {
		out = append(out, *s)
	}
	sortSteps(out)
	return out
}

func sortSteps(steps []protocol.AgentStep) {
	slices.SortFunc(steps, func(a, b protocol.AgentStep) int {
		switch {
		case a.Pos < b.Pos:
			return -1
		case a.Pos > b.Pos:
			return 1
		}
		return 0
	})
}

func (f *feed) live(step protocol.AgentStep) {
	if f.waits(func() { f.live(step) }) {
		return
	}
	if was := f.lives[step.ID]; was != nil {
		step.Pos = was.Pos
	} else if f.settled[step.ID] {
		return // it is settled already, and this is older news
	} else {
		step.Pos = f.last
		for _, s := range f.lives {
			step.Pos = max(step.Pos, s.Pos)
		}
		step.Pos += ahead
	}
	f.lives[step.ID] = &step
	delete(f.full, step.ID)
	for _, v := range f.views {
		v.step(step)
	}
}

func (f *feed) append(id, text string) {
	if f.waits(func() { f.append(id, text) }) {
		return
	}
	s := f.lives[id]
	if s == nil || text == "" || f.full[id] {
		return
	}
	now := *s
	was := protocol.AgentText{}
	if s.Text != nil {
		was = *s.Text
	}
	if len(was.Text)+len(text) > Limit(s.Kind) {
		f.full[id] = true // the rest comes when it is settled
		return
	}
	was.Text += text
	was.Lines = Cut(was.Text, len(was.Text), "").Lines
	now.Text = &was
	f.lives[id] = &now
	for _, v := range f.views {
		v.append(id, text)
	}
}

func (f *feed) settle(at string, steps []protocol.AgentStep) {
	if f.waits(func() { f.settle(at, steps) }) {
		return
	}
	if at != "" {
		f.at = at
	}
	for _, step := range steps {
		natural := step.Pos
		was := f.lives[step.ID]
		moved, known := f.moved[natural]
		switch {
		case known:
			step.ID, step.Pos = moved.id, moved.pos
		case was != nil:
			step.Pos = was.Pos
			delete(f.lives, step.ID)
			delete(f.full, step.ID)
			f.move(natural, step)
			f.last = max(f.last, step.Pos)
		case natural <= f.born:
			// A step from before the watch goes on.
		default:
			// It comes behind the last one, and before what is not settled yet.
			next := 0.0
			for _, s := range f.lives {
				if next == 0 || s.Pos < next {
					next = s.Pos
				}
			}
			if natural <= f.last {
				step.Pos = f.last + 1
			}
			if next != 0 && step.Pos >= next {
				step.Pos = f.last + (next-f.last)/2
			}
			f.last = step.Pos
			f.move(natural, step)
		}
		for _, v := range f.views {
			v.step(step)
		}
	}
}

func (f *feed) move(natural float64, s protocol.AgentStep) {
	f.moved[natural] = place{s.ID, s.Pos}
	f.settled[s.ID] = true
	f.order = append(f.order, natural)
	if len(f.order) > maxMoved {
		for _, natural := range f.order[:maxMoved/2] {
			delete(f.settled, f.moved[natural].id)
			delete(f.moved, natural)
		}
		f.order = slices.Clone(f.order[maxMoved/2:])
	}
}

func (f *feed) gone(ids []string) {
	if f.waits(func() { f.gone(ids) }) {
		return
	}
	for _, id := range ids {
		if f.lives[id] == nil {
			continue
		}
		delete(f.lives, id)
		delete(f.full, id)
		for _, v := range f.views {
			v.gone(id)
		}
	}
}

// arrange has steps from History as the views show them.
func (f *feed) arrange(steps []protocol.AgentStep) {
	for i, s := range steps {
		if p, ok := f.moved[s.Pos]; ok {
			steps[i].ID, steps[i].Pos = p.id, p.pos
		}
	}
}
