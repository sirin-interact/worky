package server

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

func TestEditorUploadIsIsolated(t *testing.T) {
	d := startDaemon(t)
	c, other := connect(t, d), connect(t, d)
	name := filepath.Join(d.workDir, "detail.txt")
	write := func(text string) string {
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		var st protocol.FsStatResult
		c.mustCall(protocol.MethodFsStat, protocol.FsPathParams{Path: name}, &st)
		return st.Version
	}
	check := func(content []byte) {
		got, err := os.ReadFile(name)
		if err != nil || !bytes.Equal(got, content) {
			t.Fatalf("unexpected file contents, %d bytes: %v", len(got), err)
		}
	}
	v := write("original")
	first := bytes.Repeat([]byte("X"), protocol.MaxFileChunk)
	p := protocol.FsSaveParams{Path: name, Upload: "a", Size: len(first) + 1, Data: first, Expect: &v}
	var result protocol.FsWriteResult
	c.mustCall(protocol.MethodFsSave, p, &result)
	if result.Version != "" {
		t.Fatal("first piece wrote the file")
	}
	check([]byte("original"))
	p.Offset, p.Data = len(first), []byte("Y")
	wantError(t, "another client completing an upload", other.call(protocol.MethodFsSave, p, nil), protocol.ErrConflict)
	v2 := write("changed externally")
	wantError(t, "conflicting edit", c.call(protocol.MethodFsSave, p, nil), protocol.ErrConflict)
	check([]byte("changed externally"))
	p.Offset, p.Data, p.Expect = 0, first, &v2
	c.mustCall(protocol.MethodFsSave, p, &result)
	p.Offset, p.Data = len(first), []byte("Y")
	c.mustCall(protocol.MethodFsSave, p, &result)
	if result.Version == "" || result.Size != int64(p.Size) {
		t.Fatal(result)
	}
	check(append(first, 'Y'))
}
