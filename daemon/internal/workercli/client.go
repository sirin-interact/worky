// Package workercli provides the scoped worker commands in both workyctl and
// the bundled workyd. It never reads a daemon token or interprets a reply.
package workercli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

func request(kind string, args []string) (protocol.WorkerRequest, error) {
	if kind == "ask" && len(args) == 2 && args[0] == "--async" {
		kind, args = "ask-async", args[1:]
	}
	p := protocol.WorkerRequest{Kind: kind}
	switch kind {
	case "ask", "ask-async", "check", "wait", "note":
		if len(args) == 1 && strings.TrimSpace(args[0]) != "" {
			p.Message = args[0]
			return p, nil
		}
	case "inbox":
		if len(args) == 0 {
			return p, nil
		}
	case "share":
		if len(args) == 3 {
			p.To, p.Topic, p.Message = args[0], protocol.UpdateTopic(args[1]), args[2]
			return p, nil
		}
	case "ack":
		if len(args) == 2 && (args[1] == "applied" || args[1] == "skipped") {
			if seq, err := strconv.ParseInt(args[0], 10, 64); err == nil && seq > 0 {
				p.Seq, p.Message = seq, args[1]
				return p, nil
			}
		}
	default:
		return p, errors.New("unsupported worker action")
	}
	return p, errors.New("usage: ask [--async] message | check ID | wait ID | note summary | share TASK TOPIC message | inbox | ack SEQ applied|skipped")
}

func Run(kind string, args []string) error {
	p, err := request(kind, args)
	if err != nil {
		return err
	}
	endpoint, err := url.Parse(os.Getenv("WORKY_WORKER_URL"))
	grant := os.Getenv("WORKY_WORKER_TOKEN")
	if err != nil || endpoint.Scheme != "http" || !net.ParseIP(endpoint.Hostname()).IsLoopback() || endpoint.Path != "/v1/worker" || grant == "" {
		return errors.New("no active local Worky worker")
	}
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	req, err := http.NewRequest("POST", endpoint.String(), bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+grant)
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if kind == "inbox" || kind == "share" || kind == "ack" {
		client.Timeout = 15 * time.Second
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	// A full inbox can contain 32 updates. Never print truncated JSON.
	const maxReply = 64 << 10
	answer, err := io.ReadAll(io.LimitReader(res.Body, maxReply+1))
	if err != nil {
		return err
	}
	if len(answer) > maxReply {
		return errors.New("worker response exceeds 64 KiB")
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("worker message: %s", strings.TrimSpace(string(answer)))
	}
	if kind == "check" {
		return json.NewEncoder(os.Stdout).Encode(struct {
			Pending bool   `json:"pending"`
			Answer  string `json:"answer,omitempty"`
		}{len(answer) == 0, string(answer)})
	}
	fmt.Println(string(answer))
	return nil
}
