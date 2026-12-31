package claude_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/showtest"
)

func TestPictures(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil))
	dir := c.a.Files()
	first, second := showtest.Picture(20, 10), showtest.Picture(10, 30)
	paths := []string{filepath.Join(dir, "a.png"), filepath.Join(dir, "b.png")}
	for i, data := range [][]byte{first, second} {
		if err := os.WriteFile(paths[i], data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	file := func(p protocol.AgentPicture) string {
		t.Helper()
		got, perr := c.a.Picture(context.Background(), p.Ref)
		if perr != nil {
			t.Fatal(perr)
		}
		return got.Path
	}
	same := func(what string, p protocol.AgentPicture, want []byte) {
		t.Helper()
		path := file(p)
		if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, want) || p.Type != "image/png" || filepath.Ext(path) != ".png" {
			t.Errorf("%s: %s of the type %q has %d bytes, %v, want %d", what, path, p.Type, len(data), err, len(want))
		}
		if filepath.Dir(path) != dir {
			t.Errorf("%s is in %s, which stays when the session is gone", what, path)
		}
	}

	// The ones that the user has sent. They stay when the files do not.
	if _, perr := c.trySend(protocol.AgentSendParams{Text: "show", Files: paths}); perr != nil {
		t.Fatal(perr)
	}
	c.wait("the prompt is there", func(_ *protocol.AgentStatus, steps []protocol.AgentStep, _ []protocol.AgentTask) bool {
		return len(steps) > 0 && len(steps[0].Pictures) == 2
	})
	for _, path := range paths {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	_, steps, _ := c.now()
	if steps[0].Images != 2 {
		t.Errorf("there are %d pictures", steps[0].Images)
	}
	same("the first", steps[0].Pictures[0], first)
	same("the second", steps[0].Pictures[1], second)
	if a, b := file(steps[0].Pictures[0]), file(steps[0].Pictures[0]); a != b {
		t.Errorf("the same picture is in %s and %s", a, b)
	}
	c.idle()

	// The ones that a tool has given to Claude.
	c.send("show")
	c.wait("Claude tells of the files", func(_ *protocol.AgentStatus, steps []protocol.AgentStep, _ []protocol.AgentTask) bool {
		last := steps[len(steps)-1]
		return last.Kind == protocol.StepText && last.Text.Text == strings.TrimSpace(showtest.Text)
	})
	c.idle()
	tools := func(steps []protocol.AgentStep) (read, page *protocol.AgentTool) {
		for _, s := range steps {
			if s.Tool != nil && s.Tool.Name == "Read" {
				read = s.Tool
			} else if s.Tool != nil && s.Tool.Name == "browser" {
				page = s.Tool
			}
		}
		if read == nil || page == nil || len(read.Pictures) != 1 || len(page.Pictures) != 1 {
			t.Fatalf("the tools are %+v and %+v", read, page)
		}
		return read, page
	}
	_, steps, _ = c.now()
	read, page := tools(steps)
	same("what was read", read.Pictures[0], showtest.Picture(640, 360))
	same("the screenshot", page.Pictures[0], showtest.Picture(300, 500))
	if page.Output == nil || page.Output.Text != "The page\n[image]" {
		t.Errorf("the output is %+v", page.Output)
	}
	// When the conversation is read again they are at the same places.
	c.again()
	_, steps, _ = c.now()
	again, _ := tools(steps)
	if again.Pictures[0] != read.Pictures[0] {
		t.Errorf("read again it is %+v, and was %+v", again.Pictures[0], read.Pictures[0])
	}

	// No other ref gives one, nor does one of a picture give a text.
	ref := read.Pictures[0].Ref
	for _, wrong := range []string{"", "x", strings.Replace(ref, "/image", "/text", 1), strings.Replace(ref, "/1/image", "/9/image", 1), strings.Replace(ref, "c//", "c/../../x/", 1), "f/0/x"} {
		if got, perr := c.a.Picture(context.Background(), wrong); perr == nil || perr.Code != protocol.ErrNotFound {
			t.Errorf("%q gives %+v, %v", wrong, got, perr)
		}
	}
	if got, perr := c.a.Read(context.Background(), ref); perr == nil {
		t.Errorf("a picture was read as a text: %.40q", got.Text)
	}
}
