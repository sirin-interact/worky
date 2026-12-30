package claude

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// Claude has every command write into a file of its own. For one in the
// background it says which. For one it waits for it does not, and removes the
// file at the end. That one is found by when it was made.

const (
	outputTail = 4 << 10
	outputMost = 64 << 10
	// How long after the start of a command its file is made, at most.
	madeWithin = 3 * time.Second
	madeBefore = 100 * time.Millisecond
)

// reader is an output that is followed.
type reader struct {
	id   string
	path string // "" until it is found
	at   int64
	over bool
	more func(agentview.Output)
}

// Follow gives the output of a command.
func (c *Source) Follow(id string, more func(agentview.Output)) (now agentview.Output, stop func(), err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r := &reader{id: id, more: more}
	t, call := c.tasks[id], c.calls[id]
	switch {
	case t != nil && t.t.Type == protocol.TaskCommand:
		r.path, r.over = t.path, !t.runs()
		if r.path == "" {
			r.path = filepath.Join(c.outputs(), id+".output")
		}
	case call != nil && isShell(call.name) && !call.over:
		r.path = c.outputOf(call)
	default:
		return now, nil, agentview.ErrNotFound
	}
	if r.path != "" {
		now = r.begin()
		now.More = "f/0/" + r.id
	}
	if now.Ended = r.over; now.Ended {
		return now, nil, nil
	}
	c.follow[id] = r
	c.look()
	return now, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.follow[id] == r {
			delete(c.follow, id)
		}
	}, nil
}

// begin returns the end of the output.
func (r *reader) begin() (out agentview.Output) {
	f, err := os.Open(r.path)
	if err != nil {
		return out
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return out
	}
	r.at = max(0, info.Size()-2*outputTail)
	text := r.read(f, info.Size())
	out.Text, out.Skipped = agentview.Tail(text, outputTail)
	out.Skipped = out.Skipped || info.Size() > 2*outputTail
	return out
}

// read returns what there is up to end. Half a character at the end waits for
// the rest of it.
func (r *reader) read(f io.ReaderAt, end int64) string {
	if end <= r.at {
		return ""
	}
	buf := make([]byte, end-r.at)
	n, _ := f.ReadAt(buf, r.at)
	buf = buf[:n]
	for cut := 1; cut <= 3 && cut < len(buf); cut++ {
		c := buf[len(buf)-cut]
		if c < 0x80 {
			break
		}
		if c >= 0xc0 { // the start of one with 2 to 4 bytes
			need := 2
			if c >= 0xf0 {
				need = 4
			} else if c >= 0xe0 {
				need = 3
			}
			if need > cut {
				buf = buf[:len(buf)-cut]
			}
			break
		}
	}
	r.at += int64(len(buf))
	return string(buf)
}

// takeOutputs passes on what came since the last time.
func (c *Source) takeOutputs() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, r := range c.follow {
		if call := c.calls[id]; c.tasks[id] == nil && (call == nil || call.over) {
			r.over = true
		}
		var out agentview.Output
		if r.path == "" && !r.over {
			if r.path = c.outputOf(c.calls[id]); r.path == "" {
				continue
			}
			out = r.begin()
		} else if f, err := os.Open(r.path); err == nil {
			if info, err := f.Stat(); err == nil {
				if info.Size()-r.at > outputMost {
					r.at, out.Skipped = info.Size()-outputMost, true
				}
				out.Text = r.read(f, info.Size())
			}
			f.Close()
		}
		if r.over {
			out.Ended = true
			delete(c.follow, id)
		}
		if out.Text != "" || out.Ended {
			r.more(out)
		}
	}
}

// readOutput returns a part of the output of a command.
func (c *Source) readOutput(text string) (string, string, error) {
	parts := strings.SplitN(text, "/", 3)
	if len(parts) != 3 {
		return "", "", agentview.ErrNotFound
	}
	at, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || at < 0 {
		return "", "", agentview.ErrNotFound
	}
	id := parts[2]
	c.mu.Lock()
	path := ""
	if t := c.tasks[id]; t != nil && t.t.Type == protocol.TaskCommand {
		if path = t.path; path == "" {
			path = filepath.Join(c.outputs(), id+".output")
		}
	} else if call := c.calls[id]; call != nil {
		path = call.file
	}
	c.mu.Unlock()
	f, err := os.Open(path)
	if path == "" || err != nil {
		return "", "", agentview.ErrNotFound
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", "", err
	}
	r := &reader{at: at}
	part := r.read(f, min(info.Size(), at+agentview.MaxRead))
	next := ""
	if r.at < info.Size() && part != "" {
		next = "f/" + strconv.FormatInt(r.at, 10) + "/" + id
	}
	return agentview.Clean(part), next, nil
}

// outputs returns the directory of the output files of this conversation. The
// caller holds c.mu.
func (c *Source) outputs() string {
	if c.dir != "" || c.conv == "" {
		return c.dir
	}
	base := os.Getenv("CLAUDE_CODE_TMPDIR")
	if base == "" {
		if base = os.TempDir(); runtime.GOOS == "darwin" {
			base = "/tmp"
		}
	}
	name := "claude"
	if runtime.GOOS != "windows" {
		name += "-" + strconv.Itoa(os.Getuid())
	}
	base = filepath.Join(base, name)
	projects, _ := os.ReadDir(base)
	for _, project := range projects {
		dir := filepath.Join(base, project.Name(), c.conv, "tasks")
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			c.dir = dir
			break
		}
	}
	return c.dir
}

// outputOf finds the file that a command writes into: the only one that was
// made when it began, when it is the only command that did. The caller holds
// c.mu.
func (c *Source) outputOf(now *call) string {
	if now == nil || now.file != "" || now.ask != "" {
		if now != nil {
			return now.file
		}
		return ""
	}
	dir := c.outputs()
	if dir == "" {
		return ""
	}
	fits := func(call *call, made time.Time) bool {
		return made.After(call.at.Add(-madeBefore)) && made.Before(call.at.Add(madeWithin))
	}
	entries, _ := os.ReadDir(dir)
	found := ""
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".output")
		if !ok || c.tasks[id] != nil {
			continue
		}
		path := filepath.Join(dir, e.Name())
		info, err := e.Info()
		if err != nil || !fits(now, madeAt(path, info)) || c.taken(path) {
			continue
		}
		if found != "" {
			return ""
		}
		found = path
	}
	if found == "" {
		return ""
	}
	info, err := os.Stat(found)
	if err != nil {
		return ""
	}
	made := madeAt(found, info)
	for _, other := range c.calls {
		if other != now && isShell(other.name) && !other.over && other.file == "" && fits(other, made) {
			return ""
		}
	}
	now.file = found
	return found
}

func (c *Source) taken(path string) bool {
	for _, other := range c.calls {
		if other.file == path {
			return true
		}
	}
	return false
}
