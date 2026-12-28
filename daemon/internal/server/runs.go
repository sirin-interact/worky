package server

import "github.com/sirin-interact/worky/daemon/internal/protocol"

func (c *conn) guardRemoval(projectID, path string, fn func() *protocol.Error) *protocol.Error {
	if c.srv.Runs == nil {
		return fn()
	}
	return c.srv.Runs.Remove(projectID, path, fn)
}

// Queue at most one hint per run. On a slow connection the next hint skips
// right to the highest committed sequence. Events themselves stay in SQLite.
func (c *conn) runChanged(h protocol.RunReceipt) {
	if !c.runListen.Load() {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	prev := c.runHints[h.RunID]
	c.runHints[h.RunID] = max(prev, h.Seq)
	if prev == 0 {
		c.sendRunHint(h)
	}
}
func (c *conn) sendRunHint(h protocol.RunReceipt) {
	c.sendThen(protocol.Event{Event: protocol.EventRunChanged, Data: mustMarshal(h)}, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if seq := c.runHints[h.RunID]; seq > h.Seq {
			c.sendRunHint(protocol.RunReceipt{RunID: h.RunID, Seq: seq})
		} else {
			delete(c.runHints, h.RunID)
		}
	})
}
