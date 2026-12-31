package claude

import (
	"context"
	"encoding/json"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// Claude Code writes every picture into the conversation, in base64. A step only
// says where it is.

// source is what a picture in a record is, without the picture.
type source struct {
	Type  string `json:"type"`
	Media string `json:"media_type"`
	Data  length `json:"data"`
}

// length stands for a text of which only the length is kept.
type length int

func (n *length) UnmarshalJSON(raw []byte) error {
	*n = length(len(raw))
	return nil
}

// partImage is the part of a ref that names a picture. Its from is 0 for one in
// a message, and counts from 1 in the result of a tool.
const partImage = "image"

// pictures returns the pictures among some blocks. at says by which block, and
// which part of that, one is found again.
func (w where) pictures(blocks []block, at func(i int) (block, from int)) (out []protocol.AgentPicture) {
	for i, b := range blocks {
		s := b.Source
		if b.Type != "image" || s == nil || s.Type != "base64" || s.Data <= 2 || !agentview.IsPicture(s.Media) || len(out) == agentview.MaxPictures {
			continue
		}
		block, from := at(i)
		out = append(out, protocol.AgentPicture{Ref: ref{w.agent, w.at, block, partImage, from}.String(), Type: s.Media})
	}
	return out
}

// pictured gives the pictures of a message to its step.
func pictured(list []item, pictures []protocol.AgentPicture) []item {
	for _, it := range list {
		if it.step != nil && it.step.Kind == protocol.StepPrompt {
			it.step.Pictures = pictures
		}
	}
	return list
}

// Picture reads one from a conversation.
func (c *Source) Picture(_ context.Context, name string) (p agentview.Picture, err error) {
	r, ok := parseRef(name)
	if !ok || r.part != partImage {
		return p, agentview.ErrNotFound
	}
	f, err := c.open(r.agent)
	if err != nil {
		return p, agentview.ErrNotFound
	}
	defer f.Close()
	line, err := lineAt(f, r.at)
	if err != nil {
		return p, agentview.ErrNotFound
	}
	rec := newRecord(line)
	var content json.RawMessage
	switch {
	case rec == nil:
	case rec.Message != nil:
		content = rec.Message.Content
	case rec.Attachment != nil:
		content = rec.Attachment.Prompt
	}
	raw, ok := nth(content, r.block)
	if ok && r.from > 0 {
		var result struct {
			Content json.RawMessage `json:"content"`
		}
		_ = json.Unmarshal(raw, &result)
		raw, ok = nth(result.Content, r.from-1)
	}
	var is struct {
		Source struct {
			Media string `json:"media_type"`
			Data  []byte `json:"data"`
		} `json:"source"`
	}
	if !ok || json.Unmarshal(raw, &is) != nil {
		return p, agentview.ErrNotFound
	}
	return agentview.Picture{Type: is.Source.Media, Data: is.Source.Data}, nil
}

// nth returns an element of a list.
func nth(list json.RawMessage, n int) (json.RawMessage, bool) {
	var all []json.RawMessage
	if json.Unmarshal(list, &all) != nil || n < 0 || n >= len(all) {
		return nil, false
	}
	return all[n], true
}
