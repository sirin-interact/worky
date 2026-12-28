package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClaudeBridge(t *testing.T) {
	home := t.TempDir()
	var output strings.Builder
	save := func(input string) error {
		return importUsage([]string{"claude"}, home, strings.NewReader(input), &output)
	}
	if err := save(`{"private":"sensitive","rate_limits":{"five_hour":{"used_percentage":0},"seven_day":{"used_percentage":33,"resets_at":2100000000}}}`); err != nil {
		t.Fatal(err)
	}
	read := func() string {
		data, err := os.ReadFile(filepath.Join(home, ".worky", "usage", "claude.json"))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	before := read()
	if strings.Contains(before, "sensitive") || !strings.Contains(before, "2100000000") || !strings.Contains(output.String(), "5h 0%") {
		t.Fatal("unexpected status line or snapshot")
	}
	if save(`{"rate_limits":{"five_hour":{"used_percentage":101}}}`) == nil || read() != before {
		t.Fatal("invalid payload replaced valid snapshot")
	}
	if save(`{"model":{}}`) != nil || strings.Contains(read(), "five_hour") {
		t.Fatal("kept stale usage")
	}
}
