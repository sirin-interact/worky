package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Status lines may carry transcripts and private paths. Decode only the
// fields we display, never persist the full input or print it on failure.
type limit struct {
	Used  *float64 `json:"used_percentage"`
	Reset int64    `json:"resets_at,omitempty"`
}
type snapshot struct {
	Limits struct {
		Five *limit `json:"five_hour,omitempty"`
		Week *limit `json:"seven_day,omitempty"`
	} `json:"rate_limits"`
	Updated int64 `json:"updatedAt"`
}

func importUsage(args []string, home string, in io.Reader, out io.Writer) error {
	if len(args) != 1 || args[0] != "claude" {
		return errors.New("use workyd usage claude with status-line JSON on stdin")
	}
	var input snapshot
	const maxInput = 1 << 20
	data, err := io.ReadAll(io.LimitReader(in, maxInput+1))
	if err != nil || len(data) > maxInput || json.Unmarshal(data, &input) != nil {
		return errors.New("invalid status-line JSON")
	}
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
	dir := filepath.Join(home, ".worky", "usage")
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
	if err := os.Rename(file.Name(), filepath.Join(dir, "claude.json")); err != nil {
		return err
	}
	if len(labels) == 0 {
		labels = append(labels, "—")
	}
	_, err = fmt.Fprintln(out, strings.Join(labels, " · "))
	return err
}
