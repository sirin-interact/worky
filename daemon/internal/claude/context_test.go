package claude_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/sirin-interact/worky/daemon/internal/claudetest"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

func TestContext(t *testing.T) {
	d := start(t)
	s := d.launch(nil, "--ide", "--model", "opus", "say this first")
	c := d.open(s)
	c.send("hello")
	c.idle()
	if perr := c.a.SetModel(context.Background(), "sonnet", ""); perr != nil {
		t.Fatal(perr)
	}
	before, session := d.record(s), s.Info().Conversation
	got, perr := c.a.Context(context.Background())
	if perr != nil {
		t.Fatal(perr)
	}
	if asked := d.asked(); !slices.Equal(asked, []string{"claude-sonnet-5-6"}) {
		t.Errorf("asked with %q", asked)
	}
	sum, kinds := int64(0), map[string]protocol.AgentContextPart{}
	for _, part := range got.Parts {
		sum += part.Tokens
		kinds[part.ID] = part
	}
	if got.Window != 1_000_000 || sum != got.Window || got.Tokens != sum-kinds["free_space"].Tokens-kinds["autocompact_buffer"].Tokens {
		t.Errorf("%d of %d tokens, with parts of %d", got.Tokens, got.Window, sum)
	}
	if kinds["messages"].State != "used" || kinds["free_space"].State != "free" || kinds["autocompact_buffer"].State != "kept" {
		t.Errorf("the parts are %+v", got.Parts)
	}
	if _, ok := kinds["system_tools_deferred"]; ok {
		t.Error("tools count that are not in the context")
	}
	// The tools of a server are one, and the largest comes first.
	if items := kinds["mcp_tools"].Items; len(items) != 2 || items[0] != (protocol.AgentContextItem{Name: "browser", Tokens: 4300}) {
		t.Errorf("the MCP servers are %+v", items)
	}
	if d.record(s) != before || s.Info().Conversation != session {
		t.Error("the conversation has changed")
	}
	// The one in the terminal goes on as before.
	c.send("and again")
	c.idle()
	// Now it is known that this one has a large window, which its name does not say.
	if _, perr := c.a.Context(context.Background()); perr != nil {
		t.Fatal(perr)
	}
	if asked := d.asked(); len(asked) != 2 || asked[1] != "claude-sonnet-5-6[1m]" {
		t.Errorf("asked with %q", asked)
	}
}

// asked returns the models that Claude was asked with what fills the context.
func (d *daemon) asked() []string {
	raw, _ := os.ReadFile(filepath.Join(d.home, claudetest.AskedFile))
	return strings.Fields(string(raw))
}

// Who opens the panel again and again while Claude is slow does not wait longer
// each time.
func TestContextOnce(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(map[string]string{claudetest.EnvContext: "1500ms"}))
	c.send("hello")
	c.idle()
	gone, cancel := context.WithCancel(context.Background())
	left := make(chan *protocol.Error, 1)
	go func() {
		_, perr := c.a.Context(gone)
		left <- perr
	}()
	until(t, "Claude is asked", func() bool { return len(d.asked()) == 1 })
	cancel()
	if perr := <-left; perr == nil {
		t.Error("who has left gets an answer")
	}
	var all sync.WaitGroup
	for range 5 {
		all.Go(func() {
			if got, perr := c.a.Context(context.Background()); perr != nil || got.Tokens == 0 {
				t.Errorf("%d tokens, %v", got.Tokens, perr)
			}
		})
	}
	all.Wait()
	if asked := d.asked(); len(asked) != 1 {
		t.Errorf("asked %d times", len(asked))
	}
}

func TestContextOfNothing(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil))
	if _, perr := c.a.Context(context.Background()); perr == nil || perr.Code != protocol.ErrUnavailable {
		t.Errorf("without a conversation: %v", perr)
	}
	// A second one would take what is sent to the channel of the first.
	c = d.open(d.launch(nil, "--channels", "plugin:chat@official"))
	c.send("hello")
	c.idle()
	if _, perr := c.a.Context(context.Background()); perr == nil || perr.Code != protocol.ErrUnavailable || len(d.asked()) > 0 {
		t.Errorf("with a channel: %v, and %d were asked", perr, len(d.asked()))
	}
}
