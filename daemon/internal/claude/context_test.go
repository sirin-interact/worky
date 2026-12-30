package claude_test

import (
	"context"
	"testing"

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
}

func TestContextOfNothing(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil))
	if _, perr := c.a.Context(context.Background()); perr == nil || perr.Code != protocol.ErrUnavailable {
		t.Errorf("without a conversation: %v", perr)
	}
}
