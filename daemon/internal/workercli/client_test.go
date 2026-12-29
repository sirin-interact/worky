package workercli

import (
	"testing"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

func TestWorkerRequests(t *testing.T) {
	for _, tc := range []struct {
		kind string
		args []string
		want protocol.WorkerRequest
	}{
		{"ask", []string{"--async", "format?"}, protocol.WorkerRequest{Kind: "ask-async", Message: "format?"}},
		{"inbox", nil, protocol.WorkerRequest{Kind: "inbox"}},
		{"share", []string{"edit-1", "result", "한글 & $PATH"}, protocol.WorkerRequest{Kind: "share", To: "edit-1", Topic: "result", Message: "한글 & $PATH"}},
		{"ack", []string{"17", "skipped"}, protocol.WorkerRequest{Kind: "ack", Seq: 17, Message: "skipped"}},
	} {
		got, err := request(tc.kind, tc.args)
		if err != nil || got != tc.want {
			t.Fatal(got, err)
		}
	}
	for _, args := range [][]string{{"inbox", "other"}, {"ack", "-1", "applied"}, {"ack", "1", "approve"}, {"share", "peer", "fact"}, {"run.cancel", "id"}} {
		if _, err := request(args[0], args[1:]); err == nil {
			t.Fatal("accepted", args)
		}
	}
}
