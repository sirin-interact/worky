package claude

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

const (
	// The most that is read for one page. In a stretch where little can be
	// shown a page has less than was asked for.
	maxRead = 48 << 20
	// How far the start of a call may be from its result.
	maxApart = 16 << 20
)

func newRecord(line []byte) *record {
	var r record
	if json.Unmarshal(line, &r) != nil {
		return nil
	}
	return &r
}

// page returns the last steps that end at or before end.
func page(ctx context.Context, f io.ReaderAt, end int64, agent string, in agentview.Folder, limit int) (out agentview.Page, err error) {
	lines := backFrom(f, end)
	var steps []protocol.AgentStep // the last one first
	results := make(map[string]func(*protocol.AgentStep))
	var output *protocol.AgentText
	thought, message := -1, "" // the step of thinking that came last here
	shown, weight, at, full := 0, 0, end, int64(0)
	for {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		done := shown >= limit || weight >= agentview.MaxPage || lines.read >= maxRead
		if done && full == 0 {
			full = lines.read + 1
		}
		if done && (len(results) == 0 || lines.read > full+maxApart/4 || weight >= 2*agentview.MaxPage) {
			break
		}
		line, begin, err := lines.next()
		if errors.Is(err, io.EOF) {
			at = 0
			break
		}
		if err != nil {
			return out, err
		}
		at = begin
		if !holdsSteps(line) {
			continue
		}
		r := newRecord(line)
		if r == nil || agent == "" && r.Side {
			continue
		}
		var prompts bool
		for _, it := range slices.Backward(items(r, where{agent: agent, at: begin, in: in})) {
			switch {
			case it.finish != nil:
				results[it.result] = it.finish
				continue
			case it.output != nil:
				output = it.output
				continue
			case it.step == nil:
				continue
			}
			s := it.step
			switch s.Kind {
			case protocol.StepTool:
				if finish := results[s.ID]; finish != nil {
					finish(s)
					delete(results, s.ID)
				}
			case protocol.StepCommand:
				s.Text, output = output, nil
			case protocol.StepPrompt:
				prompts = true
			case protocol.StepThinking:
				if thought == len(steps)-1 && thought >= 0 && message == it.message {
					join(s, steps[thought])
					steps = steps[:thought]
				}
				thought, message = len(steps), it.message
			}
			steps = append(steps, *s)
			weight += agentview.Weight(*s)
			if !s.Quiet {
				shown++
			}
		}
		if prompts && r.Parent != nil {
			// The user may have gone back before saying this. What was said in
			// between is no part of the conversation any more.
			if to, ok := lines.skip(*r.Parent); ok {
				at = to
			}
		} else if prompts && agent == "" && r.anew() && lines.leaves() {
			at = 0 // or to before the first prompt
			break
		}
	}
	slices.Reverse(steps)
	out.Steps = steps
	if at > 0 {
		out.Before = strconv.FormatInt(at, 10)
	}
	return out, nil
}

// join puts a step of thinking before another one that is part of the same.
func join(s *protocol.AgentStep, more protocol.AgentStep) {
	s.Ms += more.Ms
	if s.Text == nil {
		s.Text = more.Text
	}
}

// skip goes on before the record with an ID, if there is a prompt between it
// and here. Then it returns where that is.
func (b *back) skip(id string) (at int64, ok bool) {
	mark := []byte(`"uuid":"` + id + `"`)
	ahead := &back{r: b.r, from: b.from, buf: slices.Clone(b.buf)}
	prompt := false
	for ahead.read < maxApart {
		line, begin, err := ahead.next()
		if err != nil {
			return 0, false
		}
		if bytes.Contains(line, mark) {
			if !prompt {
				return 0, false
			}
			// The record itself is still to come.
			b.from, b.buf = begin+int64(len(line))+1, nil
			return b.from, true
		}
		if !prompt && bytes.Contains(line, []byte(`"type":"user"`)) && !bytes.Contains(line, []byte(`"tool_result"`)) {
			if r := newRecord(line); r != nil && r.Type == "user" {
				prompt = slices.ContainsFunc(items(r, where{}), func(it item) bool { return it.step != nil && it.step.Kind == protocol.StepPrompt })
			}
		}
	}
	return 0, false
}

// prompts reports whether a record is what the user said.
func (r *record) prompts() bool {
	return r.Type == "user" && !r.Side && slices.ContainsFunc(items(r, where{}), func(it item) bool {
		return it.step != nil && it.step.Kind == protocol.StepPrompt
	})
}

// anew reports whether a conversation begins with a record, as it does with the
// first prompt, and with another one in its place.
func (r *record) anew() bool { return r.Parent == nil && r.prompts() }

// leaves reports whether there is a prompt before here. One that has a
// conversation begin anew leaves that behind. A conversation that was made
// shorter begins anew as well, but goes on with what was before.
func (b *back) leaves() bool {
	ahead := &back{r: b.r, from: b.from, buf: slices.Clone(b.buf)}
	for ahead.read < maxApart {
		line, _, err := ahead.next()
		if err != nil || bytes.Contains(line, []byte(`"subtype":"compact_boundary"`)) {
			return false
		}
		if !bytes.Contains(line, []byte(`"type":"user"`)) || bytes.Contains(line, []byte(`"tool_result"`)) {
			continue
		}
		if r := newRecord(line); r != nil && r.prompts() {
			return true
		}
	}
	return false
}

// call_ finds the record in which a call began, before a place.
func call_(f io.ReaderAt, end int64, id string, w where) *protocol.AgentStep {
	mark := []byte(`"` + id + `"`)
	lines := backFrom(f, end)
	for lines.read < maxApart {
		line, begin, err := lines.next()
		if err != nil {
			return nil
		}
		if !bytes.Contains(line, mark) || !bytes.Contains(line, []byte(`"type":"assistant"`)) {
			continue
		}
		if r := newRecord(line); r != nil {
			w.at = begin
			for _, it := range items(r, w) {
				if it.step != nil && it.step.ID == id {
					return it.step
				}
			}
		}
	}
	return nil
}

// last is what the end of a conversation says of the agent.
type last struct {
	mode  string
	model string
	usage *usage
}

// lastOf looks through the end of a conversation for it.
func lastOf(f io.ReaderAt, end int64) (l last) {
	lines := backFrom(f, end)
	for lines.read < 4<<20 && (l.mode == "" || l.usage == nil) {
		line, _, err := lines.next()
		if err != nil {
			return l
		}
		mode := l.mode == "" && bytes.HasPrefix(line, []byte(`{"type":"permission-mode"`))
		said := l.usage == nil && bytes.Contains(line, []byte(`"type":"assistant"`))
		if !mode && !said {
			continue
		}
		r := newRecord(line)
		if r == nil {
			continue
		}
		if mode {
			l.mode = r.Mode
		} else if r.Type == "assistant" && !r.Side && !r.APIError && r.Message != nil {
			l.usage, l.model = r.Message.Usage, r.Message.Model
		}
	}
	return l
}

func (u *usage) total() int64 { return u.In + u.Written + u.Read + u.Out }

// readText returns the text that a ref names.
func readText(f *os.File, r ref, in agentview.Folder) (string, error) {
	line, err := lineAt(f, r.at)
	if err != nil {
		return "", agentview.ErrNotFound
	}
	rec := newRecord(line)
	if rec == nil {
		return "", agentview.ErrNotFound
	}
	found, text := false, ""
	w := where{agent: r.agent, at: r.at, in: in, catch: func(block int, part, all string) {
		if block == r.block && part == r.part && !found {
			found, text = true, strings.TrimRight(all, "\r\n")
		}
	}}
	tool, _ := strings.CutPrefix(r.part, "out:")
	if r.part == "patch" {
		tool = "Edit"
	}
	for _, it := range items(rec, w) {
		if it.finish != nil {
			it.finish(&protocol.AgentStep{Kind: protocol.StepTool, Tool: describe(tool, json.RawMessage("{}"), in, func(string, int, string) *protocol.AgentText { return nil })})
		}
	}
	if !found {
		return "", agentview.ErrNotFound
	}
	return text, nil
}
