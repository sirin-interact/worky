package claude

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

const (
	// contextLimit is how long Claude may take, with the MCP servers it starts.
	contextLimit = 30 * time.Second
	// maxItems is how much of a part is told by name.
	maxItems = 50
)

// reading is a second Claude that tells what fills the context. Whoever wants to
// know that meanwhile waits for the same one.
type reading struct {
	conv, model string
	done        chan struct{}
	out         protocol.AgentContextResult
	err         error
}

// Context has a second Claude say what fills the context, since the one in the
// terminal would write it into the conversation. It asks no model.
func (c *Source) Context(ctx context.Context) (protocol.AgentContextResult, error) {
	c.mu.Lock()
	r := c.reading
	if model := c.fullModel(); c.closed {
		c.mu.Unlock()
		return protocol.AgentContextResult{}, context.Canceled
	} else if r == nil || r.conv != c.conv || r.model != model {
		r = &reading{conv: c.conv, model: model, done: make(chan struct{})}
		c.reading = r
		c.wg.Go(func() { c.measure(r) })
	}
	c.mu.Unlock()
	select {
	case <-r.done:
		return r.out, r.err
	case <-ctx.Done():
		return protocol.AgentContextResult{}, ctx.Err()
	}
}

func (c *Source) measure(r *reading) {
	defer close(r.done)
	ctx, cancel := context.WithTimeout(c.ctx, contextLimit)
	defer cancel()
	var raw []byte
	if raw, r.err = c.sess.Aside(ctx, r.conv, r.model, "/context"); r.err == nil {
		r.out, r.err = readContext(raw)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.reading == r {
		c.reading = nil
	}
}

// fullModel returns the model with the size of its window, or "" when that is
// not known and the options of the session say more. The caller holds c.mu.
func (c *Source) fullModel() string {
	model := c.a.Model()
	switch {
	case c.sized == "":
		return ""
	case model == c.sized && c.window >= 1_000_000: // it can also be larger without
		return model + "[1m]"
	}
	return model
}

type contextItem struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Agent  string `json:"agent_type"`
	Server string `json:"server_name"`
	Tokens int64  `json:"tokens"`
}

// readContext finds it in what Claude Code 2.1.354 prints as stream-json.
func readContext(raw []byte) (out protocol.AgentContextResult, err error) {
	for line := range bytes.Lines(raw) {
		var m struct {
			Usage *struct {
				Tokens     int64 `json:"total_tokens"`
				Window     int64 `json:"raw_max_tokens"`
				Categories []struct {
					ID     string `json:"id"`
					Name   string `json:"name"`
					Kind   string `json:"kind"`
					Tokens int64  `json:"tokens"`
				} `json:"categories"`
				Servers []contextItem `json:"mcp_tools"`
				Files   []contextItem `json:"memory_files"`
				Agents  []contextItem `json:"agents"`
				Skills  []contextItem `json:"skills"`
			} `json:"context_usage"`
		}
		if json.Unmarshal(line, &m) != nil || m.Usage == nil || m.Usage.Window <= 0 {
			continue
		}
		u := m.Usage
		out.Tokens, out.Window, out.Parts = u.Tokens, u.Window, []protocol.AgentContextPart{}
		later := false // some MCP tools are not there until Claude looks for them
		for _, k := range u.Categories {
			later = later || k.ID == "mcp_tools_deferred"
		}
		for _, k := range u.Categories {
			part := protocol.AgentContextPart{ID: k.ID, Name: agentview.Line(k.Name), Tokens: k.Tokens}
			switch k.Kind {
			case "used":
				part.State = "used"
			case "free":
				part.State = "free"
			case "buffer":
				part.State = "kept"
			default:
				continue // what is not in the context
			}
			switch k.ID {
			case "mcp_tools":
				// Which of the tools are there is not told.
				if !later {
					part.Items = contextItems(u.Servers)
				}
			case "memory_files":
				part.Items = contextItems(u.Files)
			case "custom_agents":
				part.Items = contextItems(u.Agents)
			case "skills":
				part.Items = contextItems(u.Skills)
			}
			out.Parts = append(out.Parts, part)
		}
		return out, nil
	}
	return out, errors.New("Claude did not say what fills the context")
}

// contextItems puts the tools of an MCP server together.
func contextItems(from []contextItem) []protocol.AgentContextItem {
	var out []protocol.AgentContextItem
	at := make(map[string]int)
	for _, item := range from {
		name := agentview.Line(cmp.Or(item.Server, item.Path, item.Agent, item.Name))
		if i, ok := at[name]; ok {
			out[i].Tokens += item.Tokens
			continue
		}
		at[name] = len(out)
		out = append(out, protocol.AgentContextItem{Name: name, Tokens: item.Tokens})
	}
	slices.SortStableFunc(out, func(a, b protocol.AgentContextItem) int { return cmp.Compare(b.Tokens, a.Tokens) })
	return out[:min(len(out), maxItems)]
}
