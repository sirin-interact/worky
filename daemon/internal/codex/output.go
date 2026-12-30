package codex

import (
	"context"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// The end of an output that Follow gives.
const followTail = 4 << 10

// output is what a command that runs has put out. The mutex of the source
// guards it.
type output struct {
	buf  []byte
	cut  bool // something in front is missing
	next int
	tell map[int]func(agentview.Output)
}

func newOutput() *output { return &output{tell: make(map[int]func(agentview.Output))} }

func (o *output) write(text string) {
	o.buf = append(o.buf, text...)
	if len(o.buf) > maxOutput {
		o.buf, o.cut = append([]byte(nil), o.buf[len(o.buf)-maxOutput/2:]...), true
	}
	for _, tell := range o.tell {
		tell(agentview.Output{Text: text})
	}
}

func (o *output) end() {
	for _, tell := range o.tell {
		tell(agentview.Output{Ended: true})
	}
	clear(o.tell)
}

// Follow gives the output of a command that runs, by its step or its task. That
// of a task is there after its end as well.
func (c *Source) Follow(id string, more func(agentview.Output)) (agentview.Output, func(), error) {
	c.mu.Lock()
	k := c.cmds[id]
	var w *work
	var t *thread
	if k != nil {
		t, w = k.thread, k.work
	} else {
		for _, one := range c.threads {
			if found := one.works[id]; found != nil {
				t, w = one, found
			}
		}
	}
	if w == nil || w.out == nil {
		c.mu.Unlock()
		return agentview.Output{}, nil, agentview.ErrNotFound
	}
	r := ref{kind: refOutput, thread: t.id, turn: w.turn, item: w.item.ID, part: partOutput}
	if k == nil || k.info.State == protocol.AgentRunning {
		defer c.mu.Unlock()
		text, cut := agentview.Tail(string(w.out.buf), followTail)
		n := w.out.next
		w.out.next++
		w.out.tell[n] = more
		now := agentview.Output{Text: text, Skipped: cut || w.out.cut}
		if cut {
			now.More = r.String()
		}
		return now, func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			delete(w.out.tell, n)
		}, nil
	}
	c.mu.Unlock()
	ctx, cancel := context.WithTimeout(c.ctx, answerLimit)
	defer cancel()
	it, err := c.item(ctx, r)
	if err != nil {
		return agentview.Output{}, nil, err
	}
	text, cut := agentview.Tail(it.text(partOutput, c.cwd), followTail)
	now := agentview.Output{Text: text, Skipped: cut, Ended: true}
	if cut {
		r.kind = refItem
		now.More = r.String()
	}
	return now, nil, nil
}
