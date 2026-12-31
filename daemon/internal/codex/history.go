package codex

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// Codex lists the items of a conversation in pages, from the end on, and does
// not number them. So they get their places here when a view has them: by the
// order of the list, around the ones that have a place already.

// The most items that are asked for at a time. They come with all their texts.
const pageItems = 10

// entry is an item in the list of a conversation.
type entry struct {
	Turn string          `json:"turnId"`
	Item json.RawMessage `json:"item"`
}

// Watch has the steps of a conversation told from here on.
func (c *Source) Watch(agent string) (string, func(), error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.shownThread(agent)
	if t == nil {
		if agent == "" {
			return "", func() {}, nil // it waits for an answer before it starts
		}
		return "", nil, agentview.ErrNotFound
	}
	t.watched = true
	if t.pos == nil || len(t.pos) > maxPlaces {
		t.pos, t.low, t.high = make(map[string]float64), firstPos+1, firstPos
	}
	works := make([]*work, 0, len(t.works))
	for _, w := range t.works {
		if w.task == nil {
			works = append(works, w)
		}
	}
	slices.SortFunc(works, func(a, b *work) int { return a.n - b.n })
	for _, w := range works {
		if w.step.ID != "" {
			c.look(t, w)
		}
	}
	return "", func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		t.watched = false
	}, nil
}

func (c *Source) shownThread(agent string) *thread {
	if agent == "" {
		return c.main
	}
	for _, t := range c.threads {
		if t.agent == agent {
			return t
		}
	}
	return nil
}

// place returns the place of an item, which is the next one when it is new.
// Like all that is about places, it is for a conversation that had a view.
func (t *thread) place(id string) float64 {
	at, ok := t.pos[id]
	if !ok {
		t.high++
		at = t.high
		t.pos[id] = at
	}
	return at
}

// extraPos returns the place of an extra step, which is before the next item
// however many there are.
func (t *thread) extraPos(e extra) float64 {
	part := float64(e.n) / float64(e.n+maxExtras)
	if e.after == "" {
		return part
	}
	return t.place(e.after) + part
}

// arrange gives places to items that follow each other.
func (t *thread) arrange(ids []string) {
	for i := 0; i < len(ids); i++ {
		if _, ok := t.pos[ids[i]]; ok {
			continue
		}
		end := i
		for end < len(ids) {
			if _, ok := t.pos[ids[end]]; ok {
				break
			}
			end++
		}
		n := end - i
		switch {
		case i > 0 && end < len(ids):
			from := t.pos[ids[i-1]]
			step := (t.pos[ids[end]] - from) / float64(n+1)
			for k := range n {
				t.pos[ids[i+k]] = from + float64(k+1)*step
			}
		case i > 0:
			for k := range n {
				t.place(ids[i+k])
			}
		default:
			t.low -= float64(n)
			for k := range n {
				t.pos[ids[i+k]] = t.low + float64(k)
			}
		}
		i = end
	}
}

// History returns steps from the list of a conversation.
func (c *Source) History(ctx context.Context, agent, before string, limit int) (agentview.Page, error) {
	c.mu.Lock()
	t := c.shownThread(agent)
	if t == nil && agent == "" {
		c.mu.Unlock()
		return agentview.Page{}, nil
	}
	if t == nil {
		c.mu.Unlock()
		return agentview.Page{}, agentview.ErrNotFound
	}
	s, err := c.connected()
	c.mu.Unlock()
	if err != nil {
		return agentview.Page{}, err
	}

	type shown struct {
		id   string
		step protocol.AgentStep
		ok   bool
	}
	var list []shown // from the last to the first
	cursor, more, steps, weight := before, true, 0, 0
	for more && steps < limit && weight < agentview.MaxPage {
		params := object{"threadId": t.id, "sortDirection": "desc", "limit": min(limit-steps, pageItems)}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var is struct {
			Data []entry `json:"data"`
			Next string  `json:"nextCursor"`
		}
		if err := s.ask(ctx, "thread/items/list", params, &is); err != nil {
			if refused(err) && before == "" && len(list) == 0 {
				more = false
				break // nothing was said yet
			}
			if refused(err) {
				err = agentview.ErrNotFound // the place is of another conversation
			}
			return agentview.Page{}, err
		}
		for _, e := range is.Data {
			it, ok := readItem(e.Item)
			if !ok {
				continue
			}
			step, ok := c.stepOf(t, e.Turn, &it)
			if step.State == protocol.AgentRunning {
				step.State = protocol.AgentStopped // its Codex is gone
			}
			list = append(list, shown{it.ID, step, ok})
			if ok {
				steps++
				weight += agentview.Weight(step)
			}
		}
		if cursor, more = is.Next, is.Next != ""; len(is.Data) == 0 {
			more = false
		}
	}
	slices.Reverse(list)

	c.mu.Lock()
	defer c.mu.Unlock()
	page := agentview.Page{Steps: []protocol.AgentStep{}}
	if t.pos == nil {
		return page, nil
	}
	if more {
		page.Before = cursor
	}
	ids := make([]string, len(list))
	for i, e := range list {
		ids[i] = e.id
	}
	t.arrange(ids)
	extras := func(after string) {
		for _, e := range t.extras {
			if e.after == after {
				e.step.Pos = t.extraPos(e)
				page.Steps = append(page.Steps, e.step)
			}
		}
	}
	if !more {
		extras("")
	}
	for _, e := range list {
		if e.ok && !t.hidden[e.id] {
			e.step.Pos = t.pos[e.id]
			c.sizes(t, &e.step)
			page.Steps = append(page.Steps, e.step)
		}
		extras(e.id)
	}
	slices.SortStableFunc(page.Steps, func(a, b protocol.AgentStep) int {
		switch {
		case a.Pos < b.Pos:
			return -1
		case a.Pos > b.Pos:
			return 1
		}
		return 0
	})
	return page, nil
}

// ref says where a text is that was cut.
type ref struct {
	kind               string
	thread, turn, item string
	part               string
	from               int
}

const (
	refItem   = "i" // a part of an item
	refOutput = "o" // what a command that runs has put out
)

func (r ref) String() string {
	return strings.Join([]string{r.kind, r.thread, r.turn, r.item, r.part, strconv.Itoa(r.from)}, "|")
}

func parseRef(text string) (r ref, ok bool) {
	f := strings.Split(text, "|")
	if len(f) != 6 {
		return r, false
	}
	n, err := strconv.Atoi(f[5])
	return ref{f[0], f[1], f[2], f[3], f[4], n}, err == nil && n >= 0
}

// Read returns a part of a text.
func (c *Source) Read(ctx context.Context, text string) (string, string, error) {
	r, ok := parseRef(text)
	if !ok {
		return "", "", agentview.ErrNotFound
	}
	c.mu.Lock()
	t := c.known(r.thread)
	if t == nil {
		c.mu.Unlock()
		return "", "", agentview.ErrNotFound
	}
	all, found := "", false
	if w := t.works[r.item]; r.kind == refOutput && w != nil && w.out != nil {
		all, found = string(w.out.buf), true
	}
	c.mu.Unlock()
	if !found {
		// When the command has ended meanwhile, its item has all of it.
		it, err := c.item(ctx, r)
		if err != nil {
			return "", "", err
		}
		all = it.text(r.part, c.in)
	}
	part, next := agentview.Part(all, r.from)
	if next < 0 {
		return part, "", nil
	}
	r.from = next
	return part, r.String(), nil
}

// item asks for an item again.
func (c *Source) item(ctx context.Context, r ref) (item, error) {
	s, err := c.connected()
	if err != nil {
		return item{}, err
	}
	var is struct {
		Data []entry `json:"data"`
	}
	if err := s.ask(ctx, "thread/items/read", object{"threadId": r.thread, "turnId": r.turn, "itemIds": []string{r.item}}, &is); err != nil {
		if refused(err) {
			err = agentview.ErrNotFound
		}
		return item{}, err
	}
	for _, e := range is.Data {
		if it, ok := readItem(e.Item); ok && it.ID == r.item {
			return it, nil
		}
	}
	return item{}, agentview.ErrNotFound
}
