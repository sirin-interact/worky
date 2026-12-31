package claude

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/vt"
)

func TestFindInput(t *testing.T) {
	const cols = 40
	rule := strings.Repeat("─", cols)
	draw := func(cursor string, rows ...string) *vt.Screen {
		s := vt.NewScreen(cols, 14)
		s.Write([]byte("\x1b[?25l\x1b[2J\x1b[H" + strings.Join(rows, "\r\n") + "\x1b[" + cursor + "H\x1b[?25h"))
		return s
	}
	for _, tt := range []struct {
		name   string
		screen *vt.Screen
		ok     bool
		text   string
		start  bool
	}{
		{"empty, with a proposal", draw("3;3", "● Done.", rule, "❯\u00a0\x1b[2mTry \"fix it\"\x1b[22m", rule, "  ⏸ manual mode on"), true, "", true},
		{"with a text", draw("3;8", "", rule, "❯\u00a0hello", rule), true, "hello", false},
		{"with more lines", draw("5;7", "", rule, "❯\u00a0한 줄", "", "  둘째", rule, "  + a.ts"), true, "한 줄\n\n둘째", false},
		{"with a name in the rule", draw("2;3", "── fix "+strings.Repeat("─", cols-7), "❯\u00a0", rule), true, "", true},
		{"for a shell command", draw("2;5", rule, "!\u00a0ls", rule), true, "ls", false},
		{"a question for leave", draw("5;4", rule, " Bash command", " Do you want to proceed?", " ❯ 1. Yes", "   2. No", "", " esc to cancel"), false, "", false},
		{"a menu between rules", draw("3;3", rule, "  Menu", "  ❯ 1. Yes", rule), false, "", false},
		{"a menu that begins at the side", draw("4;3", rule, "Menu", "❯ 1. Yes", "  2. No", rule), false, "", false},
		{"what was said before", draw("6;1", "❯ hello", "", "● Hi.", "", "✻ Working…", ""), false, "", false},
		{"the cursor elsewhere", draw("6;1", rule, "❯\u00a0", rule, "", "", ""), false, "", false},
		{"taller than the terminal", draw("4;7", "  one", "  two", "", "  three", rule, "  ⏸ manual mode on"), true, "one\ntwo\n\nthree", false},
		{"as tall as the terminal", draw("2;7", "❯\u00a0one", "  two", rule), true, "one\ntwo", false},
		{"a tall menu", draw("2;4", "  one", "❯ 1. Yes", "  2. No", rule), false, "", false},
		{"no first line, and no text", draw("2;3", "", "", "", rule), false, "", false},
		{"nothing", draw("1;1"), false, "", false},
	} {
		in, ok := findInput(tt.screen)
		if ok != tt.ok || ok && (in.text != tt.text || in.start != tt.start) {
			t.Errorf("%s: %+v, %v", tt.name, in, ok)
		}
	}
	hidden := draw("2;3", rule, "❯\u00a0", rule)
	hidden.Write([]byte("\x1b[?25l"))
	if _, ok := findInput(hidden); ok {
		t.Error("found although the cursor is hidden")
	}
	if _, ok := findInput(nil); ok {
		t.Error("found on no screen")
	}
}

func TestHolds(t *testing.T) {
	for _, tt := range []struct {
		shown, message string
		want           bool
	}{
		{"hello there", "hello there", true},
		{"hello\nthere", "hello there", true},
		{"the end of it", "a long one, and the end of it", true},
		{"[Pasted text #1 +12 lines] and so on", "x\ny\n and so on", true},
		{"[Image #1] see", "see", true},
		{"ok 👩", "ok 👩‍💻", true},
		{"한글.pdf", "\u1112\u1161\u11ab\u1100\u1173\u11af.pdf", true}, // as a Mac names a file
		{"한글.pdf", "\u1112\u1161\u11ab\u1100\u1161.pdf", false},
		{"", "hello", false},
		{"mine hello", "hello", false},
		{"[Image #1] mine", "hello", false},
	} {
		if got := (input{text: tt.shown, first: '❯'}).holds(tt.message); got != tt.want {
			t.Errorf("%q for %q: %v", tt.shown, tt.message, got)
		}
	}
	tall := input{text: "two\nthree", tall: true}
	if !tall.holds("one\ntwo\nthree") || tall.holds("two\nthree\nfour") || (input{text: "- -", tall: true}).holds("one") || isEmpty(input{tall: true}) {
		t.Error("the end of a message is not told from something else")
	}
	if !(input{text: "ls -l", first: '!'}).holds("!ls -l") {
		t.Error("a shell command is not found")
	}
}

func TestKeys(t *testing.T) {
	text := typable("one\r\ntwo\x1b[201~\x03\r\x18\tthree\u009b")
	if text != "one\ntwo[201~\n    three" {
		t.Errorf("it can be typed as %q", text)
	}
	keys := pastes(text + "\n" + strings.Repeat("가", 1000))
	rest := keys
	for rest != "" {
		inner, ok := strings.CutPrefix(rest, pasteBegin)
		if !ok {
			t.Fatalf("a key outside a paste: %.20q", rest)
		}
		inner, rest, ok = strings.Cut(inner, pasteEnd)
		if !ok || strings.ContainsRune(inner, '\x1b') || len([]rune(inner)) > pasteRunes {
			t.Fatalf("a paste of %d", len(inner))
		}
	}
}

func TestReadFields(t *testing.T) {
	want := map[string]bool{"a": true, "b": true, "big": true, "s": true}
	big := strings.Repeat("x", maxField)
	fields, err := readFields(strings.NewReader(`{ "skip" : {"a":[1,"}"]}, "a": [1, {"x":"]"}] ,"big":"`+big+`","b":-1.5e3,"s":"q\"\\","t":true}  `), want)
	if err != nil || len(fields) != 4 || string(fields["a"]) != `[1, {"x":"]"}]` || fields["big"] != nil || string(fields["b"]) != "-1.5e3" || string(fields["s"]) != `"q\"\\"` {
		t.Errorf("%.300v, %v", fields, err)
	}
	for _, bad := range []string{"", "[]", `{"a"`, `{"a":}`, `{"a":1`, `{a:1}`, `{"a":1 "b":2}`, `{"a":tru}`, `{"a":"x`, `{"a":]}`} {
		if fields, err := readFields(strings.NewReader(bad), want); err == nil {
			t.Errorf("%q gives %v", bad, fields)
		}
	}
	// What is not wanted takes no memory, however large.
	huge := io.MultiReader(strings.NewReader(`{"tool_response":"`), io.LimitReader(zeros{}, 64<<20), strings.NewReader(`","a":1}`))
	if fields, err := readFields(huge, want); err != nil || string(fields["a"]) != "1" {
		t.Errorf("after something huge: %v, %v", fields, err)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = '0'
	}
	return len(p), nil
}

func TestVersions(t *testing.T) {
	for version, want := range map[string]bool{
		"2.1.354 (Claude Code)": true, "2.1.340": true, "2.1.339": false, "2.0.999": false, "2.2.0": true, "3.0.1": true, "": false, "new": false,
	} {
		if got := newEnough(version); got != want {
			t.Errorf("%q: %v", version, got)
		}
	}
	dir := t.TempDir()
	module := filepath.Join(dir, "node_modules", "@anthropic-ai", "claude-code")
	if err := os.MkdirAll(filepath.Join(module, "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(module, "bin", "claude.exe")
	for path, text := range map[string]string{program: "", filepath.Join(dir, "claude.cmd"): "", filepath.Join(module, "package.json"): `{"name":"@anthropic-ai/claude-code","version":"2.1.354"}`} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if !Works(program) || !Works(filepath.Join(dir, "claude.cmd")) || Works(filepath.Join(dir, "nothing")) {
		t.Error("the version is not found beside the program")
	}
}

func TestChoices(t *testing.T) {
	for raw, want := range map[string]protocol.AgentChoice{
		`{"type":"addRules","rules":[{"toolName":"Bash","ruleContent":"npm test"},{"toolName":"Read","ruleContent":"/a/**"},{"toolName":"mcp__x"}],"behavior":"allow","destination":"userSettings"}`: {Decision: "allow", Rule: "npm test, Read(/a/**), mcp__x", Scope: protocol.ScopeUser},
		`{"type":"addDirectories","directories":["/a","/b"],"destination":"session"}`:                                                                                                                {Decision: "allow", Rule: "/a, /b", Scope: protocol.ScopeSession},
		`{"type":"setMode","mode":"acceptEdits","destination":"session"}`:                                                                                                                            {Decision: "allow", Mode: protocol.ModeEdits},
		`{"type":"setMode","mode":"brandNew","destination":"session"}`:                                                                                                                               {},
		`{"type":"addRules","rules":[{"toolName":"Bash"}],"behavior":"deny","destination":"session"}`:                                                                                                {},
		`{"type":"addRules","rules":[{"toolName":"Bash"}],"behavior":"allow","destination":"projectSettings"}`:                                                                                       {},
		`{"type":"removeRules","rules":[{"toolName":"Bash"}],"behavior":"allow","destination":"session"}`:                                                                                            {},
		`{"type":"addRules","rules":[],"behavior":"allow","destination":"session"}`:                                                                                                                  {},
	} {
		var r rule
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			t.Fatal(err)
		}
		got, ok := r.choice()
		if ok != (want != protocol.AgentChoice{}) || ok && got != want {
			t.Errorf("%s: %+v, %v", raw, got, ok)
		}
	}
}

// Going back to an earlier place leaves what came after it in the file.
func TestRewound(t *testing.T) {
	say := func(id, parent, kind, text string) string {
		up := "null"
		if parent != "" {
			up = `"` + parent + `"`
		}
		return fmt.Sprintf(`{"parentUuid":%s,"isSidechain":false,"type":%q,"message":{"id":"m%s","content":[{"type":"text","text":%q}]},"uuid":%q}`, up, kind, id, text, id) + "\n"
	}
	text := say("a", "", "user", "one") + say("b", "a", "assistant", "two") + say("c", "b", "user", "wrong") + say("d", "c", "assistant", "wrong as well") +
		say("e", "b", "user", "better") + say("f", "e", "assistant", "yes")
	p, err := page(t.Context(), strings.NewReader(text), int64(len(text)), "", nil, 50)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range p.Steps {
		got = append(got, s.Text.Text)
	}
	if strings.Join(got, " ") != "one two better yes" || p.Before != "" {
		t.Errorf("the page has %q and goes on at %q", got, p.Before)
	}
}

func TestBack(t *testing.T) {
	long := strings.Repeat("x", 300<<10)
	text := "first\n\n" + long + "\nlast\n"
	b := backFrom(strings.NewReader(text), int64(len(text)))
	for _, want := range []string{"last", long, "", "first"} {
		line, at, err := b.next()
		if err != nil || string(line) != want || !strings.HasPrefix(text[at:], want) {
			t.Fatalf("%.10q at %d, %v, want %.10q", line, at, err, want)
		}
	}
	if _, _, err := b.next(); err != io.EOF {
		t.Errorf("at the start: %v", err)
	}
}

func FuzzRecord(f *testing.F) {
	for _, line := range []string{
		`{"type":"assistant","uuid":"u","timestamp":"2026-01-01T00:00:00Z","message":{"id":"m","content":[{"type":"tool_use","id":"t","name":"Edit","input":{"file_path":"/a","old_string":"x","new_string":"y"}},{"type":"thinking","thinking":""}]},"thinkingDurationMs":5000}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t","is_error":true,"content":"Exit code 1\nno"}]},"toolUseResult":{"structuredPatch":[{"oldStart":1,"lines":["-a","+b"]}]}}`,
		`{"type":"user","message":{"content":"<command-name>/x</command-name><command-args>y</command-args>"}}`,
		`{"type":"attachment","attachment":{"type":"queued_command","prompt":"<task-notification><task-id>a</task-id><status>killed</status></task-notification>"}}`,
		`{"type":"attachment","attachment":{"type":"hook_success","hookName":"PostToolUse:Edit","command":"\"C:\\\\a b\\\\x.exe\" y","stdout":"z","durationMs":3}}`,
		`{"type":"system","subtype":"compact_boundary","compactMetadata":{"preTokens":1}}`,
	} {
		f.Add([]byte(line))
	}
	f.Fuzz(func(t *testing.T, line []byte) {
		r := newRecord(line)
		if r == nil {
			return
		}
		steps := 0
		for _, it := range items(r, where{in: agentview.Folder{"/work"}}) {
			if it.finish != nil {
				it.finish(&protocol.AgentStep{Kind: protocol.StepTool, Tool: describe("Bash", json.RawMessage(`{}`), nil, noRef)})
			}
			if it.step != nil {
				steps++
				if it.step.ID == "" && it.step.Kind != protocol.StepTool || it.step.Kind == "" || it.step.State == "" {
					t.Errorf("a step without what it needs: %+v", it.step)
				}
				if agentview.Weight(*it.step) > 1<<20 && len(line) < 1<<18 {
					t.Errorf("a step of %d for %d bytes", agentview.Weight(*it.step), len(line))
				}
			}
		}
	})
}

func FuzzReadFields(f *testing.F) {
	f.Add([]byte(`{"a":[1,"\"]"],"b":{"c":null},"d":-1}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		fields, err := readFields(strings.NewReader(string(data)), map[string]bool{"a": true, "b": true})
		var all map[string]json.RawMessage
		if json.Unmarshal(data, &all) == nil && all != nil && err != nil && len(data) < 1000 {
			t.Errorf("%q: %v", data, err)
		}
		for name, raw := range fields {
			if raw != nil && !json.Valid(raw) {
				t.Errorf("%s is %q", name, raw)
			}
		}
	})
}
