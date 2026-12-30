package claude_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/claudetest"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

func (c *client) setMode(mode protocol.AgentMode) {
	c.t.Helper()
	if perr := c.a.SetMode(context.Background(), mode); perr != nil {
		c.t.Fatalf("%s: %v", mode, perr)
	}
	c.wait("the mode is "+string(mode), func(st *protocol.AgentStatus, _ []protocol.AgentStep, _ []protocol.AgentTask) bool {
		return st.Mode != nil && *st.Mode == mode
	})
}

func (c *client) modes(want ...protocol.AgentMode) {
	c.t.Helper()
	c.wait("the modes are as they should be", func(st *protocol.AgentStatus, _ []protocol.AgentStep, _ []protocol.AgentTask) bool {
		return slices.Equal(st.Modes, want)
	})
}

const (
	ask, edits, plan, auto, all = protocol.ModeAsk, protocol.ModeEdits, protocol.ModePlan, protocol.ModeAuto, protocol.ModeAll
)

func TestMode(t *testing.T) {
	d := start(t)
	s := d.launch(map[string]string{claudetest.EnvAuto: "1"})
	c := d.open(s)
	c.modes(ask, edits, plan, auto)
	for _, mode := range []protocol.AgentMode{edits, plan, auto, ask, auto, plan, ask, ask} {
		c.setMode(mode)
	}
	if perr := c.a.SetMode(context.Background(), all); perr == nil {
		t.Error("everything can be allowed where its user has not said so")
	}
	// Claude says the same of itself.
	c.setMode(edits)
	c.send("hello")
	c.idle()
	c.wait("the mode stays", func(st *protocol.AgentStatus, _ []protocol.AgentStep, _ []protocol.AgentTask) bool {
		return st.Mode != nil && *st.Mode == edits
	})
	// While it works, too.
	c.send("slow 60")
	c.working()
	c.setMode(plan)
	c.setMode(ask)
	// Not over a question, where the key would answer it.
	c2 := d.open(d.launch(nil))
	c2.send("ask")
	c2.wait("it asks", func(st *protocol.AgentStatus, _ []protocol.AgentStep, _ []protocol.AgentTask) bool {
		return len(st.Asks) > 0
	})
	if perr := c2.a.SetMode(context.Background(), edits); perr == nil || perr.Code != protocol.ErrBusy {
		t.Errorf("the mode over a question: %v", perr)
	}
	c2.wait("it still asks", func(st *protocol.AgentStatus, _ []protocol.AgentStep, _ []protocol.AgentTask) bool {
		return len(st.Asks) > 0
	})
}

func TestModesThereAre(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil, "--dangerously-skip-permissions"))
	c.modes(ask, edits, plan, auto, all)
	c.setMode(plan)
	c.setMode(all)
	// This one has no auto mode, which shows when it is looked for. It is in the
	// same mode as before then.
	if perr := c.a.SetMode(context.Background(), auto); perr == nil {
		t.Error("there is an auto mode")
	}
	c.modes(ask, edits, plan, all)
	if st, _, _ := c.now(); st.Mode == nil || *st.Mode != all {
		t.Errorf("the mode is %v", st.Mode)
	}
}

func (c *client) model(model, effort string) {
	c.t.Helper()
	c.wait("the model is "+model+" with "+effort, func(st *protocol.AgentStatus, _ []protocol.AgentStep, _ []protocol.AgentTask) bool {
		return st.Model == model && st.Effort == effort
	})
}

func TestModel(t *testing.T) {
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	c.send("hello")
	c.idle()
	c.model("claude-opus-5-6", "high")
	for _, to := range []struct{ name, effort, model, is string }{
		{"sonnet", "", "claude-sonnet-5-6", "high"},
		{"haiku", "low", "claude-haiku-5-5", "low"},
		{"claude-haiku-5-5", "max", "claude-haiku-5-5", "max"}, // the effort alone
		{"opus", "medium", "claude-opus-5-6", "medium"},        // which is in the list as the default
	} {
		if perr := c.a.SetModel(context.Background(), to.name, to.effort); perr != nil {
			t.Fatalf("%v: %v", to, perr)
		}
		c.model(to.model, to.is)
	}
	c.send("hello")
	c.idle()
	c.model("claude-opus-5-6", "medium")
	if _, err := os.Stat(filepath.Join(d.home, claudetest.ModelFile)); err == nil {
		t.Error("the sessions to come begin with another model")
	}
	for _, wrong := range [][2]string{{"nonsense", ""}, {"sonnet", "nonsense"}} {
		if perr := c.a.SetModel(context.Background(), wrong[0], wrong[1]); perr == nil {
			t.Errorf("%q is taken", wrong)
		}
	}
	c.model("claude-opus-5-6", "medium")
	c.send("slow 60")
	c.working()
	if perr := c.a.SetModel(context.Background(), "fable", ""); perr != nil {
		t.Fatal(perr)
	}
	c.model("claude-fable-5-2", "medium")

	// With a text of the user's in the input nothing is typed.
	s.Input([]byte("mine"))
	time.Sleep(100 * time.Millisecond)
	if perr := c.a.SetModel(context.Background(), "opus", ""); perr == nil || perr.Code != protocol.ErrConflict {
		t.Errorf("the model beside a draft: %v", perr)
	}
}

// A question that Claude has about it is its user's to answer.
func TestModelAsked(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(map[string]string{claudetest.EnvCached: "1"}))
	c.send("hello")
	c.idle()
	if perr := c.a.SetModel(context.Background(), "sonnet", ""); perr == nil || perr.Code != protocol.ErrBusy {
		t.Errorf("the model with a question: %v", perr)
	}
	c.model("claude-opus-5-6", "high")
}
