package files

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

func TestOnlyOneSaveOfTheSameVersionWins(t *testing.T) {
	path := filepath.Join(t.TempDir(), "same document.txt")
	original, err := Write(protocol.FsWriteParams{Path: path, Data: []byte("original")})
	if err != nil {
		t.Fatal(err)
	}
	const writers = 12
	start := make(chan struct{})
	results := make(chan *protocol.Error, writers)
	for i := 0; i < writers; i++ {
		go func() {
			<-start
			_, err := Write(protocol.FsWriteParams{Path: path, Expect: &original.Version, Data: bytes.Repeat([]byte{byte('a' + i)}, 1024)})
			results <- err
		}()
	}
	close(start)
	won := 0
	for range writers {
		if err := <-results; err == nil {
			won++
		} else if err.Code != protocol.ErrConflict {
			t.Fatal(err)
		}
	}
	if won != 1 {
		t.Fatalf("%d writers accepted one original version", won)
	}
	body, readErr := os.ReadFile(path)
	if readErr != nil || len(body) != 1024 || !bytes.Equal(body, bytes.Repeat(body[:1], len(body))) {
		t.Fatal("saved text was incomplete or interleaved")
	}
	next, err := Write(protocol.FsWriteParams{Path: path, Data: []byte("short")})
	if err != nil || next.Size != 5 {
		t.Fatalf("replace with shorter text: %+v, %v", next, err)
	}
	if removeErr := os.Remove(path); removeErr != nil {
		t.Fatal(removeErr)
	}
	if _, err := Write(protocol.FsWriteParams{Path: path, Expect: &next.Version, Data: []byte("stale")}); err == nil || err.Code != protocol.ErrNotFound {
		t.Fatal("recreated deleted file")
	}
}
