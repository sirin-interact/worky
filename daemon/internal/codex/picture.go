package codex

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// partImage is the part of a ref that names a picture of an item. Its from says
// which one.
const partImage = "p#"

// image is a picture as Codex has it: a file, or base64.
type image struct {
	path, media, data string
}

// inURL takes a picture out of a data URL. Codex shows the model others too, but
// nothing is fetched from elsewhere here.
func inURL(url string) image {
	head, data, _ := strings.Cut(url, ",")
	media, ok := strings.CutPrefix(head, "data:")
	media, ok2 := strings.CutSuffix(media, ";base64")
	if !ok || !ok2 {
		return image{}
	}
	return image{media: media, data: data}
}

func inFile(path string) image { return image{path: path, media: agentview.PictureType(path)} }

// images returns the pictures of an item that a client can be given.
func (it *item) images() (out []image) {
	var all []image
	switch it.Type {
	case "userMessage":
		var parts []struct {
			Type string `json:"type"`
			URL  string `json:"url"`
			Path string `json:"path"`
		}
		_ = json.Unmarshal(it.Content, &parts)
		for _, p := range parts {
			switch p.Type {
			case "image":
				all = append(all, inURL(p.URL))
			case "localImage":
				all = append(all, inFile(p.Path))
			}
		}
	case "imageView":
		all = append(all, inFile(it.Path))
	case "imageGeneration":
		if it.Saved != "" {
			all = append(all, inFile(it.Saved))
			break
		}
		var data string
		_ = json.Unmarshal(it.Result, &data)
		all = append(all, image{media: "image/png", data: data})
	case "mcpToolCall":
		var result struct {
			Content []struct {
				Type  string `json:"type"`
				Data  string `json:"data"`
				Media string `json:"mimeType"`
			} `json:"content"`
		}
		_ = json.Unmarshal(it.Result, &result)
		for _, p := range result.Content {
			if p.Type == "image" {
				all = append(all, image{media: p.Media, data: p.Data})
			}
		}
	case "dynamicToolCall":
		for _, p := range it.Items {
			if p.Type == "inputImage" {
				all = append(all, inURL(p.ImageURL))
			}
		}
	}
	for _, p := range all {
		if agentview.IsPicture(p.media) && (p.data != "" || filepath.IsAbs(p.path)) && len(out) < agentview.MaxPictures {
			out = append(out, p)
		}
	}
	return out
}

// stepOf returns what a client sees of an item in a conversation.
func (c *Source) stepOf(t *thread, turn string, it *item) (protocol.AgentStep, bool) {
	s, ok := it.step(c.in, c.cutter(t, turn, it.ID))
	var pictures []protocol.AgentPicture
	for i, p := range it.images() {
		pictures = append(pictures, protocol.AgentPicture{
			Ref: ref{kind: refItem, thread: t.id, turn: turn, item: it.ID, part: partImage, from: i}.String(), Type: p.media,
		})
	}
	if s.Tool != nil {
		s.Tool.Pictures = pictures
	} else if s.Kind == protocol.StepPrompt {
		s.Pictures = pictures
	}
	return s, ok
}

// Picture returns one of an item.
func (c *Source) Picture(ctx context.Context, name string) (none agentview.Picture, err error) {
	r, ok := parseRef(name)
	if !ok || r.part != partImage {
		return none, agentview.ErrNotFound
	}
	c.mu.Lock()
	t := c.known(r.thread)
	c.mu.Unlock()
	if t == nil {
		return none, agentview.ErrNotFound
	}
	it, err := c.item(ctx, r)
	if err != nil {
		return none, err
	}
	all := it.images()
	if r.from >= len(all) {
		return none, agentview.ErrNotFound
	}
	p := all[r.from]
	if p.path != "" {
		return agentview.Picture{Path: p.path}, nil
	}
	data, err := base64.StdEncoding.DecodeString(p.data)
	if err != nil {
		return none, agentview.ErrNotFound
	}
	return agentview.Picture{Type: p.media, Data: data}, nil
}
