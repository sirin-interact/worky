package server

import (
	"net"
	"net/http"
	"sync"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// The most views one client can have open.
const maxViews = 16

// agentConn is what a client has to do with agents.
type agentConn struct {
	mu    sync.Mutex
	over  bool
	views map[uint32]*agentview.View
	next  uint32
	leave func() // ends the subscription
	// turns keeps the messages to a session in their order, although requests
	// run beside each other.
	turns map[string]chan struct{}
}

// hook passes on a call of an agent's hook. It comes from a program on this
// machine, which is no web page, and has the key of its session.
func (s *server) hook(w http.ResponseWriter, r *http.Request) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(host).IsLoopback() || r.Header.Get("Origin") != "" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	s.Agents.ServeHTTP(w, r)
}

// agentWork returns the work of a request about an agent, or nil when it is
// about something else.
func (c *conn) agentWork(req protocol.Request) work {
	hub := c.srv.Agents
	if hub == nil {
		return nil
	}
	switch req.Method {
	case protocol.MethodAgentSubscribe:
		return do(req, func(empty) *protocol.Error { return c.subscribeAgents(hub) })
	case protocol.MethodAgentOpen:
		return c.openAgent(hub, req)
	case protocol.MethodAgentMore:
		return answer(req, func(p protocol.AgentMoreParams) (protocol.AgentMoreResult, *protocol.Error) {
			v, perr := c.view(p.View)
			if perr != nil {
				return protocol.AgentMoreResult{}, perr
			}
			return v.More(c.ctx, p.Before, p.Limit)
		})
	case protocol.MethodAgentClose:
		return do(req, func(p protocol.AgentViewParams) *protocol.Error {
			v, perr := c.view(p.View)
			if perr != nil {
				return perr
			}
			c.agents.mu.Lock()
			delete(c.agents.views, p.View)
			c.agents.mu.Unlock()
			v.Close()
			return nil
		})
	case protocol.MethodAgentRead:
		return withAgent(hub, req, func(a *agentview.Agent, p protocol.AgentReadParams) (protocol.AgentReadResult, *protocol.Error) {
			return a.Read(c.ctx, p.Ref)
		}, func(p protocol.AgentReadParams) string { return p.SessionID })
	case protocol.MethodAgentFollow:
		return func() (any, func(), *protocol.Error) {
			p, perr := decode[protocol.AgentFollowParams](req)
			if perr != nil {
				return nil, nil, perr
			}
			v, perr := c.view(p.View)
			if perr != nil {
				return nil, nil, perr
			}
			out, started, perr := v.Follow(p.ID)
			if perr != nil {
				return nil, nil, perr
			}
			return out, started, nil
		}
	case protocol.MethodAgentUnfollow:
		return do(req, func(p protocol.AgentFollowParams) *protocol.Error {
			v, perr := c.view(p.View)
			if perr == nil {
				v.Unfollow(p.ID)
			}
			return perr
		})
	case protocol.MethodAgentAnswer:
		return withAgent(hub, req, func(a *agentview.Agent, p protocol.AgentAnswerParams) (empty, *protocol.Error) {
			return empty{}, a.Answer(c.ctx, p)
		}, func(p protocol.AgentAnswerParams) string { return p.SessionID })
	case protocol.MethodAgentHandBack:
		return withAgent(hub, req, func(a *agentview.Agent, p protocol.AgentHandBackParams) (empty, *protocol.Error) {
			return empty{}, a.HandBack(p.AskID)
		}, func(p protocol.AgentHandBackParams) string { return p.SessionID })
	case protocol.MethodAgentSend:
		return c.inTurn(req, withAgent(hub, req, func(a *agentview.Agent, p protocol.AgentSendParams) (protocol.AgentSendResult, *protocol.Error) {
			queued, perr := a.Send(c.ctx, p)
			return protocol.AgentSendResult{Queued: queued}, perr
		}, func(p protocol.AgentSendParams) string { return p.SessionID }))
	case protocol.MethodAgentTakeBack:
		return c.inTurn(req, withAgent(hub, req, func(a *agentview.Agent, p protocol.AgentTakeBackParams) (protocol.AgentTakeBackResult, *protocol.Error) {
			return a.TakeBack(p.ID)
		}, func(p protocol.AgentTakeBackParams) string { return p.SessionID }))
	case protocol.MethodAgentInterrupt:
		return withAgent(hub, req, func(a *agentview.Agent, p protocol.AgentInterruptParams) (empty, *protocol.Error) {
			return empty{}, a.Interrupt(c.ctx, p.Turn)
		}, func(p protocol.AgentInterruptParams) string { return p.SessionID })
	case protocol.MethodAgentSetMode:
		return withAgent(hub, req, func(a *agentview.Agent, p protocol.AgentSetModeParams) (empty, *protocol.Error) {
			return empty{}, a.SetMode(c.ctx, p.Mode)
		}, func(p protocol.AgentSetModeParams) string { return p.SessionID })
	case protocol.MethodAgentSetModel:
		return withAgent(hub, req, func(a *agentview.Agent, p protocol.AgentSetModelParams) (empty, *protocol.Error) {
			return empty{}, a.SetModel(c.ctx, p.Model, p.Effort)
		}, func(p protocol.AgentSetModelParams) string { return p.SessionID })
	case protocol.MethodAgentCommands:
		return withAgent(hub, req, func(a *agentview.Agent, _ protocol.AgentCommandsParams) (protocol.AgentCommandsResult, *protocol.Error) {
			list, perr := a.Commands(c.ctx)
			return protocol.AgentCommandsResult{Commands: list}, perr
		}, func(p protocol.AgentCommandsParams) string { return p.SessionID })
	case protocol.MethodAgentContext:
		return withAgent(hub, req, func(a *agentview.Agent, _ protocol.AgentContextParams) (protocol.AgentContextResult, *protocol.Error) {
			return a.Context(c.ctx)
		}, func(p protocol.AgentContextParams) string { return p.SessionID })
	case protocol.MethodAgentPicture:
		return withAgent(hub, req, func(a *agentview.Agent, p protocol.AgentPictureParams) (protocol.AgentPictureResult, *protocol.Error) {
			return a.Picture(c.ctx, p.Ref)
		}, func(p protocol.AgentPictureParams) string { return p.SessionID })
	}
	return nil
}

// withAgent makes work of a function about the agent of a session.
func withAgent[P, R any](hub *agentview.Hub, req protocol.Request, fn func(*agentview.Agent, P) (R, *protocol.Error), session func(P) string) work {
	return answer(req, func(p P) (out R, perr *protocol.Error) {
		a, perr := hub.Agent(session(p))
		if perr != nil {
			return out, perr
		}
		return fn(a, p)
	})
}

// inTurn has a request wait for those before it that are about the messages of
// the same session.
func (c *conn) inTurn(req protocol.Request, run work) work {
	p, _ := decode[protocol.SessionIDParams](req)
	c.agents.mu.Lock()
	before, mine := c.agents.turns[p.SessionID], make(chan struct{})
	if c.agents.turns == nil {
		c.agents.turns = make(map[string]chan struct{})
	}
	c.agents.turns[p.SessionID] = mine
	c.agents.mu.Unlock()
	return func() (any, func(), *protocol.Error) {
		defer func() {
			c.agents.mu.Lock()
			if c.agents.turns[p.SessionID] == mine {
				delete(c.agents.turns, p.SessionID)
			}
			c.agents.mu.Unlock()
			close(mine)
		}()
		if before != nil {
			select {
			case <-before:
			case <-c.ctx.Done():
			}
		}
		return run()
	}
}

func (c *conn) subscribeAgents(hub *agentview.Hub) *protocol.Error {
	c.agents.mu.Lock()
	defer c.agents.mu.Unlock()
	if !c.agents.over && c.agents.leave == nil {
		c.agents.leave = hub.Subscribe()
	}
	return nil
}

func (c *conn) view(id uint32) (*agentview.View, *protocol.Error) {
	c.agents.mu.Lock()
	defer c.agents.mu.Unlock()
	v := c.agents.views[id]
	if v == nil {
		return nil, protocol.Errorf(protocol.ErrNotFound, "no such view")
	}
	return v, nil
}

func (c *conn) openAgent(hub *agentview.Hub, req protocol.Request) work {
	return func() (any, func(), *protocol.Error) {
		p, perr := decode[protocol.AgentOpenParams](req)
		if perr != nil {
			return nil, nil, perr
		}
		a, perr := hub.Agent(p.SessionID)
		if perr != nil {
			return nil, nil, perr
		}
		c.agents.mu.Lock()
		full := len(c.agents.views) >= maxViews
		id := c.agents.next
		c.agents.next++
		c.agents.mu.Unlock()
		if full {
			return nil, nil, protocol.Errorf(protocol.ErrLimit, "%d views are open", maxViews)
		}
		v, out, perr := a.Open(c.ctx, id, p.AgentID, p.Limit, func(event string, data any) int {
			c.send(protocol.Event{Event: event, Data: mustMarshal(data)})
			return len(c.control)
		})
		if perr != nil {
			return nil, nil, perr
		}
		if p.AgentID == "" {
			out.Files = a.Files()
		}
		c.agents.mu.Lock()
		over := c.agents.over
		if !over {
			if c.agents.views == nil {
				c.agents.views = make(map[uint32]*agentview.View)
			}
			c.agents.views[id] = v
		}
		c.agents.mu.Unlock()
		if over {
			v.Close()
		}
		return out, v.Start, nil
	}
}

// closeAgents ends what the client had to do with agents.
func (c *conn) closeAgents() {
	c.agents.mu.Lock()
	c.agents.over = true
	views, leave := c.agents.views, c.agents.leave
	c.agents.views = nil
	c.agents.mu.Unlock()
	for _, v := range views {
		v.Close()
	}
	if leave != nil {
		leave()
	}
}
