package codex_test

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/codex"
	"github.com/sirin-interact/worky/daemon/internal/codextest"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/session"
	"github.com/sirin-interact/worky/daemon/internal/termlog"
)

// A Codex that cannot show a server runs as it always did, and soon.
func TestWithoutServer(t *testing.T) {
	codex.SetStartLimit(t, time.Second)
	for name, test := range map[string]struct {
		like string
		args []string
	}{
		"an older one":            {like: codextest.Old},
		"an older version":        {like: "0.150.0"},
		"without a method":        {like: codextest.Lacks},
		"one that hangs":          {like: codextest.Hangs},
		"one that breaks":         {like: codextest.Breaks},
		"without an account":      {like: codextest.Nobody},
		"a folder of its own":     {args: []string{"--cd", "elsewhere"}},
		"with more directories":   {args: []string{"--add-dir", "elsewhere"}},
		"an option from later":    {args: []string{"--brand-new"}},
		"without a shared one":    {args: []string{"--no-daemon"}},
		"what looks as a command": {args: []string{"doctor"}},
	} {
		t.Run(name, func(t *testing.T) {
			d := start(t)
			t.Setenv(codextest.EnvLike, test.like)
			began := time.Now()
			s := d.launch(nil, test.args...)
			if took := time.Since(began); took > 3*time.Second {
				t.Errorf("the session took %v to start", took)
			}
			until(t, "Codex runs by itself", func() bool { return strings.Contains(d.screen(s), "without a server") })
			s.Input([]byte("hello"))
			s.Input([]byte("\r"))
			until(t, "it answers", func() bool { return strings.Contains(d.screen(s), "You said: hello") })
			if s.Info().Readable {
				t.Error("the session says that it can be read")
			}
			if text := d.screen(s); strings.Contains(text, "remote") || strings.Contains(text, "rror") {
				t.Errorf("the terminal shows\n%s", text)
			}
			if left := standins(t); len(left) != 1 {
				t.Errorf("%d programs run", len(left))
			}
		})
	}
}

// A newer version is taken as long as it has what is needed.
func TestLaterVersion(t *testing.T) {
	d := start(t)
	t.Setenv(codextest.EnvLike, "1.2.3")
	c := d.open(d.launch(nil))
	c.send("hello", false)
	c.says("You said:")
}

// Where sockets do not work it is a port, with a token that is not on a
// command line.
func TestPort(t *testing.T) {
	d := start(t)
	t.Setenv(codextest.EnvLike, codextest.Ports)
	s := d.launch(nil)
	c := d.open(s)
	c.send("hello", false)
	c.says("You said:")
	for _, line := range standins(t) {
		if strings.Contains(line, "app-server") && !strings.Contains(line, "ws://127.0.0.1:") {
			t.Errorf("the server runs as %q", line)
		}
		for word := range strings.FieldsSeq(line) {
			if len(word) == 48 && strings.Trim(word, "0123456789abcdef") == "" {
				t.Errorf("a token is in %q", line)
			}
		}
	}
	until(t, "the terminal shows it", func() bool { return strings.Contains(d.screen(s), "You said:") })
}

// standins returns the command lines of the stand-ins that run, by their PIDs.
func standins(t *testing.T) map[int]string {
	t.Helper()
	out := processes(t)
	for pid, line := range out {
		if strings.HasPrefix(line, "/bin/sh ") {
			delete(out, pid) // it waits for the end of the daemon
		}
	}
	return out
}

// processes returns the same with what watches over them.
func processes(t *testing.T) map[int]string {
	t.Helper()
	path, err := program()
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[int]string)
	if runtime.GOOS == "windows" {
		script := "Get-CimInstance Win32_Process -Filter \"Name='codex.exe'\" | ForEach-Object { \"$($_.ProcessId) $($_.ExecutablePath) $($_.CommandLine)\" }"
		list, err := exec.Command("powershell", "-NoProfile", "-Command", script).Output()
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.SplitSeq(string(list), "\n") {
			pid, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
			if n, err := strconv.Atoi(pid); err == nil && strings.HasPrefix(strings.ToLower(rest), strings.ToLower(path)) {
				out[n] = rest[len(path):]
			}
		}
		return out
	}
	list, err := exec.Command("ps", "-A", "-ww", "-o", "pid=,args=").Output()
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.SplitSeq(string(list), "\n") {
		pid, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
		if n, err := strconv.Atoi(pid); err == nil && strings.Contains(rest, path) {
			out[n] = rest
		}
	}
	return out
}

func gone(t *testing.T) {
	t.Helper()
	var left map[int]string
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if left = processes(t); len(left) == 0 {
			return
		}
	}
	t.Errorf("these still run: %v", left)
}

// However a session ends, nothing of it is left.
func TestNothingLeft(t *testing.T) {
	for name, end := range map[string]func(d *daemon, s *session.Session){
		"the session is closed": func(d *daemon, s *session.Session) { _ = d.sessions.Close(s.Info().ID) },
		"the terminal ends": func(_ *daemon, s *session.Session) {
			s.Input([]byte("\x03"))
			until(t, "the session has ended", func() bool { return s.Info().Status == protocol.StatusExited })
		},
		"the daemon ends": func(d *daemon, _ *session.Session) { d.sessions.Shutdown(); d.servers.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			d := start(t)
			s := d.launch(nil)
			c := d.open(s)
			c.send("background", false)
			c.says("The server runs.")
			c.idle()
			if n := len(standins(t)); n < 2 {
				t.Fatalf("%d programs run", n)
			}
			end(d, s)
			gone(t)
			if name == "the terminal ends" {
				until(t, "the session cannot be read any more", func() bool { return !s.Info().Readable })
			}
		})
	}
}

// runDaemon is what TestKilled kills: a daemon with one session.
func runDaemon() {
	d := &daemon{sessions: session.NewManager(termlog.Options{}), servers: codex.NewServers(os.Getenv("WORKY_TEST_SOCKETS"))}
	d.sessions.SetCodex(d.servers.Start)
	_, perr := d.sessions.Create(protocol.SessionCreateParams{Cwd: os.Getenv("WORKY_TEST_CWD"), Cols: 100, Rows: 30, Command: []string{os.Getenv("WORKY_TEST_CODEX")}})
	fmt.Println("started", perr)
	time.Sleep(time.Minute)
}

// When the daemon is killed, the servers go as well. The system sees to that.
func TestKilled(t *testing.T) {
	d := start(t)
	path, err := program()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "WORKY_TEST_DAEMON=1", "WORKY_TEST_CODEX="+path, "WORKY_TEST_CWD="+d.work, "WORKY_TEST_SOCKETS="+filepath.Join(filepath.Dir(path), "k"))
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, _ := bufio.NewReader(out).ReadString('\n')
	if !strings.HasPrefix(line, "started <nil>") {
		t.Fatalf("the daemon says %q", line)
	}
	until(t, "the server and the terminal run", func() bool { return len(standins(t)) >= 2 })
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	gone(t)
}

// A server that ends by itself comes back, and the conversation with it.
func TestServerEnds(t *testing.T) {
	d := start(t)
	s := d.launch(nil)
	c := d.open(s)
	c.send("hello", false)
	c.says("You said:")
	c.idle()
	c.send("crash", false)
	c.idle()
	until(t, "the server is back", func() bool {
		_, perr := c.a.Send(context.Background(), protocol.AgentSendParams{ID: "again-and-again", Text: "again"})
		return perr == nil
	})
	c.says("You said:\nagain")
	until(t, "the terminal is back as well", func() bool { return strings.Contains(d.screen(s), "again") })
	if got := c.list(); !slices.Contains(got, "prompt done hello") {
		t.Errorf("what was there before is lost: %v", got)
	}
	if s.Info().Status != protocol.StatusRunning {
		t.Error("the session has ended")
	}
}

// What is on the command line reaches the server as far as it has to.
func TestArguments(t *testing.T) {
	for _, test := range []struct {
		args, server []string
		id           string
		ok           bool
	}{
		{args: nil, ok: true},
		{args: []string{"-m", "gpt-6-luna", "-c", "model_reasoning_effort=low", "-c", "service_tier=fast"}, server: []string{"-c", "model_reasoning_effort=low", "-c", "service_tier=fast"}, ok: true},
		{args: []string{"--model=x", "--config=a=b", "do this and that"}, server: []string{"--config", "a=b"}, ok: true},
		{args: []string{"resume", "01a2c2c9-4b3e-71e2-bc89-a44452376320"}, id: "01a2c2c9-4b3e-71e2-bc89-a44452376320", ok: true},
		{args: []string{"resume", "--last"}, ok: true},
		{args: []string{"resume", "--last", "-m", "x", "-c", "model_reasoning_effort=low"}, server: []string{"-c", "model_reasoning_effort=low"}, ok: true},
		{args: []string{"-s", "read-only", "resume", "--last"}},
		{args: []string{"resume", "--last", "-c", "approval_policy=never"}},
		{args: []string{"resume", "--last", "--config=sandbox_mode=read-only"}},
		{args: []string{"fork", "--last", "-a", "never"}, ok: true},
		{args: []string{"--sandbox", "read-only", "-a", "never", "--", "exec"}, ok: true},
		{args: []string{"exec", "do it"}},
		{args: []string{"-m"}},
		{args: []string{"--dangerously-bypass-approvals-and-sandbox"}},
		{args: []string{"--remote", "ws://127.0.0.1:1"}},
		{args: []string{"-p", "work"}},
	} {
		server, id, ok := codex.Understand(test.args)
		if ok != test.ok || ok && (!slices.Equal(server, test.server) || id != test.id) {
			t.Errorf("%q gives %q, %q, %v", test.args, server, id, ok)
		}
	}
}

// The message that a session is started with goes to the terminal, as ever.
func TestTask(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil, "say hello to me"))
	c.says("You said:\nsay hello to me")
}

// The guide that Worky puts in front of a request is for the agent alone.
func TestGuide(t *testing.T) {
	d := start(t)
	c := d.open(d.launch(nil, "Do only what is asked, yourself. Be brief.\n\nRequest\nsay hello to me"))
	c.says("say hello to me")
	step, ok := c.find(func(s protocol.AgentStep) bool { return s.Kind == protocol.StepPrompt })
	if !ok || step.Text == nil || step.Text.Text != "say hello to me" {
		t.Errorf("the view has %s", show(step))
	}
}
