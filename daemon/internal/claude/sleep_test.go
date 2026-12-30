package claude_test

import (
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/session"
)

// doze puts to sleep what can be, once the terminal of a session is quiet.
func (d *daemon) doze(s *session.Session) {
	d.t.Helper()
	until(d.t, "the terminal is quiet", func() bool { return s.Info().Activity == protocol.ActivityIdle })
	d.sessions.DozeOff(time.Nanosecond)
}

func (d *daemon) awake(s *session.Session, why string) {
	d.t.Helper()
	if d.doze(s); s.Info().Status != protocol.StatusRunning {
		d.t.Fatalf("%s: put to sleep", why)
	}
}

// A Claude that is used without its terminal is put to sleep by the same rules:
// what its hooks tell counts, and so does who looks at its conversation.
func TestSleep(t *testing.T) {
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	c.send("hello")
	c.says("text done You said:|hello")
	c.idle()
	d.awake(s, "somebody looks at its conversation")
	c.send("background")
	c.idle()
	c.v.Close()
	c.v.Close() // which counts once
	d.awake(s, "a command runs in the background")

	c = d.open(s)
	c.send("stop pnpm dev")
	c.wait("it has stopped", func(st *protocol.AgentStatus, _ []protocol.AgentStep, tasks []protocol.AgentTask) bool {
		return st.Now == nil && len(tasks) == 1 && tasks[0].State == protocol.AgentStopped
	})
	c.idle()
	c.v.Close()
	until(t, "it sleeps", func() bool { d.doze(s); return s.Info().Asleep })

	// Its conversation can be read meanwhile, and goes on afterwards.
	c = d.open(s)
	c.says("text done You said:|hello")
	if _, perr := d.sessions.Restart(protocol.SessionRestartParams{SessionID: s.Info().ID, Resume: true}); perr != nil {
		t.Fatal(perr)
	}
	until(t, "it is awake", func() bool { return s.Info().Status == protocol.StatusRunning && s.Heard() })
	c.v.Close()
	c = d.open(s)
	c.says("text done You said:|hello")
	c.wait("it takes messages", func(st *protocol.AgentStatus, _ []protocol.AgentStep, _ []protocol.AgentTask) bool {
		return len(st.Can) > 0
	})
	c.send("again")
	c.says("text done You said:|again")
	c.idle()

	// What a command has set is known to this Claude alone, also after the next
	// message.
	c.send("/model opus")
	c.send("thanks")
	c.says("text done You said:|thanks")
	c.idle()
	c.v.Close()
	d.awake(s, "a command was sent to it")
}
