package claudetest

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// ModelFile gets, in Claude's directory, the model that was made the default of
// the sessions to come.
const ModelFile = "default-model"

var (
	modeHints = map[string]string{
		"default": "⏸ manual mode on", "acceptEdits": "⏵⏵ accept edits on (shift+tab to cycle)", "plan": "⏸ plan mode on (shift+tab to cycle)",
		"auto": "⏵⏵ auto mode on (shift+tab to cycle)", "bypassPermissions": "⏵⏵ bypass permissions on (shift+tab to cycle)",
		"dontAsk": "⏵⏵ don't ask on (shift+tab to cycle)",
	}
	modelIDs    = []string{"claude-opus-5-6", "claude-fable-5-2", "claude-sonnet-5-6", "claude-haiku-5-5", "claude-opus-5-5"}
	effortNames = []string{"low", "medium", "high", "xhigh", "max"}
)

// listed is how many of the models the list has. The others are there by name.
const listed = 4

// slowDraw is longer than the daemon waits before it goes back.
const slowDraw = 2400 * time.Millisecond

// models is the list that /model opens. The first row is what is used by itself.
type models struct {
	is, at, effort int
	chosen         chan byte
}

func (l *models) lines() []string {
	out := []string{"  Select model", "  Your pick is the default for new sessions. For other models, use --model.", ""}
	for i, row := range [][2]string{
		{"Default (recommended)", "Use the default model (currently Opus 5.6) · $4/$20 per Mtok"},
		{"Fable", "Fable 5.2 · For your toughest challenges"},
		{"Sonnet", "Sonnet 5.6 · Most efficient for simpler tasks"},
		{"Haiku", "Haiku 5.5 · Fastest for quick answers"},
	} {
		mark, name := "  ", row[0]
		if i == l.at {
			mark = "❯ "
		}
		if i == l.is {
			name += " ✔"
		}
		out = append(out, fmt.Sprintf("  %s%d. %-23s  %s", mark, i+1, name, row[1]))
	}
	name := effortNames[l.effort]
	hint := "  ↑/↓ to navigate · s to use this session only · enter to save · esc to cancel"
	if os.Getenv(EnvPlain) != "" {
		hint = "  ↑/↓ to navigate · enter to save · esc to cancel"
	}
	return append(out, "", "  ● "+strings.ToUpper(name[:1])+name[1:]+" effort ←/→ to adjust", "", hint)
}

func (l *models) move(key string) {
	switch key {
	case "\x1b[A":
		l.at = max(0, l.at-1)
	case "\x1b[B":
		l.at = min(listed-1, l.at+1)
	case "\x1b[C":
		l.effort = min(len(effortNames)-1, l.effort+1)
	case "\x1b[D":
		l.effort = max(0, l.effort-1)
	}
}

// takeModel changes to a model by its name, which opens no list and makes it the
// default.
func (s *standin) takeModel(name string, told func(string)) {
	s.say("❯ /model " + name)
	s.draw()
	time.Sleep(700 * time.Millisecond) // it asks its provider
	i := slices.IndexFunc(modelIDs, func(id string) bool { return strings.Contains(id, name) })
	if i < 0 {
		s.say("  ⎿  Model '" + name + "' not found")
		told("Model '" + name + "' not found")
		return
	}
	s.mu.Lock()
	s.model = i
	s.mu.Unlock()
	_ = os.WriteFile(filepath.Join(s.home, ModelFile), []byte(modelIDs[i]), 0o600)
	s.say("  ⎿  Set model to " + modelIDs[i])
	told("Set model to " + modelIDs[i])
}

// chooseModel opens the list and takes what is chosen in it.
func (s *standin) chooseModel(told func(string)) {
	s.mu.Lock()
	l := &models{is: s.model, at: s.model, effort: s.effort, chosen: make(chan byte, 1)}
	if l.at >= listed {
		l.at = 0
	}
	s.list = l
	s.mu.Unlock()
	s.draw()
	key := <-l.chosen
	asks := key != '\x1b' && l.at != l.is && os.Getenv(EnvCached) != ""
	s.mu.Lock()
	s.list = nil
	s.mu.Unlock()
	if asks {
		d := &dialog{title: "Switch model?", options: []string{"Yes, switch", "No, go back"}, esc: 1, menu: true, chosen: make(chan int, 1)}
		s.open(d)
		if <-d.chosen != 0 {
			key = '\x1b'
		}
		s.shut(d)
	}
	if key != '\x1b' {
		s.mu.Lock()
		s.model, s.effort = l.at, l.effort
		s.mu.Unlock()
		if key == '\r' {
			_ = os.WriteFile(filepath.Join(s.home, ModelFile), []byte(modelIDs[l.at]), 0o600)
		}
		told("Set model to " + modelIDs[l.at] + " with " + effortNames[l.effort] + " effort")
	}
	s.draw()
}
