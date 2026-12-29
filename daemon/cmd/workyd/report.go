package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// An agent waits for its hooks, so a report gives up soon.
const reportLimit = 3 * time.Second

// report tells the daemon what the program of the session it runs in is
// doing. It is meant for the hooks agents offer.
func report(args []string, stdin io.Reader) error {
	flags := flag.NewFlagSet("report", flag.ContinueOnError)
	state := flags.String("state", "", "what the program is doing: working, waiting (for its user) or done, or none to take back what was reported")
	hook := flags.Bool("hook", false, "report what Claude Code passes to a hook on standard input")
	model := flags.String("model", "", "the model it uses, or @ and the name of a field to take from the JSON object on standard input, such as @model")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}

	var body protocol.Report
	if *state != "" {
		s := protocol.State(*state)
		body.State = &s
	}
	if *hook {
		// Claude shows its user what goes wrong here, who can do nothing
		// about it.
		if body, err := hooked(stdin); err == nil && body != (protocol.Report{}) {
			_ = send(body)
		}
		return nil
	}
	if path, ok := strings.CutPrefix(*model, "@"); ok {
		name, err := field(stdin, path)
		if err != nil {
			return err
		}
		*model = name
	}
	if *model != "" {
		body.Model = model
	}
	if body == (protocol.Report{}) {
		// Agents leave fields out now and then. That is no reason to fail.
		return nil
	}
	return send(body)
}

// hooked returns what there is to report at an event of Claude Code.
func hooked(stdin io.Reader) (body protocol.Report, err error) {
	var input struct {
		Event  string `json:"hook_event_name"`
		ID     string `json:"session_id"`
		Source string `json:"source"`
		Model  string `json:"model"`
		Error  string `json:"error"`
		// What goes on in the background when a turn is over, and what is
		// scheduled. Older versions do not tell.
		Tasks     []json.RawMessage `json:"background_tasks"`
		Scheduled []json.RawMessage `json:"session_crons"`
	}
	if err := json.NewDecoder(stdin).Decode(&input); err != nil {
		return body, err
	}
	state := func(s protocol.State) { body.State = &s }
	switch input.Event {
	case "SessionStart":
		// A copy of the conversation can go on in the background. It is the
		// one in the terminal only once the user has said something to it.
		if input.ID != "" && input.Source != "fork" {
			body.Conversation = &input.ID
		}
	case "UserPromptSubmit":
		state(protocol.StateWorking)
		if input.ID != "" {
			body.Conversation = &input.ID
		}
	case "Notification":
		state(protocol.StateWaiting)
	case "Interrupt":
		state(protocol.StateDone)
	case "Stop", "StopFailure":
		if state(protocol.StateDone); len(input.Tasks) > 0 {
			state(protocol.StateWorking)
		}
		limited := input.Event == "StopFailure" && input.Error == "rate_limit"
		body.Limited = &limited
		if input.Tasks != nil && input.Scheduled != nil && len(input.Tasks)+len(input.Scheduled) == 0 {
			settled := true
			body.Settled = &settled
		}
	default:
		return body, nil
	}
	if input.Model != "" {
		body.Model = &input.Model
	}
	return body, nil
}

// send passes a report to the daemon.
func send(body protocol.Report) error {
	url := os.Getenv("WORKY_REPORT")
	if url == "" {
		return errors.New("not in a Worky session")
	}
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	// The daemon is on this machine, and a proxy could not reach it.
	client := &http.Client{Timeout: reportLimit, Transport: &http.Transport{}}
	resp, err := client.Post(url, "application/json", bytes.NewReader(data))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		text, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<10))
		return fmt.Errorf("the daemon says: %s", strings.TrimSpace(string(text)))
	}
	return nil
}

// field returns a text field of a JSON object, or "" when it has none. Dots
// in path lead into objects within it.
func field(r io.Reader, path string) (string, error) {
	var value any
	if err := json.NewDecoder(r).Decode(&value); err != nil {
		return "", fmt.Errorf("standard input is not JSON: %w", err)
	}
	for name := range strings.SplitSeq(path, ".") {
		object, _ := value.(map[string]any)
		value = object[name]
	}
	text, _ := value.(string)
	return text, nil
}
