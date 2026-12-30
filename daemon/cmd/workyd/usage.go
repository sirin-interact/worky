package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/account"
)

type limit = account.Limit

// newer returns what is known of a window when a session says now and another
// one said before. A session only knows what it was told with its last answer,
// so the higher number for the same window is the later one.
func newer(before, now *limit) *limit {
	switch {
	case before == nil || before.Used == nil:
		return now
	case now == nil:
		if before.Reset > time.Now().Unix() {
			return before
		}
	case before.Reset == now.Reset && *before.Used > *now.Used:
		return before
	case now.Reset > 0 && now.Reset < before.Reset && now.Reset <= time.Now().Unix():
		// A session that has had no answer since the window before this one.
		return before
	}
	return now
}

// tellStatus tells the daemon what the status line says of the conversation,
// when Claude runs in a session. The limits matter more, so nothing waits for
// this long.
func tellStatus(data []byte) {
	base, key, ok := strings.Cut(os.Getenv("WORKY_REPORT"), "/v1/report/")
	var status map[string]json.RawMessage
	if !ok || key == "" || json.Unmarshal(data, &status) != nil {
		return
	}
	body, err := json.Marshal(map[string]any{
		"hook_event_name": "StatusLine", "context_window": status["context_window"], "model": status["model"], "effort": status["effort"],
	})
	if err != nil {
		return
	}
	req, err := http.NewRequest(http.MethodPost, base+"/v1/hook", bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+key)
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{}}
	if resp, err := client.Do(req); err == nil {
		resp.Body.Close()
	}
}

func same(a, b *limit) bool {
	if a == nil || b == nil || a.Used == nil || b.Used == nil {
		return a == b
	}
	return *a.Used == *b.Used && a.Reset == b.Reset
}

// importUsage keeps the limits of the account Claude runs with. id is "" for
// the user's own.
func importUsage(args []string, home, id string, in io.Reader, out io.Writer) error {
	if len(args) != 1 || args[0] != "claude" {
		return errors.New("use workyd usage claude with status-line JSON on stdin")
	}
	var input account.Snapshot
	const maxInput = 1 << 20
	data, err := io.ReadAll(io.LimitReader(in, maxInput+1))
	if err != nil || len(data) > maxInput || json.Unmarshal(data, &input) != nil {
		return errors.New("invalid status-line JSON")
	}
	tellStatus(data)
	input.Updated = time.Now().UnixMilli()
	var labels []string
	for i, item := range []*limit{input.Limits.Five, input.Limits.Week} {
		if item == nil {
			continue
		}
		if item.Used == nil || *item.Used < 0 || *item.Used > 100 || item.Reset < 0 {
			return errors.New("invalid usage window")
		}
		labels = append(labels, fmt.Sprintf("%s %.0f%%", []string{"5h", "7d"}[i], *item.Used))
	}
	path, err := account.UsageFile(home, id)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	var before account.Snapshot
	data, err = os.ReadFile(path)
	known := err == nil && json.Unmarshal(data, &before) == nil
	if known {
		input.Limits.Five = newer(before.Limits.Five, input.Limits.Five)
		input.Limits.Week = newer(before.Limits.Week, input.Limits.Week)
		if same(before.Limits.Five, input.Limits.Five) && same(before.Limits.Week, input.Limits.Week) {
			// A status line is drawn again without anything new to say.
			input.Updated = before.Updated
		}
	}
	if len(labels) == 0 {
		// Before its first answer a session knows nothing.
		if !known {
			_, err = fmt.Fprintln(out, "—")
			return err
		}
		labels, input.Updated = []string{"—"}, before.Updated
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".claude-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(input)
	if closing := file.Close(); err == nil {
		err = closing
	}
	if err != nil {
		return err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, strings.Join(labels, " · "))
	return err
}
