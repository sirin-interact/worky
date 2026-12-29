package server

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// Questions and task updates require a local process with a live grant.
// The normal daemon bearer is not valid here.
func (s *server) worker(w http.ResponseWriter, r *http.Request) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if err != nil || !net.ParseIP(host).IsLoopback() || r.Header.Get("Origin") != "" || !ok || token == "" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var p protocol.WorkerRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid message", http.StatusBadRequest)
		return
	}
	if (p.Kind != "share" && (p.To != "" || p.Topic != "")) || (p.Kind != "ack" && p.Seq != 0) {
		http.Error(w, "unexpected worker arguments", http.StatusBadRequest)
		return
	}
	var answer string
	var perr *protocol.Error
	if key, direct := strings.CutPrefix(token, "direct:"); direct {
		answer, perr = s.Sessions.Question(r.Context(), key, p.Kind, p.Message)
	} else {
		answer, perr = s.Runs.Worker(r.Context(), token, p)
	}
	if perr != nil {
		status := http.StatusConflict
		if perr.Code == protocol.ErrUnauthorized {
			status = http.StatusUnauthorized
		}
		http.Error(w, perr.Message, status)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(answer))
}
