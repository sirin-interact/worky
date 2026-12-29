// Command workyctl starts a direct task or manages runs on an existing daemon.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/workercli"
)

const local = "ws://127.0.0.1:7433/v1/ws"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "workyctl:", err)
		os.Exit(1)
	}
}

func run() error {
	url := flag.String("url", local, "daemon WebSocket URL")
	tokenFile := flag.String("token-file", "", "token path (required for a custom URL)")
	commandID := flag.String("command-id", "", "idempotency key for a mutation")
	storeID := flag.String("store-id", "", "only send to this run store")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), `Usage: workyctl [flags] method [arguments]
  task agent "request" (one interactive session in the current directory)
  project.list | run.list [projectId|-] [before] | run.get runId
  run.create plan.json | run.start runId seq | run.cancel runId seq | run.release runId seq
  run.events runId [afterSeq] | attempt.get runId attemptId | command.get commandId
  run.extend | task.retry | attempt.report | attempt.ask | attempt.resolveUnknown | decision.resolve
    These methods take a JSON params file. Use - for stdin.
  session.list | session.answer sessionId decisionId "answer"
  ask [--async] "question" | check ID | wait ID | note "summary" (from a worker)
  share TASK TOPIC "fact" | inbox | ack SEQ applied|skipped (managed workers)`)
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() < 1 {
		flag.Usage()
		return errors.New("method required")
	}
	method := flag.Arg(0)
	grant := os.Getenv("WORKY_WORKER_TOKEN")
	direct := strings.HasPrefix(grant, "direct:")
	if slices.Contains([]string{"ask", "note", "check", "wait", "share", "inbox", "ack"}, method) || os.Getenv("WORKY_ATTEMPT_ID") != "" || grant != "" && !direct {
		return workercli.Run(method, flag.Args()[1:])
	}
	// An agent in a session of its user can plan runs like any other client.
	// A question it asked is not its own to answer.
	if direct && method == protocol.MethodSessionAnswer {
		return errors.New("answer from another terminal or the desktop")
	}
	params, mutate, err := arguments(method, flag.Args()[1:])
	if err != nil {
		return err
	}
	if *tokenFile == "" {
		if *url != local {
			return errors.New("specify -token-file with a custom URL")
		}
		dir, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		*tokenFile = filepath.Join(dir, "worky", "token")
	}
	token, err := os.ReadFile(*tokenFile)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, *url, nil)
	if err != nil {
		return err
	}
	defer ws.CloseNow()
	ws.SetReadLimit(1 << 20)
	raw, err := call(ctx, ws, 1, "hello", protocol.HelloParams{Token: strings.TrimSpace(string(token)), Protocol: protocol.Supported, Client: protocol.Program{Name: "workyctl", Version: "1"}})
	if err != nil {
		return err
	}
	var hello protocol.HelloResult
	if err := json.Unmarshal(raw, &hello); err != nil {
		return err
	}
	if method == "task" {
		// Older daemons ignore the task field and would open an empty session.
		if !slices.Contains(hello.TaskAgents, flag.Arg(1)) {
			return fmt.Errorf("daemon does not offer %q for direct tasks", flag.Arg(1))
		}
		method = protocol.MethodSessionCreate
	} else if method == protocol.MethodSessionAnswer || method == protocol.MethodSessionList {
		if method == protocol.MethodSessionAnswer && !slices.Contains(hello.Capabilities, method) {
			return errors.New("daemon does not support session answers")
		}
	} else if !slices.Contains(hello.Capabilities, protocol.OrchestrationV1) || hello.StoreID == "" {
		return errors.New("daemon does not support orchestration.v1")
	}
	if method == protocol.MethodRunExtend && !slices.Contains(hello.Capabilities, method) {
		return errors.New("daemon does not support run.extend")
	}
	if *storeID != "" && hello.StoreID != *storeID {
		return errors.New("run store changed")
	}
	if mutate {
		p := params.(protocol.RunCommand)
		if p.StoreID != "" && p.StoreID != hello.StoreID {
			return errors.New("run store changed")
		}
		if *commandID != "" {
			p.CommandID = *commandID
		}
		if p.CommandID == "" {
			p.CommandID = rand.Text()
		}
		p.StoreID = hello.StoreID
		fmt.Fprintf(os.Stderr, "storeId=%s commandId=%s\n", p.StoreID, p.CommandID)
		params = p
	}
	raw, err = call(ctx, ws, 2, method, params)
	if err != nil {
		return err
	}
	_, err = os.Stdout.Write(append(raw, '\n'))
	return err
}

func call(ctx context.Context, ws *websocket.Conn, id uint64, method string, params any) (json.RawMessage, error) {
	data, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	if err := wsjson.Write(ctx, ws, protocol.Request{ID: id, Method: method, Params: data}); err != nil {
		return nil, err
	}
	for {
		var r protocol.Response
		if err := wsjson.Read(ctx, ws, &r); err != nil {
			return nil, err
		}
		if r.ID != id {
			continue
		}
		if r.Error != nil {
			return nil, r.Error
		}
		return r.Result, nil
	}
}

func arguments(method string, args []string) (any, bool, error) {
	var q protocol.RunQuery
	var p protocol.RunCommand
	if len(args) > 0 {
		q.RunID = args[0]
	}
	switch method {
	case "task":
		if len(args) == 2 && strings.TrimSpace(args[1]) != "" {
			cwd, err := os.Getwd()
			if err != nil {
				return nil, false, err
			}
			return protocol.SessionCreateParams{Cwd: cwd, Command: []string{args[0]}, Task: &args[1], Cols: 100, Rows: 30}, false, nil
		}
	case protocol.MethodSessionAnswer:
		if len(args) == 3 {
			return protocol.SessionAnswerParams{SessionID: args[0], DecisionID: args[1], Choice: args[2]}, false, nil
		}
	case protocol.MethodSessionList, protocol.MethodProjectList:
		if len(args) == 0 {
			return struct{}{}, false, nil
		}
	case protocol.MethodRunList:
		if len(args) == 0 {
			return q, false, nil
		}
		if len(args) <= 2 {
			q = protocol.RunQuery{ProjectID: args[0]}
			if q.ProjectID == "-" {
				q.ProjectID = ""
			}
			if len(args) == 2 {
				before, err := strconv.ParseInt(args[1], 10, 64)
				if err != nil || before <= 0 {
					return nil, false, errors.New("expected a positive pagination cursor")
				}
				q.Before = before
			}
			return q, false, nil
		}
	case protocol.MethodRunGet:
		if len(args) == 1 {
			return q, false, nil
		}
	case protocol.MethodCommandGet:
		if len(args) == 1 {
			return protocol.RunQuery{CommandID: args[0]}, false, nil
		}
	case protocol.MethodAttemptGet:
		if len(args) == 2 {
			q.AttemptID = args[1]
			return q, false, nil
		}
	case protocol.MethodRunEvents:
		if len(args) == 1 {
			return q, false, nil
		}
		if len(args) == 2 {
			n, err := strconv.ParseInt(args[1], 10, 64)
			q.AfterSeq = n
			return q, false, err
		}
	case protocol.MethodRunStart, protocol.MethodRunCancel, protocol.MethodRunRelease:
		if len(args) == 2 {
			seq, err := strconv.ParseInt(args[1], 10, 64)
			return protocol.RunCommand{RunID: args[0], ExpectedSeq: seq}, true, err
		}
	case protocol.MethodRunCreate, protocol.MethodRunExtend, protocol.MethodTaskRetry, protocol.MethodDecisionResolve,
		protocol.MethodAttemptReport, protocol.MethodAttemptAsk, protocol.MethodAttemptResolveUnknown:
		if len(args) == 1 {
			var in io.Reader = os.Stdin
			if args[0] != "-" {
				f, err := os.Open(args[0])
				if err != nil {
					return nil, false, err
				}
				defer f.Close()
				in = f
			}
			var dst any = &p
			if method == protocol.MethodRunCreate {
				p.Plan = new(protocol.RunPlan)
				dst = p.Plan
			}
			data, err := io.ReadAll(io.LimitReader(in, 1<<20))
			if err != nil {
				return nil, false, err
			}
			if len(data) >= 1<<20 {
				return nil, false, errors.New("input too large")
			}
			dec := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
			dec.DisallowUnknownFields()
			if err := dec.Decode(dst); err != nil {
				return nil, false, err
			}
			if dec.Decode(new(any)) != io.EOF {
				return nil, false, errors.New("expected one JSON object")
			}
			return p, true, nil
		}
	}
	return nil, false, fmt.Errorf("invalid method or arguments for %q; see workyctl -help", method)
}
