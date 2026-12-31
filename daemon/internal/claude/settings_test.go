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
	c.isIn(mode)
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

// A change that takes too long ends where it began, and not in a mode on the way.
func TestModeGoesBack(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(map[string]string{claudetest.EnvSlow: "bypassPermissions"}, "--dangerously-skip-permissions"))
	c.modes(ask, edits, plan, auto, all)
	c.setMode(plan)
	if perr := c.a.SetMode(context.Background(), ask); perr == nil {
		t.Fatal("it was not slow")
	}
	c.send("hello") // which has Claude tell its mode
	c.idle()
	c.isIn(plan)

	// Nor does it end on the way when who asked for it is gone.
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(30*time.Millisecond, cancel)
	if perr := c.a.SetMode(ctx, edits); perr != nil {
		t.Fatal(perr)
	}
	c.isIn(edits)
}

// Shift+Tab leads out of this mode and not into it.
func TestModeWithoutAsking(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil, "--permission-mode", "dontAsk"))
	// Claude has not said yet which mode it is in.
	if perr := c.a.SetMode(context.Background(), auto); perr == nil {
		t.Fatal("there is an auto mode")
	}
	c.send("hello")
	c.idle()
	c.isIn(protocol.ModeDeny)
	c.modes(ask, edits, plan)
	c.setMode(plan)
	c.modes(ask, edits, plan, auto)
}

func (c *client) isIn(mode protocol.AgentMode) {
	c.t.Helper()
	c.wait("the mode is "+string(mode), func(st *protocol.AgentStatus, _ []protocol.AgentStep, _ []protocol.AgentTask) bool {
		return st.Mode != nil && *st.Mode == mode
	})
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

// A version that the list does not have is taken by its name, and one that is not
// there changes nothing.
func TestModelVersion(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil))
	c.send("hello")
	c.idle()
	set := func(name string) *protocol.Error { return c.a.SetModel(context.Background(), name, "") }
	if perr := set("claude-sonnet-5-6"); perr != nil {
		t.Fatal(perr)
	}
	c.model("claude-sonnet-5-6", "high")
	if _, err := os.Stat(filepath.Join(d.home, claudetest.ModelFile)); err == nil {
		t.Error("one from the list is the default now")
	}
	if perr := set("claude-opus-5-5"); perr != nil {
		t.Fatal(perr)
	}
	c.model("claude-opus-5-5", "")
	if perr := set("claude-opus-3-9"); perr == nil || perr.Code != protocol.ErrNotFound {
		t.Errorf("a version that is not there: %v", perr)
	}
	c.model("claude-opus-5-5", "")
	c.send("again")
	c.says("text done You said:|again")
	c.model("claude-opus-5-5", "high")
	if perr := set("claude-opus-5-6"); perr != nil {
		t.Fatal(perr)
	}
	c.model("claude-opus-5-6", "high")
}

// A question that Claude has about it is its user's to answer.
// A mode that one model has not can be there with another one.
func TestModelHasModes(t *testing.T) {
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	c.send("hello")
	c.idle()
	if perr := c.a.SetMode(context.Background(), auto); perr == nil {
		t.Fatal("there is an auto mode")
	}
	c.modes(ask, edits, plan)
	if perr := c.a.SetModel(context.Background(), "sonnet", ""); perr != nil {
		t.Fatal(perr)
	}
	c.modes(ask, edits, plan, auto)
	// Another start would be without this model, also after the next message.
	c.send("hello")
	c.idle()
	c.v.Close()
	d.awake(s, "its model was changed")
}

// A list without the key for one session is closed again.
func TestModelForAllOnly(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(map[string]string{claudetest.EnvPlain: "1"}))
	c.send("hello")
	c.idle()
	if perr := c.a.SetModel(context.Background(), "sonnet", ""); perr == nil {
		t.Fatal("the model was changed")
	}
	c.model("claude-opus-5-6", "high")
	c.send("again")
	c.says("text done You said:|again")
}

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
