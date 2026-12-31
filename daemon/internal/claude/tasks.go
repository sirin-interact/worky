package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// task is a subagent or a command in the background.
type task struct {
	kind  string
	t     protocol.AgentTask
	path  string // the output of a command
	fresh bool   // tokens are to be looked up
}

func (t *task) runs() bool { return going(t.t.State) }

// agentsRun reports whether a subagent does. The caller holds c.mu, as for all
// here.
func (c *Source) agentsRun() bool {
	for _, t := range c.tasks {
		if t.t.Type == protocol.TaskAgent && t.runs() {
			return true
		}
	}
	return false
}

func (c *Source) tell(t *task) { c.a.Task(t.kind, t.t) }

// agentStarts hears that a subagent was started, or goes on after it had ended.
func (c *Source) agentStarts(e event) {
	if e.Agent == "" || e.Kind == "" {
		return
	}
	t := c.tasks[e.Agent]
	if t == nil {
		if len(c.tasks) >= 1000 {
			return
		}
		t = &task{kind: e.Kind, t: protocol.AgentTask{ID: e.Agent, Type: protocol.TaskAgent, Title: e.Kind}}
		c.tasks[e.Agent] = t
	}
	t.t.State, t.t.StartedAt, t.t.EndedAt = protocol.AgentRunning, agentview.Now(), ""
	c.tell(t)
	c.aboutAgent(e.Agent, 0)
}

// about is the file that Claude keeps beside the conversation of a subagent.
type about struct {
	Kind        string `json:"agentType"`
	Description string `json:"description"`
	ToolUse     string `json:"toolUseId"`
	Finished    bool   `json:"finished"`
	Stopped     bool   `json:"stoppedByUser"`
}

func (c *Source) readAbout(id string) (a about, ok bool) {
	path := c.path(id)
	if path == "" {
		return a, false
	}
	data, err := os.ReadFile(strings.TrimSuffix(path, ".jsonl") + ".meta.json")
	return a, err == nil && json.Unmarshal(data, &a) == nil
}

// aboutAgent finds out what a subagent is for. The file is there a moment after
// the hook.
func (c *Source) aboutAgent(id string, try int) {
	t := c.tasks[id]
	if t == nil || t.t.StepID != "" {
		return
	}
	a, ok := c.readAbout(id)
	if !ok {
		if try < 6 {
			c.later(time.Duration(try+1)*100*time.Millisecond, func() {
				c.mu.Lock()
				defer c.mu.Unlock()
				c.aboutAgent(id, try+1)
			})
		}
		return
	}
	t.t.StepID = a.ToolUse
	t.t.Title = agentview.Line(first(a.Description, t.t.Title))
	if now := c.calls[a.ToolUse]; now != nil {
		t.t.Input = noRef(now.in.Prompt, agentview.MaxInOut, "")
	}
	c.tell(t)
}

// agentKnown hears from the call that started a subagent which one it is.
func (c *Source) agentKnown(id string, now *call, runs bool) {
	t := c.tasks[id]
	if t == nil {
		t = &task{kind: first(now.in.Kind, "agent"), t: protocol.AgentTask{
			ID: id, Type: protocol.TaskAgent, State: protocol.AgentRunning, StartedAt: agentview.Now(),
		}}
		c.tasks[id] = t
	}
	t.t.StepID = now.id
	t.t.Title = agentview.Line(first(now.in.Description, t.t.Title))
	t.t.Input = noRef(now.in.Prompt, agentview.MaxInOut, "")
	if !runs {
		t.t.State = protocol.AgentDone
	}
	c.tell(t)
}

// agentUses counts a tool that a subagent uses.
func (c *Source) agentUses(id string) {
	if t := c.tasks[id]; t != nil {
		t.t.Tools++
		t.fresh = true
		if !t.runs() {
			t.t.State, t.t.EndedAt = protocol.AgentRunning, ""
		}
		c.tell(t)
	}
}

func (c *Source) agentTokens(id string, tokens int64) {
	if t := c.tasks[id]; t != nil && t.t.Tokens != tokens {
		t.t.Tokens = tokens
		c.tell(t)
	}
}

// agentStops hears that a subagent has finished. Claude also has some of its
// own, which are of no kind and were not told of.
func (c *Source) agentStops(e event) {
	t := c.tasks[e.Agent]
	if t == nil || e.Kind == "" {
		return
	}
	t.fresh = true
	c.taskEnds(t, protocol.AgentDone, nil)
}

func (c *Source) taskEnds(t *task, state protocol.AgentState, code *int) {
	if t.t.Type == protocol.TaskAgent {
		c.moved(t.t.ID)
		for id, now := range c.calls {
			if now.agent == t.t.ID {
				c.drop(id)
			}
		}
	}
	if r := c.follow[t.t.ID]; r != nil {
		r.over = true
	}
	t.t.State, t.t.EndedAt, t.t.ExitCode = state, agentview.Now(), code
	c.tell(t)
	c.forget()
}

// forget drops tasks that ended long ago.
func (c *Source) forget() {
	const most = 100
	for len(c.tasks) > most {
		oldest := ""
		for id, t := range c.tasks {
			if !t.runs() && (oldest == "" || t.t.EndedAt < c.tasks[oldest].t.EndedAt) {
				oldest = id
			}
		}
		if oldest == "" {
			return
		}
		delete(c.tasks, oldest)
	}
}

// commandRuns hears that a command goes on in the background.
func (c *Source) commandRuns(id string, now *call, input, response json.RawMessage) {
	if c.tasks[id] != nil {
		return
	}
	in := decode(input)
	var out struct {
		Path string `json:"backgroundOutputPath"`
	}
	_ = json.Unmarshal(response, &out)
	if out.Path != "" && filepath.IsAbs(out.Path) && filepath.Base(out.Path) == id+".output" {
		c.dir = filepath.Dir(out.Path)
	}
	c.tasks[id] = &task{path: out.Path, t: protocol.AgentTask{
		ID: id, Type: protocol.TaskCommand, Title: agentview.Line(in.Command), Input: noRef(in.Command, agentview.MaxInOut, ""),
		State: protocol.AgentRunning, StartedAt: now.at.UTC().Format(time.RFC3339Nano), StepID: now.id,
	}}
	c.tell(c.tasks[id])
}

// note hears what Claude is told of a task.
func (c *Source) note(n *taskNote) {
	t := c.tasks[n.id]
	if t == nil || !t.runs() || n.state() == protocol.AgentRunning {
		return
	}
	c.taskEnds(t, n.state(), codeIn(n.summary))
}

// runs hears what goes on when a turn is over. What is not in there has ended
// without a word, as something that the user has stopped does.
func (c *Source) runs(now []background) {
	there := make(map[string]bool)
	for _, b := range now {
		there[b.ID] = true
		if c.tasks[b.ID] == nil && b.ID != "" && len(c.tasks) < 1000 {
			t := &task{kind: b.Agent, t: protocol.AgentTask{ID: b.ID, Type: protocol.TaskOther, Title: agentview.Line(b.Description), State: protocol.AgentRunning}}
			switch b.Type {
			case "subagent":
				t.t.Type = protocol.TaskAgent
			case "shell", "monitor":
				t.t.Type, t.t.Title = protocol.TaskCommand, agentview.Line(first(b.Command, b.Description))
			}
			c.tasks[b.ID] = t
			c.tell(t)
		}
	}
	for id, t := range c.tasks {
		if t.runs() && !there[id] {
			c.taskEnds(t, protocol.AgentStopped, nil)
		}
	}
}

// checkAgents looks whether subagents have ended without a word, and how much
// they have used. The caller does not hold c.mu.
func (c *Source) checkAgents() {
	for _, id := range c.freshAgents() {
		f, err := c.open(id)
		if err != nil {
			continue
		}
		if end, err := ends(f); err == nil {
			if l := lastOf(f, end); l.usage != nil {
				c.mu.Lock()
				c.agentTokens(id, l.usage.total())
				c.mu.Unlock()
			}
		}
		f.Close()
	}
}

// freshAgents returns the subagents that have done something since the last time,
// and ends those that the user has stopped.
func (c *Source) freshAgents() (look []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	viewed := c.tails[""] != nil
	for id, t := range c.tasks {
		if t.t.Type != protocol.TaskAgent {
			continue
		}
		if t.runs() {
			if a, ok := c.readAbout(id); ok && a.Stopped {
				c.taskEnds(t, protocol.AgentStopped, nil)
			}
		}
		if t.fresh && viewed && c.tails[id] == nil {
			t.fresh = false
			look = append(look, id)
		}
	}
	return look
}
