package session

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/termlog"
)

func TestDirectQuestionLifetime(t *testing.T) {
	m := NewManager(termlog.Options{})
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	s := &Session{mgr: m, run: &process{ctx: ctx, direct: true}, spec: spec{key: "grant"}, info: protocol.Session{ID: "s", Status: "running"}}
	m.sessions["s"] = s
	m.order = []*Session{s}
	if _, err := m.Question(ctx, "other", "ask-async", "text"); err == nil {
		t.Fatal("other grant")
	}
	id, err := m.Question(ctx, "grant", "ask-async", "저장 형식은?")
	if err != nil || s.Info().Question == nil || s.Info().Question.Waiting {
		t.Fatal("did not continue", err)
	}
	if _, err := m.Question(ctx, "grant", "ask-async", "text"); err == nil {
		t.Fatal("replaced open question")
	}
	if got, err := m.Question(ctx, "grant", "check", id); got != "" || err != nil {
		t.Fatal(got, err)
	}
	old := s.Info().Question
	answer := protocol.SessionAnswerParams{SessionID: "s", DecisionID: id, Choice: "literal ; & $PATH 한글"}
	if err := m.Answer(answer); err != nil {
		t.Fatal(err)
	}
	if err := m.Answer(answer); err != nil {
		t.Fatal("replay", err)
	}
	if s.Info().Question != nil {
		t.Fatal("answered question visible")
	}
	if got, err := m.Question(ctx, "grant", "wait", id); got != answer.Choice || err != nil {
		t.Fatal(got, err)
	}
	answer.Choice = "different"
	if err := m.Answer(answer); err == nil {
		t.Fatal("accepted conflicting answer")
	}
	next, _ := m.Question(ctx, "grant", "ask-async", "another?")
	if err := m.Answer(answer); err == nil {
		t.Fatal("accepted stale answer")
	}
	long := protocol.SessionAnswerParams{SessionID: "s", DecisionID: next, Choice: strings.Repeat("가", maxAnswer/3+1)}
	if err := m.Answer(long); err == nil || err.Code != protocol.ErrInvalidRequest || !strings.Contains(err.Message, "up to 8192 bytes") {
		t.Fatal("an answer that is too long:", err)
	}
	done := make(chan *protocol.Error, 1)
	go func() { _, err := m.Question(ctx, "grant", "wait", next); done <- err }()
	deadline := time.Now().Add(3 * time.Second)
	for !s.Info().Question.Waiting && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !s.Info().Question.Waiting || old.Waiting {
		t.Fatal("invalid question snapshot")
	}
	stop()
	if err := <-done; err == nil {
		t.Fatal("wait survived process exit")
	}
}

func TestTaskPickerFlags(t *testing.T) {
	for _, argv := range [][]string{{"codex", "-m", "one", "-c", "model_reasoning_effort=high", "-c", "service_tier=fast"}, {"claude", "--effort", "ultracode", "--settings", `{"fastMode":true}`}, {"gemini", "--model", "flash"}, {"agy", "--model", "gemini-helium", "--effort", "xhigh"}} {
		if !taskOptions(argv) {
			t.Fatal(argv)
		}
	}
	for _, argv := range [][]string{{}, {"pwsh"}, {"codex", "-m", "one", "-m", "two"}, {"codex", "-c", "model_reasoning_effort=high", "-c", "model_reasoning_effort=low"}, {"codex", "-m"}, {"codex", "-m", "--flag"}, {"codex", "-c", "other=true"}, {"claude", "--settings", "{}"}, {"gemini", "--model", "a\nb"}, {"claude", "-p", "prompt"}, {"agy", "--effort", "ultra"}, {"agy", "--dangerously-skip-permissions", "true"}, {"agy", "--mode", "auto"}} {
		if taskOptions(argv) {
			t.Fatal(argv)
		}
	}
}

// What asks may be ended before the answer comes. Asking again with the same
// words goes on with the question, or hears the answer that came meanwhile.
func TestDirectQuestionAskedAgain(t *testing.T) {
	m := NewManager(termlog.Options{})
	s := &Session{mgr: m, run: &process{ctx: t.Context(), direct: true}, spec: spec{key: "grant"}, info: protocol.Session{ID: "s", Status: "running"}}
	m.sessions["s"] = s
	m.order = []*Session{s}
	ask := func(ctx context.Context) chan string {
		out := make(chan string, 1)
		go func() {
			v, err := m.Question(ctx, "grant", "ask", "which?")
			if err != nil {
				v = "error: " + err.Message
			}
			out <- v
		}()
		return out
	}
	hear := func(c chan string) string {
		t.Helper()
		select {
		case v := <-c:
			return v
		case <-time.After(10 * time.Second):
			t.Fatal("missing answer")
			return ""
		}
	}
	asked := func() string {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
			if q := s.Info().Question; q != nil && q.Waiting {
				return q.ID
			}
			if time.Now().After(deadline) {
				t.Fatal("no question")
			}
		}
	}

	// Cut off, and asked again while the question stands.
	ctx, cancel := context.WithCancel(t.Context())
	cut := ask(ctx)
	id := asked()
	cancel()
	if got := hear(cut); !strings.HasPrefix(got, "error: ") {
		t.Fatalf("a caller that is gone heard %q", got)
	}
	again := ask(t.Context())
	if asked() != id {
		t.Fatal("asking again made another question")
	}
	if err := m.Answer(protocol.SessionAnswerParams{SessionID: "s", DecisionID: id, Choice: "this one"}); err != nil {
		t.Fatal(err)
	}
	if got := hear(again); got != "this one" {
		t.Fatalf("asked again, heard %q", got)
	}

	// Heard once: the same words are a new question after that.
	ctx, cancel = context.WithCancel(t.Context())
	cut = ask(ctx)
	next := asked()
	if next == id {
		t.Fatal("an answer was heard twice")
	}
	cancel()
	hear(cut)
	// Answered while nobody waits.
	if err := m.Answer(protocol.SessionAnswerParams{SessionID: "s", DecisionID: next, Choice: "that one"}); err != nil {
		t.Fatal(err)
	}
	if got := hear(ask(t.Context())); got != "that one" {
		t.Fatalf("asked after the answer, heard %q", got)
	}
}
