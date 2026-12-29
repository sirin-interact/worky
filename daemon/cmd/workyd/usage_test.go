package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestClaudeBridge(t *testing.T) {
	home := t.TempDir()
	var output strings.Builder
	save := func(input string) error {
		return importUsage([]string{"claude"}, home, "", strings.NewReader(input), &output)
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
	// A session that has had no answer yet takes nothing away, and one that
	// had its last answer earlier does not turn the number back.
	if !strings.Contains(read(), `"used_percentage":33`) {
		t.Fatal("a new session erased what another one knows")
	}
	week := func(used, reset string) string {
		if err := save(`{"rate_limits":{"seven_day":{"used_percentage":` + used + `,"resets_at":` + reset + `}}}`); err != nil {
			t.Fatal(err)
		}
		return read()
	}
	if !strings.Contains(week("12", "2100000000"), `"used_percentage":33`) || !strings.Contains(week("40", "2100000000"), `"used_percentage":40`) {
		t.Fatal("the higher number for a window is the later one")
	}
	if !strings.Contains(week("2", "2100600000"), `"used_percentage":2,`) {
		t.Fatal("a new window did not start again")
	}

	// The time is that of the numbers, not of the last look at them.
	old := regexp.MustCompile(`"updatedAt":\d+`).ReplaceAllString(read(), `"updatedAt":1000`)
	path := filepath.Join(home, ".worky", "usage", "claude.json")
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(week("2", "2100600000"), `"updatedAt":1000`+"}") {
		t.Fatalf("old numbers look new: %s", read())
	}
	if strings.Contains(week("3", "2100600000"), `"updatedAt":1000`+"}") {
		t.Fatal("new numbers look old")
	}

	// Each account has limits of its own.
	before = read()
	const id = "a_0123456789abcdef"
	limits := `{"rate_limits":{"seven_day":{"used_percentage":90,"resets_at":2100600000}}}`
	if err := importUsage([]string{"claude"}, home, id, strings.NewReader(limits), &output); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(home, ".worky", "usage", "claude-"+id+".json"))
	if err != nil || !strings.Contains(string(data), `"used_percentage":90`) || read() != before {
		t.Fatalf("the limits of an account: %s, %v", data, err)
	}
	if importUsage([]string{"claude"}, home, "../x", strings.NewReader(limits), &output) == nil {
		t.Fatal("an account can be any path")
	}
}

// A session that has heard nothing since the window before this one knows only
// that window, and it is over.
func TestNewerKeepsTheWindowThatRuns(t *testing.T) {
	used := func(v float64) *float64 { return &v }
	now := time.Now().Unix()
	running := &limit{Used: used(40), Reset: now + 3600}
	if got := newer(running, &limit{Used: used(90), Reset: now - 60}); got != running {
		t.Errorf("a window that is over replaced the one that runs: %+v", got)
	}
	next := &limit{Used: used(1), Reset: now + 7200}
	if got := newer(running, next); got != next {
		t.Errorf("the window after this one was not taken: %+v", got)
	}
	over := &limit{Used: used(90), Reset: now - 60}
	if got := newer(&limit{Used: used(100), Reset: now - 7200}, over); got != over {
		t.Errorf("the later of two windows that are over was not taken: %+v", got)
	}
}
