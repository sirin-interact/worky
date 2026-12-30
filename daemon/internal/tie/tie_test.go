package tie

import (
	"net"
	"os"
	"os/exec"
	"testing"
	"time"
)

// The test binary is the program as well, and what that starts.
func TestMain(m *testing.M) {
	switch addr := os.Getenv("TIE_TEST_ADDR"); os.Getenv("TIE_TEST") {
	case "program":
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), "TIE_TEST=child")
		if cmd.Start() != nil {
			os.Exit(1)
		}
		time.Sleep(time.Minute)
	case "child":
		conn, err := net.Dial("tcp", addr)
		if err != nil {
			os.Exit(1)
		}
		_, _ = conn.Write([]byte("x"))
		time.Sleep(time.Minute)
	default:
		os.Exit(m.Run())
	}
}

func TestCut(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "TIE_TEST=program", "TIE_TEST_ADDR="+l.Addr().String())
	program, err := Start(cmd)
	if err != nil {
		t.Fatal(err)
	}
	_ = l.(*net.TCPListener).SetDeadline(time.Now().Add(30 * time.Second))
	child, err := l.Accept()
	if err != nil {
		program.Cut()
		t.Fatal(err)
	}
	defer child.Close()
	buf := make([]byte, 1)
	if _, err := child.Read(buf); err != nil {
		t.Fatal(err)
	}
	program.Cut()
	if program.Wait() == nil {
		t.Error("the program has ended by itself")
	}
	// The system closes the connection when the child is gone.
	_ = child.SetReadDeadline(time.Now().Add(20 * time.Second))
	if _, err := child.Read(buf); err == nil || os.IsTimeout(err) {
		t.Errorf("what the program has started goes on: %v", err)
	}
}
