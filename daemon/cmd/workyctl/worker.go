package main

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

// A managed worker never needs to open workyd's token file.
func worker(kind string, args []string) error {
	if (kind != "ask" && kind != "note") || len(args) != 1 {
		return errors.New("usage: workyctl ask|note \"message\"")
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
	fmt.Println(string(answer))
	return nil
}
