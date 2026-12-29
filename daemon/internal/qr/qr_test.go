package qr

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"testing"
)

// text is what the reference codes hold.
func text(n int) string {
	const letters = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	out := []byte("worky://device/")
	for i := len(out); i < n; i++ {
		out = append(out, letters[(i*i*5+i*11+i/7)%64])
	}
	return string(out)
}

// The references were made with another encoder: the one in qrcode-terminal,
// which comes with npm, at level L with the first mask. There is one that fills
// each of the 40 versions.
func TestReferences(t *testing.T) {
	data, err := os.ReadFile("testdata/reference.txt")
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for line := range strings.Lines(string(data)) {
		var length, modules int
		var sum string
		if _, err := fmt.Sscan(line, &length, &modules, &sum); err != nil {
			t.Fatal(err)
		}
		code, err := Encode(text(length))
		if err != nil {
			t.Fatal(err)
		}
		got := sha256.Sum256([]byte(strings.Join(code.Rows(), "\n")))
		if len(code) != modules || hex.EncodeToString(got[:]) != sum {
			t.Errorf("%d bytes: another code, of %d modules and not %d", length, len(code), modules)
		}
		seen++
	}
	if seen < 40 {
		t.Errorf("only %d references", seen)
	}
}

// One of them in full, to see where it differs.
func TestOneInFull(t *testing.T) {
	data, err := os.ReadFile("testdata/version4.txt")
	if err != nil {
		t.Fatal(err)
	}
	holds, want, _ := strings.Cut(strings.TrimSpace(string(data)), "\n")
	code, err := Encode(holds)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(code.Rows(), "\n"); got != want {
		t.Errorf("got\n%s\nand not\n%s", got, want)
	}
}

func TestTooLong(t *testing.T) {
	if _, err := Encode(strings.Repeat("x", 2954)); err == nil {
		t.Error("it fits")
	}
	if code, err := Encode(""); err != nil || len(code) != 21 {
		t.Errorf("nothing: %d modules, %v", len(code), err)
	}
}
