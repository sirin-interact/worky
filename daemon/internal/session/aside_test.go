package session

import (
	"slices"
	"testing"
)

func TestAsideArguments(t *testing.T) {
	const id = "0aaa041c-3e0e-411a-84df-7d8d747d5318"
	end := []string{"--fork-session", "--no-session-persistence"}
	for _, test := range []struct {
		args  []string
		model string
		want  []string
	}{
		{nil, "", []string{"--settings", `{"disableAllHooks":true,"remoteControlAtStartup":false}`, "--resume", id}},
		{
			[]string{"--ide", "--model", "opus", "--mcp-config", "a.json", "--remote-control=phone", "--rc", "do this"}, "claude-sonnet-5-6",
			[]string{"--settings", `{"disableAllHooks":true,"remoteControlAtStartup":false}`, "--resume", id, "--model", "opus", "--mcp-config", "a.json"},
		},
		{
			[]string{"--continue", "--settings", `{"model":"opus","disableAllHooks":false}`}, "",
			[]string{"--settings", `{"disableAllHooks":true,"model":"opus","remoteControlAtStartup":false}`, "--resume", id},
		},
	} {
		want := slices.Concat(test.want, end)
		if test.model != "" {
			want = append(want, "--model", test.model)
		}
		if got, err := asideArguments(test.args, id, test.model); err != nil || !slices.Equal(got, want) {
			t.Errorf("%q: %q, %v, not %q", test.args, got, err, want)
		}
	}
	if got, err := asideArguments([]string{"--settings", "mine.json"}, id, ""); err == nil {
		t.Errorf("with settings that are left out: %q", got)
	}
}
