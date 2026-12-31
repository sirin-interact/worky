package codex_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/showtest"
)

func TestPictures(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil))
	path := filepath.Join(t.TempDir(), "a.png")
	mine := showtest.Picture(20, 10)
	if err := os.WriteFile(path, mine, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, perr := c.a.Send(context.Background(), protocol.AgentSendParams{ID: agentview.NewID("m_"), Text: "show", Files: []string{path}}); perr != nil {
		t.Fatal(perr)
	}
	c.says("Here is **what came of it**, for $5 to $10.")
	c.idle()
	same := func(what string, list []protocol.AgentPicture, want []byte) string {
		t.Helper()
		if len(list) != 1 || list[0].Type != "image/png" {
			t.Fatalf("%s: %+v", what, list)
		}
		got, perr := c.a.Picture(context.Background(), list[0].Ref)
		if perr != nil {
			t.Fatalf("%s: %v", what, perr)
		}
		if data, err := os.ReadFile(got.Path); err != nil || !bytes.Equal(data, want) {
			t.Errorf("%s has %d bytes, %v, want %d", what, len(data), err, len(want))
		}
		return got.Path
	}
	tool := func(name string) []protocol.AgentPicture {
		t.Helper()
		step, ok := c.find(func(s protocol.AgentStep) bool { return s.Tool != nil && s.Tool.Name == name })
		if !ok {
			t.Fatalf("there is no %s", name)
		}
		return step.Tool.Pictures
	}
	prompt, _ := c.find(func(s protocol.AgentStep) bool { return s.Kind == protocol.StepPrompt })
	if at := same("the prompt", prompt.Pictures, mine); at != path {
		t.Errorf("a file is copied to %s", at)
	}
	same("what was looked at", tool("View image"), showtest.Picture(640, 360))
	page := tool("browser")
	made := same("the screenshot", page, showtest.Picture(300, 500))
	if filepath.Dir(made) != c.a.Files() {
		t.Errorf("the screenshot is in %s, which stays when the session is gone", made)
	}
	same("what was made", tool("Image"), showtest.Picture(300, 500))
	for _, wrong := range []string{"", "x", page[0].Ref + "1", "i|x|y|z|p#|0"} {
		if got, perr := c.a.Picture(context.Background(), wrong); perr == nil {
			t.Errorf("%q gives %+v", wrong, got)
		}
	}
}
