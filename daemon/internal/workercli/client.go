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
	"strings"
)

func Run(kind string, args []string) error {
	if kind == "ask" && len(args) == 2 && args[0] == "--async" {
		kind, args = "ask-async", args[1:]
	}
	switch kind {
	case "ask", "ask-async", "check", "wait", "note":
	default:
		return errors.New("unsupported worker action")
	}
	if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
		return errors.New("usage: ask [--async] message | check ID | wait ID | note summary")
	}
	endpoint, err := url.Parse(os.Getenv("WORKY_WORKER_URL"))
	grant := os.Getenv("WORKY_WORKER_TOKEN")
	if err != nil || endpoint.Scheme != "http" || !net.ParseIP(endpoint.Hostname()).IsLoopback() || endpoint.Path != "/v1/worker" || grant == "" {
		return errors.New("no active local Worky worker")
	}
	data, err := json.Marshal(map[string]string{"kind": kind, "message": args[0]})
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
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(res.Body, 8192))
	if err != nil {
		return err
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
