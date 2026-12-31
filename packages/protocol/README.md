# Worky protocol

Protocol version 1. It covers the connection, sessions, the terminal stream,
projects, worktrees, files, search, git and optional
[devices](#devices) and an [agent view](#agent-view).

The TypeScript types are in `src/`. The Go types are in
`daemon/internal/protocol`. They are written by hand, so change both together.
`testdata/` holds what both are tested against: `frames.json` for the binary
frames, and `contract.json` for the JSON messages. `go generate` in
`daemon/internal/protocol` writes the latter from the Go types.

## Transport

One WebSocket per daemon, at `GET /v1/ws`.

- **Text frames** carry JSON: requests, responses and events. This is the
  control plane.
- **Binary frames** carry terminal streams and terminal input.

A receiver must process frames in the order they arrive.

Receivers ignore JSON fields and binary frame types they do not know.

The daemon sends WebSocket pings. There is no application-level ping.

Limits: a JSON message is at most 1 MiB. A binary frame payload is at most
64 KiB, so a client must split a large paste into several input frames.

### Security

The token gives full access to the machine: a client can start any command as
the daemon's user. The connection is not encrypted, so a client uses it over
loopback. Other machines are reached through the daemon on this one, which
encrypts what goes between them. See [Devices](#devices).

The daemon checks the `Origin` header and refuses a connection from a web page
that is not the Worky app.

## orchestration.v1

The optional extension is advertised by `hello` in `capabilities` together
with a stable `storeId` and numeric `runSlots`. A client must check for the
capability before using the methods below. Legacy clients receive ordinary
session events. Orchestration hints require an explicit subscription.
See [TypeScript](src/runs.ts) and [Go](../../daemon/internal/protocol/runs.go)
for the complete JSON shapes.

| Query | Parameters and result |
| --- | --- |
| `run.subscribe` | Empty request and result. Enables coalesced `run.changed` hints with `{runId, seq}` on this connection. |
| `run.list` | Optional `projectId` and `before` cursor. With `run.list.openOnly`, `openOnly: true` excludes released runs. Returns up to 50 summaries in `runs`, newest first by creation, and optional `next` for the next page. |
| `run.get` | `runId` returns the whole plan, current tasks, attempts, optional worker `updates` and committed `seq`. |
| `run.events` | `runId` and `afterSeq` return up to 64 consecutive events in ascending order and the current high-water `seq`. Start at zero. Use the last returned event's sequence as the next cursor. |
| `attempt.get` | `runId` and `attemptId` return the latest recorded details of that attempt, including previous generations. |
| `command.get` | `commandId` returns the receipt of a committed mutation. |

Subscribe before listing. Refresh after reconnect and periodically to cover
lost hints. A hint can precede the corresponding response. The authoritative
snapshot and sequence are in `run.get`. Refresh on a gap or conflict.

Mutations carry `storeId` and a fresh `commandId` (up to 128 bytes) and
return `{runId, seq}`. Persist the whole request before sending. Replay the
same typed parameters and method against the same store if the response is
lost. A committed receipt wins over a stale version. Reusing the key with a
different request is a conflict. Failed preconditions have no receipt.
The WebSocket request ID is only local to a connection.

```json
{
  "id": 9,
  "method": "run.create",
  "params": {
    "storeId": "store_example",
    "commandId": "example-create",
    "plan": {
      "projectId": "p_example",
      "title": "Git check",
      "base": "HEAD",
      "limit": 1,
      "tasks": [
        { "id": "check", "name": "Check", "mode": "check", "verify": ["git", "status", "--short"], "approval": true }
      ]
    }
  }
}
```

- `run.create` saves a draft with a fixed base SHA. Plans have 1–16 tasks,
  fit in 64 KiB of canonical JSON and set a positive `limit` up to `runSlots`.
  Each task declares a non-interactive `verify` argument vector. The optional
  `verifyTimeoutSeconds` is 1–86400 or zero for 1800 seconds.
  `manual` and `auto` tasks also supply a worker `command` vector.
  `dependsOn` supplies a code parent, or at least two ordered parents for
  `merge`. `after` only gates execution. `check` verifies its input directly.
  All edges require a passed parent. `paths` warns about overlap and
  `outputs` requires files in the resulting commit.
  With the `run.strictPaths` capability, `auto` and `merge` tasks may enable
  `strictPaths` for a nonempty exact file list in `paths`. The complete
  committed diff must be nonempty and within that list. Renames check
  both paths. The optional summary flag `scoped` identifies runs containing
  such tasks. This check does not sandbox the worker.
  For the exact verifier `["git","diff","--check","{input}","{output}","--"]`
  on scoped tasks, the daemon compares committed trees without external
  diff tools. It leaves `verifyPath` empty and creates no verifier session.
- With the `run.extend` capability, send `runId`, `expectedSeq` and a nonempty
  `tasks` array to append work to a draft, running or attention run. Normal
  graph and size limits apply to the combined plan. New edits overlapping
  other declared paths need explicit ordering. The optional `joinInto` ID
  adds new independent scoped edits to an unstarted scoped merge's inputs
  and file list. A merge with an assigned attempt cannot be changed.
  The base, workers and attempts stay unchanged. Reload on a sequence conflict.
- `run.start`, `run.cancel` and `run.release` require `runId` and
  `expectedSeq`. Release is final, requires a finished run with no occupied
  slots, and removes reservations without deleting files or history.
- Task mutations address `runId`, `taskId`, `attemptId` and `generation`.
  `attempt.report` submits a manual or resolved merge result with an optional
  `message`. `attempt.ask` declares that the worker is waiting for the
  decision in `message`. The live attempt keeps its session and checkout but
  gives up its execution slot. A user registering a question manually must
  first ensure the interactive program is waiting. Such questions have
  `decision.manual` set. Resolving them records a choice without writing it
  to the interactive program.
  `attempt.resolveUnknown` requires a `message` documenting termination.
  `task.retry` queues a failed task for a new, isolated attempt.
- The `reason` of a worker that exits with an error ends with the last line it
  printed. When that says that Claude Code or Codex ran into a usage limit,
  the run lists the agent in `limited` and is in `attention`. Its other `ready`
  tasks are held, across restarts too. Tasks of other agents and running ones
  go on. Retrying a task of that agent removes it from `limited` and releases
  the tasks held for it. The daemon never does that by itself.
- `decision.resolve` adds `decisionId` and `choice`. Questions take free text.
  If no slot is available, the stored answer puts the task in `resume_ready`
  until both limits permit it to resume. A `resumed` event records the return
  to `running` on the original attempt. Only then may the waiting worker
  receive the answer. Manual questions never inject text into a PTY.
  Approval also requires `artifactId` equal to the verified commit SHA and
  a choice of `approve` or `reject`. Messages and choices are limited to
  1024 JSON-encoded bytes each, excluding enclosing quotes.

Managed sessions include `managed: {runId, taskId, attemptId, verifier}`.
Use `run.cancel` to stop active managed sessions. User input frames to
verifiers are ignored. Removing reserved worktrees or projects returns
`in_use` until release. Unconfirmed launches or exits hold their slots
across restart. The owner must verify termination before resolving them.

Workers on a loopback-capable listener also receive an ephemeral
`WORKY_WORKER_URL` and `WORKY_WORKER_TOKEN` for local `POST /v1/worker`.
The endpoint accepts a bearer grant, no browser origin, and a single JSON
object with `kind` and its arguments. The helper executable is in `WORKYD`. The
grant identifies one process or attempt and cannot log in to the daemon.
Worktrees do not isolate untrusted code running as the same OS account.

| Kind | Message | Plain-text result |
| --- | --- | --- |
| `note` | Managed worker summary | `ok` |
| `ask` | Question | Blocks until answered and allowed to resume |
| `ask-async` | Question | Decision ID, task stays running with its slot |
| `check` | Decision ID | Empty while pending, otherwise the answer |
| `wait` | Decision ID | Answer, yielding the managed slot only if pending |

The CLI spells `ask-async` as `ask --async` and wraps `check` in JSON with
`pending` and an optional `answer`. There is one open question per worker.
A pending `decision.async` can coexist with a running task. An unanswered
question prevents acceptance of the result. `WORKY_INPUTS` carries a bounded
JSON handoff from the dependencies.

### Worker inbox

Daemons offering `worker.inbox` accept three additional request kinds on
the local worker endpoint. Only a running managed worker can call these.
Its grant identifies the run, sender and current attempt. A direct session
or verifier cannot access this channel.

| Kind | Additional fields | Plain-text result |
| --- | --- | --- |
| `share` | `to` (one other worker task ID), `topic`, `message` | Send event sequence number |
| `inbox` | None | JSON with `peers` (available task IDs, names and statuses), pending `updates` and own `sent` receipts (`seq`, `to`, `state`) |
| `ack` | `seq` (send sequence), `message` (`applied` or `skipped`) | `ok` |

Each update has `seq`, `from`, `to`, `topic`, `message` and `state`. Topics are
`interface`, `change`, `decision`, `result` and `blocker`. Send at most 512
JSON-encoded bytes on one line. Repeating the latest identical fact for the
same sender, recipient and topic returns its ID while retained. Queued and
waiting recipients can receive messages without taking an execution slot.

A send starts as `sent`. The first inbox request marks it `fetched`. It stays
in the inbox until the recipient reports `applied` or `skipped`. A fetched
message may be replayed after a connection loss. An identical acknowledgement
is idempotent. These reports are advisory and cannot approve a commit,
resolve a question, or bypass verification. Unhandled updates expire when
the receiver finishes, the sender fails or the run is cancelled. A retry
clears that task's earlier updates. The run keeps up to 32 updates, evicting
the oldest settled one first and rejecting overflow if all are pending.

The existing `run.changed` hint and `run.get` serve desktop observers.
`worker.share`, `worker.inbox` and `worker.ack` events persist with the run.
Reading an unchanged inbox does not advance the sequence. Trusted daemon
clients can read the full history. Worker grants see no third-party messages,
private prompts, raw decisions or terminal output through the inbox.

## JSON messages

Request, from the client:

```json
{ "id": 1, "method": "session.list" }
```

`id` is a positive integer chosen by the client, unique within the connection.
`params` may be left out when a method takes none.

Response, from the daemon. Exactly one of `result` and `error` is present:

```json
{ "id": 1, "result": { "sessions": [] } }
{ "id": 1, "error": { "code": "not_found", "message": "no such session" } }
```

An error can carry a `data` field with details. Only `unsupported_protocol`
defines one.

The daemon answers `terminal.*` requests and `session.*` requests other than
`session.create`, `session.restart` and `session.close` in the order they were
sent. It can answer any other request late, after requests sent later. A client
that needs one of those to take effect before the next waits for its response.
The daemon works on 16 of them at a time for one client, on 16 more that are
about sessions, and keeps up to 240 waiting. Past that it answers `busy`. What a
client types into a session that it has just asked to restart goes to the new run.

Event, from the daemon:

```json
{ "event": "session.closed", "data": { "sessionId": "s_1" } }
```

Error codes:

| Code | Meaning |
|---|---|
| `unauthorized` | Missing or wrong token, or not a member of the team |
| `unsupported_protocol` | The client and the daemon share no protocol version |
| `invalid_request` | Malformed message or bad parameters |
| `unknown_method` | The method does not exist |
| `not_found` | The session, channel, project, worktree, watch, view, task, device, file or directory does not exist |
| `spawn_failed` | The session's command could not be started |
| `already_exists` | Something is already at that path |
| `not_empty` | The directory is not empty |
| `permission_denied` | The daemon's user may not do that to the file, or the device does not let this one in, or only an app on the daemon's own machine may ask for it |
| `conflict` | The file is not at the version the client expected |
| `io_error` | The operating system failed the file operation |
| `not_a_repository` | The path is not in a git repository |
| `git_failed` | git refused, or is not installed. The message is what git said |
| `in_use` | The worktree still has sessions |
| `busy` | Too many of the client's requests are waiting. It should wait for some answers and ask again |
| `unavailable` | The device does not answer. Or the computer that keeps a team's list is not connected, or cannot read it |
| `limit_reached` | A team's list, a text in it or the number of teams or devices is as large as it may be |
| `internal` | Anything else |

## Handshake

The first message on a connection must be a `hello` request. A browser
WebSocket cannot set an `Authorization` header, so the token travels here.

```json
{
  "id": 1,
  "method": "hello",
  "params": {
    "protocol": { "min": 1, "max": 1 },
    "token": "…",
    "client": { "name": "worky-desktop", "version": "0.1.0" }
  }
}
```

```json
{
  "id": 1,
  "result": {
    "protocol": 1,
    "clientId": "c_1",
    "daemon": { "name": "workyd", "version": "0.1.0" },
    "host": { "hostname": "desk", "os": "windows" }
  }
}
```

`os` is `windows`, `linux` or `darwin`.

A daemon that has running sessions keeps running when the app is updated, so a
newer client has to work with an older daemon. The client sends the range of
versions it speaks, and the daemon answers with the highest one in that range
that it speaks too. If there is none, the error is `unsupported_protocol` and
its `data` is the daemon's own range, `{ "min": 1, "max": 1 }`.

If the token is wrong, no version is shared, the first message is not
`hello`, or no `hello` arrives within 5 seconds, the daemon answers with an
error where it can and closes the connection. Close code `4401` means
unauthorized. `4400` means a protocol violation.

The daemon sends no events before the handshake succeeds.

### What can change within a version

A daemon can be older or newer than its client and still speak the same
version. So within a version:

- Methods, events, binary frame types and fields in results and events may be
  added. What exists keeps its meaning. A client ignores what it does not know,
  and gets `unknown_method` from a daemon that is older than a method.
- Error codes may be added. A client takes one it does not know for
  `internal`. A session's `state` may get values too, to be taken for `null`.
  Every other field keeps the values this document lists.
- Optional params may be added only where it does no harm that an older daemon
  ignores them. Anything a client has to rely on becomes a method of its own.

Anything else takes a new version.

### Stopping the daemon

`daemon.stop` takes no params and answers `{}`. The daemon then ends the
programs in its sessions, as `session.close` does, and exits. The sessions are
listed again by the next one, as `exited`. An app that comes with a newer
daemon uses this to replace the one that runs. Since every program is ended, it
asks its user first when there are any.

## Sessions

A session is one process running in a PTY on the daemon's machine. It outlives
every client connection.

```json
{
  "id": "s_1",
  "name": "fix login",
  "cwd": "C:\\src\\app",
  "command": ["claude"],
  "status": "running",
  "exitCode": null,
  "cols": 120,
  "rows": 30,
  "sizeOwner": "c_1",
  "worktree": "C:\\src\\app",
  "createdAt": "2026-11-26T10:00:00Z",
  "title": "Fix the login redirect",
  "activity": "idle",
  "activityAt": "2026-11-26T10:04:12.5Z",
  "state": "waiting",
  "stateAt": "2026-11-26T10:04:10.1Z",
  "model": "claude-opus-5-6"
}
```

`status` is `running` or `exited`. An exited session stays listed, with its
output, until it is closed or restarted. `sizeOwner` is a client id or `null`.

The daemon keeps its sessions in a file. After it, or its machine, went down
they are listed again under the same ids, as `exited` and without their output.
`exitCode` is `null` for one that was still running then.

`title` is the window title the program last set, with the escape sequences
OSC 0 or OSC 2, or `""`. Agent CLIs put a summary of their task there. The
daemon reads it out of the output and passes the output on unchanged.

`activity` is `busy` while the program writes output and `idle` once it has
written nothing for 2 seconds. `activityAt` is when it last changed. An agent
that has gone idle is, as a rule, waiting for its user. The daemon knows
nothing about any one agent: it only watches for output. An exited session is
`idle`.

`state`, `stateAt` and `model` are what the program said about itself. `state`
is `working`, `waiting` when it needs an answer from its user, `done`, or
`null` when it has not said. It stands until the program says something else or
exits. `working` also goes back to `null` when the program has written nothing
for 30 seconds: it was interrupted, or has died. `stateAt` is when it last said so. `model` is `""` when it has not said.
A client should go by `state` where there is one and by `activity` otherwise.
See Reports.

`account` is the id of the account that the session's agent runs with. It is
left out for a program that has none. See Accounts.

`conversation` is the id of the conversation that the session's Claude is in, and
left out when it is not known. `session.restart` can go on with it once something
has been said in it.

`limited` is `true` when the last turn of the session's Claude ended because its
provider would not take more. As a rule its account has reached a limit, which
`account.usage` tells. It goes away when the next turn starts, and when the
agent is started again.

`readable` is `true` when `agent.open` can show the conversation of the session's
agent. `agents` are the subagents that run in it, each with `id`, `name`, `title`,
`startedAt` and, while it needs an answer, `waiting`. Both are left out otherwise.
See Agent view.

`opening` is `true` while an agent starts whose conversation can be shown once it
has one. A client can cover the terminal until `readable` comes. It should lead to
the terminal when that takes long, as the agent may ask something there.

`asleep` is `true` when the daemon has put the session's agent to sleep. That
is a Claude which has had nothing to do for a while, 30 minutes unless
`session.sleepAfter` says otherwise. Its process has ended to give its memory
back, and `status` is `exited`, while `state` and `stateAt` are what they were.
`session.restart` with `resume` wakes it, which a client does when its user
looks at the session. A Claude is left alone while something goes on in the
background or is scheduled, a client shows its terminal or its conversation, a
text was typed and not sent, a message waits for it, its account has reached a
limit, it can be reached by remote control or a channel, or its user has changed
or allowed something in it that it would not know after a restart. One that was
woken and got nothing to do rests again.

`worktree` is the `path` of the worktree that `cwd` is in, character for
character as that worktree's entry in its project has it. It is `null` when
`cwd` is in no worktree of a project. See Projects.

| Method | Params | Result |
|---|---|---|
| `session.list` | none | `{ sessions }` |
| `session.create` | `{ cwd, cols, rows, command?, task?, files?, env?, name?, account?, claudeStatusLine? }` | `{ session }` |
| `session.rename` | `{ sessionId, name }` | `{}` |
| `session.restart` | `{ sessionId, command?, account?, resume? }` | `{ session }` |
| `session.close` | `{ sessionId }` | `{}` |
| `session.sleepAfter` | `{ minutes }` | `{}` |

- `session.create` without `command` runs the user's default shell. `cwd` is
  the absolute path of a directory. When there is none the error is
  `invalid_request`. `command` is an argument vector, not a shell string. `env`
  is added to the environment a terminal would have that the daemon's user
  opened at that moment. `cols` and `rows` are the starting size. A new session
  has no size owner.
- For a direct task, send a non-empty `task` string and set `command` to
  one name advertised in `hello.taskAgents`. Omit this feature if that field
  is absent. With `task.options.v1`, the name may be followed by the built-in
  picker's model, effort and speed option pairs. The daemon adds focused
  work instructions and passes the prompt as one argument to the interactive
  CLI. The session's `command` retains the agent name and options. Process arguments, terminal output and the
  agent's own history may still contain the prompt. A direct task is an
  ordinary session with no automatic retry, isolated checkout or run record.
  Restarting launches the agent without resending the prompt.
- With `task.files.v1`, `files` go along with a direct task, whose `task` can then
  be empty. They are up to 20 absolute paths of files that the client has written
  into the directory `uploads` of `host.info`. The daemon moves them to the session
  and names them in the prompt, or gives them to the agent as pictures. Any other
  path is `invalid_request`, and one that is gone `not_found`. When nothing starts
  the files are where they were. Those that are never used are removed when the
  daemon starts.
- With the `session.answer` capability, a live direct task can ask a question
  using the same local helper. Session snapshots expose the pending
  `question` as `{id, message, waiting}`. Send `session.answer` with
  `{sessionId, decisionId, choice}` for that process. A choice must contain
  non-whitespace text and fit in 8 KiB of UTF-8, or in 1 KiB with an older
  daemon. An identical retry for the latest decision succeeds. Replaced
  questions and conflicting answers fail. Only the helper reads the reply. Process exit clears the question.
- `session.restart` runs an exited session's command again, with the same
  directory and environment, or runs `command` in its place from then on. It
  is an `invalid_request` while the process is running. Clients stay attached:
  their streams go on with a reset and then the new output. With `resume` the
  agent goes on with the session's `conversation`, with the options it was
  started with and without its prompt. That is `not_found` when the agent has the
  conversation no more.
- `session.close` ends the process if it is still running, ends every channel
  attached to the session, and deletes the session and its output. The process
  loses its terminal, as when a terminal's window is closed, and is killed
  when it is still there 2 seconds later. The answer comes when it is gone, or
  after 8 seconds if the system does not let go of it.
- `session.sleepAfter` sets how many minutes an agent rests before it is put to
  sleep, up to a week, and `0` is for never. It holds for all sessions, and is
  kept. `host.info` returns it as `sleepAfter`.
- A managed session cannot be restarted. Closing it while it runs returns
  `in_use`. Use `run.cancel` to stop the run or `task.retry` after a failure.

Every connected client receives session events. There is nothing to subscribe
to.

| Event | Data |
|---|---|
| `session.created` | `{ session }` |
| `session.updated` | `{ session }` |
| `session.closed` | `{ sessionId }` |

`session.updated` carries the whole session and is sent when its name, status,
size, size owner, worktree, title, activity, state, model or subagents change. A
title that changes many times a second is reported at most once a second. An
event can arrive before the response to `session.list`, so a client should apply
both by session id.

### Reports

A program in a session can say what it is doing, which its output alone does
not tell. It sends a `POST` to the URL in the environment variable
`WORKY_REPORT`:

```json
{ "state": "waiting", "model": "claude-opus-5-6" }
```

A field may be left out and then stays as it was. The state `none` takes
back the state and the model, for a program that ends while its session goes
on, such as an agent started from a shell. The answer is `204`,
`400` for a malformed report, or `404` when the URL is not that of a running
session. The URL holds a key that is good for reporting about this one session
and for nothing else, so the program is not given the daemon's token.

`workyd report` does the same from a command line, for the hooks that agents
offer. The variable `WORKYD` holds the path of the daemon's executable:

```sh
"$WORKYD" report -state waiting
"$WORKYD" report -state working -model @model
```

The daemon has Claude Code report by itself, when Claude is the command of a
session: which conversation it is in, whether it works, waits or is done, its
model, in `limited` that a limit ended its turn, and in `settled` that nothing is
left in the background or scheduled. For that it passes settings
of its own to that one Claude, with hooks that run `workyd report -hook`. They
come beside the user's own hooks and change none of the user's files. A Claude
that is started with `--settings` and a file, with a single word such as `auth`
or `mcp`, by another program or from a shell does not get them.

`@model` takes the value from the field `model` of the JSON object on standard
input. Nothing is sent for a field that is not there. For a Claude Code that does
not report by itself, this in `settings.json` does. `PostToolUse` is there to
go back to `working` once the user has allowed something. The test in front
leaves sessions outside Worky alone:

```json
{
  "hooks": {
    "SessionStart": [{ "hooks": [{ "type": "command", "command": "[ -z \"$WORKYD\" ] || \"$WORKYD\" report -model @model" }] }],
    "UserPromptSubmit": [{ "hooks": [{ "type": "command", "command": "[ -z \"$WORKYD\" ] || \"$WORKYD\" report -state working" }] }],
    "PostToolUse": [{ "hooks": [{ "type": "command", "command": "[ -z \"$WORKYD\" ] || \"$WORKYD\" report -state working" }] }],
    "Notification": [{ "matcher": "permission_prompt|elicitation_dialog", "hooks": [{ "type": "command", "command": "[ -z \"$WORKYD\" ] || \"$WORKYD\" report -state waiting" }] }],
    "Stop": [{ "hooks": [{ "type": "command", "command": "[ -z \"$WORKYD\" ] || \"$WORKYD\" report -state done -model @model" }] }],
    "Interrupt": [{ "hooks": [{ "type": "command", "command": "[ -z \"$WORKYD\" ] || \"$WORKYD\" report -state done" }] }],
    "SessionEnd": [{ "hooks": [{ "type": "command", "command": "[ -z \"$WORKYD\" ] || \"$WORKYD\" report -state none" }] }]
  }
}
```

## Terminal stream

For each session the daemon keeps a log of the PTY's output bytes and of the
points where the size changed. A position in the log is an **offset**. It
starts at 0 for a new session and goes up by one for every byte of output. When
a session is restarted it jumps ahead, so an offset from the run before is
never taken for one in the new run.

A client attaches to a session and receives a stream of binary frames on a
channel. It feeds that stream to its own terminal emulator. Everything the
client needs to draw the terminal arrives in that one stream, in order.

| Method | Params | Result |
|---|---|---|
| `terminal.attach` | `{ sessionId, fromOffset?, backlog? }` | `{ channel, head }` |
| `terminal.detach` | `{ channel }` | `{}` |
| `terminal.resize` | `{ channel, cols, rows }` | `{}` |

- `channel` identifies this attachment in binary frames. It is unique within
  the connection and is not reused.
- `head` is the end of the log at the moment of attaching. The client has
  caught up once it has processed output up to `head`.

### Frames

All integers are big-endian. Every frame starts with a type byte and a channel.

| Bytes | Field |
|---|---|
| 0 | frame type |
| 1 to 4 | channel, uint32 |

From the daemon:

| Type | Name | Rest of the frame |
|---|---|---|
| `0x01` | output | offset, uint64. Then raw PTY output, the first byte of which is at that offset. |
| `0x02` | reset | offset, uint64. cols, uint16. rows, uint16. |
| `0x03` | state | Bytes for the terminal emulator that are not part of the log. |
| `0x04` | resize | offset, uint64. cols, uint16. rows, uint16. |

From the client:

| Type | Name | Rest of the frame |
|---|---|---|
| `0x10` | input | Raw bytes the user typed or pasted. |
| `0x11` | reply | offset, uint64. Then bytes the client's terminal produced to answer a query. See Queries. |

How a client handles each frame:

- **reset**: discard the terminal's contents and state, set its size to `cols`
  by `rows`, and expect the log to continue from `offset`.
- **state**: write the bytes to the terminal. They put it in the state it
  should have at the reset's `offset`. State frames only come directly after a
  reset.
- **output**: write the bytes to the terminal. The next expected offset moves
  forward by the payload length.
- **resize**: set the terminal's size to `cols` by `rows`. It applies to
  output from `offset` on.

An output or state frame can end in the middle of a multi-byte character or an
escape sequence. Pass the payload to the terminal emulator as bytes. Do not
decode it to a string first.

A terminal emulator can parse bytes some time after they were written to it.
xterm.js does. Apply a reset or a resize only once the emulator has parsed the
output that came before it, or the output is laid out at the wrong size.

Any attached client may send input. Input for an exited session is dropped.

Offsets fit in a JavaScript number. A client rejects an offset above
2^53 - 1.

### Where a stream starts

Without `fromOffset`, the stream starts with a reset. `backlog` is the most
history the client wants, in bytes. The daemon starts from the oldest output it
kept, or `backlog` bytes before the end if that is later. Without `backlog` it
sends everything it kept. A stream can only start between escape sequences, at
points the daemon noted about every 64 KiB, so a client can get less history
than `backlog`, down to none, or somewhat more.

With `fromOffset`, the offset just past the last byte the client processed,
the stream continues from there with no reset. This is how a client resumes
after a reconnect, or returns to a terminal it kept. If the daemon no longer
has the log from that point, the stream starts with a reset instead.

The daemon may send a reset in the middle of a stream, for example when the
session was restarted, or when a client reads so slowly that the output it has
not received yet is no longer kept. The client handles it like any other reset. A client never has to detach
and attach again to recover.

When a reset does not start at the beginning of a run, the state frames
after it restore what the skipped output had set: terminal modes, the keypad
mode, keyboard protocol flags and the cursor style. They do not restore what
was on the screen, the colours in effect or a scroll region. For a program on
the alternate screen, the daemon therefore changes the session's size for a
moment once such a client is the size owner, which makes the program draw its
screen again. The clients see that as resize frames.

### Queries

A program can ask the terminal a question, such as where the cursor is, and
wait for the answer. A terminal emulator writes the answer as if it had been
typed. With several clients attached, or with a client replaying old output,
that would put duplicate or stale answers into the PTY.

So a client never sends such an answer as input. It sends it in a reply frame,
with the offset just past the output its terminal had processed when it
produced the answer. The daemon writes a reply to the PTY only when all of
these hold, and drops it otherwise:

- It comes from the session's size owner.
- It answers output the daemon sent live, not output it sent as backlog after
  an attach or a reset. For a client that was attached when the session was
  restarted, all output of the new run is live.
- It answers output from after the client became the size owner.

The daemon ends an output frame at each of those boundaries, so a reply's
offset always falls clearly on one side.

Some programs ask right when they start. When nobody owns the size at the start
of a run, the daemon holds back its output until a client has taken the size,
so the client that created the session can answer. That ends after a second,
when the program ends, or when it has written 1 MiB. A client should attach and
take the size right after `session.create`, and before `session.restart`.

While a session has no size owner, the daemon answers one query itself: the
primary device attributes query, because some programs wait for that answer
before they start. Any other query goes unanswered until a client owns the
size.

xterm.js reports typed input and its own answers through the same `onData`
event, with no public flag to tell them apart. A client built on it has to
separate the two itself.

### Size

A session has one size. `terminal.resize` sets it and makes the caller the
session's size owner. The size owner is also the one client whose replies the
daemon accepts. Ownership ends when that channel is detached or its
connection closes. The size stays as it was and `sizeOwner` becomes `null`.

A client should call `terminal.resize` only on behalf of its user: when they
start using the terminal, or when the layout changes while the client is the
size owner. A client that is not the size owner shows the session at the
session's size, scaled to fit, and does not resize it to match its own window.

## Paths

A path is an absolute path on the daemon's machine, written the way that
machine writes it: `C:\src\app` on Windows, `/home/me/app` elsewhere. On
Windows the daemon also accepts `/` as a separator.

To name an entry of a directory, join the directory's path and the entry's
name with `\` on Windows and `/` elsewhere. `host.os` from the handshake says
which.

The same file can be spelled in more than one way, so a client compares two
paths as strings only where this document says they match.

## Projects

A project is a git repository the daemon has been told about. The daemon
remembers its projects when it restarts. It runs `git` for this part, so git
has to be installed on its machine.

```json
{
  "id": "p_3f9a1c2b7d10",
  "name": "app",
  "path": "C:\\src\\app",
  "worktrees": [
    { "path": "C:\\src\\app", "branch": "main", "main": true, "title": "" },
    { "path": "C:\\src\\app.worktrees\\fix-login", "branch": "fix-login", "main": false, "title": "Fix the login redirect" }
  ]
}
```

`path` is the repository's main worktree, or the repository itself when it is
bare. `worktrees` lists the worktrees whose directory exists, the main one
first. `branch` is `null` when no branch is checked out. `worktrees` is empty
when the repository is not there, for example because its drive is not. When git
gives no answer in time, it stays what it was.

A worktree's `title` says what is being worked on there. It is the title set
with `worktree.rename`. Without one it is what the program of a session there
last put in its window title, less any symbols in front, and it stays when the
session is closed. Sessions that run the default shell do not count, and
neither does a title that only names the program. The title
goes with the worktree when that is removed.

`foreign` is `true` for a worktree that was made without Worky and that nobody
has worked in here, and is left out otherwise. A repository can have dozens of
them from other tools, so a client can set them apart. A worktree stops being
foreign for good when a session runs in it, when it is given a title, or with
`worktree.keep`.

| Method | Params | Result |
|---|---|---|
| `project.list` | none | `{ projects }` |
| `project.add` | `{ path }` | `{ project }` |
| `project.rename` | `{ projectId, name }` | `{}` |
| `project.remove` | `{ projectId }` | `{}` |
| `worktree.create` | `{ projectId, branch, base?, path? }` | `{ worktree }` |
| `worktree.rename` | `{ projectId, path, title }` | `{}` |
| `worktree.keep` | `{ projectId, path }` | `{}` |
| `worktree.remove` | `{ projectId, path, force? }` | `{}` |

- `project.add` takes any directory inside a repository. Adding a repository
  the daemon already has returns the existing project. A new project is named
  after its directory.
- `project.remove` makes the daemon forget the project. Nothing on disk
  changes and the project's sessions keep running.
- `worktree.create` adds a worktree with `branch` checked out. A branch that
  does not exist yet is created from `base`, which names a commit. Without
  `base` it is created from the branch of that name on a remote, if exactly
  one remote has it, and otherwise from the commit the main worktree is on.
  It follows the branch on the remote, also when `base` names that, such as
  `origin/fix` for `fix`. On Windows and macOS it is `already_exists` when a
  branch, or a folder in its name, differs from another only in upper and lower
  case: git would keep both in one file there.
  Without `path` the daemon picks a directory next to the project: its `path`
  with `.worktrees` added, then a directory named after the branch.
- `worktree.rename` sets the worktree's title. Neither its directory nor its
  branch changes. An empty `title` goes back to what the sessions say.
- `worktree.keep` says that the user works in a `foreign` worktree. It does
  nothing for another one.
- `worktree.remove` deletes the worktree's directory and git's record of it.
  The branch stays, and so does what links in the directory lead to. It fails
  with `in_use` while a session's `worktree` is this one, or while another
  worktree is inside. Without `force` it fails when something would be lost:
  changes that are not committed, commits that are on no branch, or commits in a
  submodule that were not pushed. The main worktree cannot be removed.

Every connected client receives project events.

| Event | Data |
|---|---|
| `project.added` | `{ project }` |
| `project.updated` | `{ project }` |
| `project.removed` | `{ projectId }` |

`project.updated` carries the whole project and is sent when its name, its
worktrees or their titles change. That includes changes made outside Worky, such as an agent
that adds a worktree or switches branch in a terminal.

## Files

A client can read and change any file the daemon's user can. The token
already lets it run any command, so limiting paths would protect nothing.

| Method | Params | Result |
|---|---|---|
| `fs.roots` | none | `{ roots, home }` |
| `fs.list` | `{ path }` | `{ path, entries, truncated }` |
| `fs.stat` | `{ path }` | `{ path, type, link, size, mtime, version }` |
| `fs.read` | `{ path, offset?, length? }` | `{ data, size, version }` |
| `fs.write` | `{ path, data, expect?, exclusive?, append? }` | `{ size, version }` |
| `fs.mkdir` | `{ path }` | `{}` |
| `fs.rename` | `{ from, to }` | `{}` |
| `fs.remove` | `{ path, recursive? }` | `{}` |
| `fs.watch` | `{ path }` | `{ watch }` |
| `fs.unwatch` | `{ watch }` | `{}` |

- `fs.roots` gives the places to start browsing from: `roots` is the drives
  on Windows and `/` elsewhere, and `home` is the home directory of the
  daemon's user.
- `fs.list` gives a directory's entries, sorted by name. An entry is
  `{ name, type, link }`. `type` is `file`, `dir` or `other`. `link` is true
  for a symbolic link or a Windows junction, and `type` is then what it leads
  to, or `other` when it leads nowhere. A directory that holds a Git
  checkout also has `repo: true`, and `branch` when it is on one. Older
  daemons leave both out. `truncated` is true when the directory has more
  entries than fit in one message.
- `fs.list` and `fs.stat` return `path` as the daemon spells it, with
  repeated and trailing separators gone.
- `fs.stat` follows a link. `mtime` is RFC 3339, UTC.
- `fs.mkdir` creates a directory and any parents it lacks.
- `fs.rename` moves a file or a directory. It fails with `already_exists`
  when something else is at `to`.
- `fs.remove` deletes for good. A directory that is not empty needs
  `recursive`, and is `not_empty` without it. A link is deleted, not what it leads to.

### File contents

`data` is base64 of the file's bytes. The daemon does not look at the
encoding or the line endings. One call carries at most 512 KiB of content.

`version` is an opaque string that changes when the file's content does. It
comes from the file's size and modification time, so it can miss a write that
keeps the size on a file system with coarse timestamps.

`fs.read` returns the bytes from `offset`, at most `length` of them and at
most 512 KiB, with the file's whole `size`. To read a longer file, call again
from where the last call ended until `size` is reached. If `version` differs
between two calls the file changed in between, and the client starts over.

`fs.write` replaces the file's contents, and creates the file if it is not
there. It writes into the existing file, so a link stays a link and the
file's permissions stay as they were. The directory has to exist.

- With `expect`, the write happens only if the file is at that version. The
  error is `conflict` if it is at another one and `not_found` if it is gone.
  This is how an editor avoids overwriting what an agent wrote meanwhile.
- With `exclusive`, the write happens only if nothing is at `path`. The error
  is `already_exists` otherwise.
- With `append`, `data` is added to the end. To save more than fits in one
  call, write the first part without `append` and the rest with it, each
  time passing the `version` the last call returned as `expect`.

### Watching

`fs.watch` watches the entries directly inside one directory, not the
directories below it. `watch` identifies it. It is unique within the
connection, and the watch ends with the connection.

A client watches the directories it shows and the directories of the files it
has open. To follow one file it watches the file's directory and looks for the
file's name.

| Event | Data |
|---|---|
| `fs.changed` | `{ watch, names?, ended? }` |

Only the connection that asked receives it. The daemon collects changes for a
moment and reports them together.

- `names` lists the entries that were created, deleted, renamed or written
  to. Without `names`, the daemon cannot say which: the client should list
  the directory again and check every file it follows there.
- `ended` is true when the directory itself was deleted or moved, also by a
  rename of a directory above it. The watch reports nothing after that.

Some file systems tell the daemon nothing, network mounts among them. The
daemon looks at every watched directory every few seconds, so there it still
reports entries that came or went, late and without `names`. It does not
notice that a file's content changed.

An event says a name may have changed, not how. The client finds out by
listing the directory or by comparing a file's `version`.

### Searching

| Method | Params | Result |
|---|---|---|
| `fs.search` | `{ root, query, kind, caseSensitive?, limit? }` | `{ files?, matches?, truncated }` |

`fs.search` looks through the files under the directory `root` for the plain
text `query`. It is not a pattern.

- With `kind` `name` it returns the paths that contain `query`, in `files`.
  A match in the file's own name comes before one in a directory's name.
- With `kind` `content` it returns the lines that contain it, in `matches`.
  Files over 1 MiB and binary files are skipped.
- Inside a repository the files git ignores are left out. Elsewhere a few
  directories that are always large, such as `node_modules`, are, and only the
  first 50,000 files are looked through.
- `files` and `matches` are missing when nothing was found.
- Case is ignored unless `caseSensitive` is set.
- `truncated` is true when there was more than `limit`, which defaults to 200
  names or 500 lines and is at most 2000, or when not every file was looked
  through.

A match is `{ path, line, text, start, end }`. Paths in a search result are
relative to `root` and use forward slashes on every system. `line` counts from
1. `text` is the line, cut to a window around the match when it is long.
`start` and `end` say where the match is in `text`, counted in UTF-16 code
units, which is how a JavaScript string counts.

A search stops when the connection that asked for it closes.

### Finding folders

An optional extension, for adding a project without knowing its path. Its
methods are among the `capabilities` in `hello`.

| Method | Params | Result |
|---|---|---|
| `folder.recent` | `{ also? }` | `{ folders, truncated }` |
| `folder.find` | `{ find, query }` | `{ folders, truncated }` |
| `folder.scan` | `{ path }` | `{ folders, truncated }` |
| `folder.stop` | none | `{}` |

A folder is `{ path, repo, branch, at? }`. `repo` is true for a checkout of Git,
and `branch` is the one that is checked out, or `""` when there is none or it is
not known.

- `folder.recent` returns the folders that were worked in, the latest first.
  Agents remember them: the daemon reads the names of these folders in Claude's
  `.claude.json` and Codex's `config.toml`, and nothing else of what they keep.
  `also` has up to 64 paths that the client remembers itself. A folder in a
  repository counts as the repository, and so does a linked worktree. What is
  gone, temporary or in a project already is left out. `at` is about when
  something last happened in the folder.
- `folder.find` looks for folders by name, in the user's home first and then on
  the other disks of the machine. Every word of `query` has to be in the name.
  Case does not count. `find` is a number of the client's own. While the search
  goes on, `folder.found` events with that number and `folders` say what the best
  ones are so far. Each takes the place of the one before, and the result that of
  the last. There are up to 60.
- `folder.scan` returns the repositories below `path`, up to 200, sorted by path.
- `folder.stop` ends the search that goes on, if any.

A client has one search at a time. Another `folder.find` or `folder.scan` ends
the one before, which then returns what it has, and so does the end of the
connection. A search takes up to 10 seconds, a scan 5, and they go 10 and 5
levels deep. `truncated` is true when they were ended, ran out of time or found
more than they return.

None of this leaves the machine. Links and junctions are not followed, and
drives and mounts of other computers are left out, as are folders a cloud service
has not fetched yet. Where the `.git` of a folder is a file that points to such a
place, it is not followed, and `branch` is `""`. Hidden folders, those of the
system and those of package managers are not gone into, and neither are
repositories.

## Git

What git says about a worktree, and the few commands an app needs to look
through an agent's work, turn it into a commit and send it on. `path` is any
directory inside a worktree. It does not have to belong to a project.

A git command that only looks is given up after 15 seconds, and one that
changes something or talks to a remote after 10 to 15 minutes. The error is
`git_failed`.

| Method | Params | Result |
|---|---|---|
| `git.status` | `{ path }` | status |
| `git.stage` | `{ path, files }` | `{}` |
| `git.unstage` | `{ path, files }` | `{}` |
| `git.commit` | `{ path, message }` | `{ head }` |
| `git.diff` | `{ path, file, origPath?, staged? }` | `{ patch, binary, truncated }` |
| `git.discard` | `{ path, files }` | `{}` |
| `git.branches` | `{ path }` | `{ branches, truncated }` |
| `git.fetch` | `{ path }` | `{}` |
| `git.pull` | `{ path }` | `{}` |
| `git.push` | `{ path }` | `{}` |
| `git.watch` | `{ path }` | `{ watch }` |
| `git.unwatch` | `{ watch }` | `{}` |

```json
{
  "root": "C:\\src\\app.worktrees\\fix-login",
  "branch": "fix-login",
  "head": "3f2a9c1e…",
  "upstream": "origin/fix-login",
  "ahead": 2,
  "behind": 0,
  "files": [
    { "path": "src/login.ts", "index": ".", "worktree": "M", "added": 18, "removed": 4 }
  ],
  "truncated": false
}
```

- `root` is the worktree `path` is in. `branch` is `null` when no branch is
  checked out. `head` is `""` in a repository with no commit yet. `upstream`
  is `null` when the branch follows none, and `ahead` and `behind` are then 0.
- A file's `path` is relative to `root` and uses forward slashes. `index` and
  `worktree` are git's own status letters for the staged and the unstaged
  side: `M`, `A`, `D`, `R`, `C`, `U`, `T` when a file became a link or the
  other way round, `.` for unchanged, and `?` on both for a file git does not
  track. A renamed file also has `origPath`.
- `added` and `removed` count lines against HEAD, staged and unstaged
  together. Both are 0 for a binary file.
- `truncated` is true when there were more files than fit in one message. The
  ones git does not track are left out first.
- `files` in `git.stage`, `git.unstage` and `git.discard`, and `file` and
  `origPath` in `git.diff`, are relative to the worktree's root, as
  `git.status` gives them. They are names, not patterns.
- `git.commit` commits what is staged, with the identity and the hooks git is
  set up with on that machine. An empty message is an `invalid_request`.

### Looking through changes

`git.diff` gives the changes on one side of one file as a patch in git's own
format: with `staged` those between HEAD and the index, and otherwise those
between the index and the file. For a renamed file, `origPath` makes it a
rename rather than a new file. A file git does not track comes as all new. A
file with conflicts comes as git's combined diff.

`patch` is base64, because the daemon does not look at the file's encoding. It
is empty when that side has no change, and holds at most 512 KiB. `truncated`
is true when there was more. `binary` is true when git takes the file for
binary, and the patch then only says so.

`git.discard` throws away what is not staged in `files`. A file git tracks
goes back to what is in the index, and one it does not track is deleted. It
cannot be undone, so a client asks its user first. A directory or an ignored
file in `files` is an error, and then no file is deleted.

### Branches and remotes

`git.branches` lists the branches of the repository, the one committed to last
first and at most 1000. `path` may also be a bare repository.

```json
{
  "branches": [
    { "name": "fix-login", "remote": false, "committedAt": "2026-11-26T10:00:00+09:00", "worktree": "C:\\src\\app.worktrees\\fix-login" },
    { "name": "origin/main", "remote": true, "committedAt": "2026-11-25T18:30:00+09:00", "worktree": null }
  ],
  "truncated": false
}
```

`remote` is true for git's copy of a branch on a remote. `worktree` is the one
that has the branch checked out, and `null` when there is none or its
directory is missing. `worktree.create` cannot check it out again,
but it takes any `name` as its `base`.

- `git.fetch` brings the copies of the remote's branches up to date, and with
  them `behind` in `git.status`.
- `git.pull` fetches and moves the branch forward. It fails with `git_failed`
  when that would take a merge or a rebase, which is left to the user.
- `git.push` sends the branch's commits to its upstream, never by force and
  whatever `push.default` says. A branch without an upstream gets one of its
  own name, on the remote in `remote.pushDefault`, the only remote, or
  `origin`. A branch that follows one of another name, such as `origin/main`,
  is not pushed: the error is `git_failed`.

These three use the credentials git is set up with on the daemon's machine.
Nothing is asked for: without a stored password, an unlocked key or a known
host key they fail.

### Following changes

`git.watch` tells the client when `git.status` or the content of a changed file
has something new to say. `watch` is unique within the connection, over
`fs.watch` too, and ends with it.

| Event | Data |
|---|---|
| `git.changed` | `{ watch }` |

Only the connection that asked receives it. The client then asks for what it
shows. The daemon looks every few seconds while a session in the worktree puts
out something, after a client changed files or ran a git command, and every 15
seconds otherwise. So a change made by another program can take that long to be
reported. A client should watch only what it shows, and end the watch when its
window is not in use.

## Accounts

An agent can be signed in to several accounts at a time, and every session can
use another one. A daemon that offers this has the methods below in the
`capabilities` of `hello`. The agents with accounts are `claude`, which is
Claude Code, and `codex`.

```json
{
  "id": "a_5f0c2b1e9d3a4871",
  "agent": "claude",
  "name": "Work",
  "own": false,
  "state": "signed_in",
  "email": "someone@example.com",
  "organization": "Example",
  "plan": "max",
  "signIn": ["claude", "auth", "login"]
}
```

`own` is set for the login the agent has outside Worky too. It is always in the
list, its id is the name of the agent, and it can be neither renamed nor
removed. `state` is `signed_in`, `signed_out`, or `unknown` until the agent has
been asked and when it gave no answer. `email`, `organization` and `plan` are
what the agent says, each `""` when it does not. After a login has ended they
stay, to tell whose it was.

| Method | Params | Result |
|---|---|---|
| `account.list` | `{ check? }` | `{ accounts, defaults, projects }` |
| `account.add` | `{ agent, name? }` | `{ account }` |
| `account.rename` | `{ accountId, name }` | `{}` |
| `account.remove` | `{ accountId, force? }` | `{}` |
| `account.setDefault` | `{ agent, accountId?, projectId? }` | `{}` |
| `account.usage` | `{ accountId }` | `{ primary, secondary, at }` |
| `session.move` | `{ sessionId, account, force? }` | `{ session }` |

- `account.list` answers with what is known. The agents are asked about the
  accounts they have not been asked about since the daemon started, or about all
  with `check`. That runs them for a moment each. What they say comes with
  `account.changed`, which has the same data as this result and is sent to every
  client after any change.
- `account.add` makes an account that nobody is signed in to. To sign in, start
  a session with `signIn` as its `command` and the id as its `account`, and show
  it: the agent does the rest with its user, in the terminal and the browser.
  The daemon asks the agent again when that session ends.
- `account.remove` signs out and forgets the account and its settings. It is
  `in_use` while a session has it as its `account`. It is `not_empty` when only
  this account has something that the user may want to keep, such as instructions
  written for it. The message says where that is, and `force` removes it as well.
  Defaults that name the account are dropped.
- `account.setDefault` says which account a session gets that names none, in one
  project or, without `projectId`, everywhere. Without `accountId` the default
  is dropped. `defaults` has the ones for everywhere, by agent, and `projects`
  has those of projects, by the project's id and then by agent.

- `account.usage` tells how much of its limits an account has used. `primary` is
  the one for some hours and `secondary` the one for the week, each `null` when it
  is not known, with `usedPercent` and, where known, `windowDurationMins` and
  `resetsAt`, a Unix time in seconds. `at` is when that was so, or `null` when
  nothing is known. Codex is asked at that moment, and asks its provider. Claude
  is not: it says so while it works in a session that was created with
  `claudeStatusLine`. What it said last can be old, so show `at`, and nothing for
  a window whose `resetsAt` has passed.
- `session.move` has a session go on with its conversation in another account.
  The daemon ends the Claude in it, the same way as `session.close` does, and
  starts one that resumes the conversation with the options of the one before.
  The session keeps its id, its name and its clients. Before the first message
  there is nothing to resume, and Claude starts anew. Claude may ask in the
  terminal whether to go on with the other account.

  Without `force` it is `busy` while the agent works or waits for an answer, and
  a `conflict` when text was typed and not sent, which would be lost. The daemon
  tells that from the keys, so it can be mistaken.

  It is an `invalid_request` when the conversation is not known, when nobody is
  signed in to the account, when a prompt on the command line cannot be told from
  the value of an option, and for Codex, which goes on with a conversation only
  in the account that began it. It is `not_found` when the conversation is not
  saved. In all these cases the Claude there is goes on.

The account of a session is the one in `account` of `session.create`, else the
default of the project that `cwd` is in, else the default for everywhere, else
the agent's own login. An id that is not an account of the agent is an
`invalid_request`, and `not_found` when there is no such account. The session
keeps its account when it is restarted, also when a default has changed since.
`session.restart` takes another one in `account`. A session whose account is
gone does not start again without that: it never falls back to another login.
Workers of a run get the default of their project.

A program that is no agent, such as a shell, is given the defaults of both
agents, so that an agent started by hand uses them too. Its session has no
`account` unless one was named. When `session.restart` runs another program in
`command`, the account is chosen anew.

What the daemon does for this is run the agent with a directory of its own for
the account, in `CLAUDE_CONFIG_DIR` or `CODEX_HOME`. Only the login and the
agent's own records are separate. Conversations, skills, commands and the like
are links to the user's own directory, and one that is made in the account is
there as well. Settings are copies, with what they hold for MCP servers. They
follow the user's own except for what was changed in the account, and leave out
what says how to sign in. The daemon does not look at the agents' logins.

Variables that would win over the account's login, such as `ANTHROPIC_API_KEY`,
are not passed on to an agent, or to any program whose session names an account.
In a shell without one they stay, and win.

## Teams

A team is a list of things to do that several people share. The daemon of one
member, the **host**, keeps the list. The daemons of the others connect to it
and have a copy. An app only ever talks to its own daemon. A daemon that offers
this has the methods below in the `capabilities` of `hello`.

```json
{
  "id": "t_K4QF7ZP2M9XW3R5T",
  "name": "app",
  "repo": "github.com/owner/app",
  "projectId": "p_1",
  "host": false,
  "status": "open",
  "me": "0Yk…",
  "online": ["0Yk…", "x9A…"],
  "pending": [],
  "epoch": 5120934417702143,
  "rev": 42,
  "size": 18022,
  "limit": 786432
}
```

`host` says that this daemon keeps the list. `status` is `open` while the list
can be changed, `connecting` at first, `offline` while the host does not answer,
`removed` when it does not know this device any more, and `damaged` when this
daemon cannot read the list it keeps. `hostSeenAt` is there once a connection to
the host was lost, and says when that was last. `projectId` is found by the address of
the `origin` remote, and is `""` when no project has it. A member's id is the
fingerprint of its daemon's key.

| Method | Params | Result |
|---|---|---|
| `team.list` | `{ check? }` | `{ teams }`. With `check`, hosts that did not answer are tried again now |
| `team.get` | `{ teamId, epoch, since }` | a delta |
| `team.create` | `{ name, projectId?, as? }` | `{ team }` |
| `team.invite` | `{ teamId, renew? }` | `{ link, expiresAt }` |
| `team.join` | `{ link, as?, force? }` | `{ team }` |
| `team.leave` | `{ teamId }` | `{}`. When the host leaves, the team ends |
| `team.removeMember` | `{ teamId, memberId }` | `{}` |
| `team.link` | `{ teamId, projectId }` | `{}` |
| `team.do` | `{ teamId, command }` | `{ queued }` |
| `team.discard` | `{ teamId, commandId }` | `{}` |
| `team.host` | `{ teamId }` | `{ team }` |

The events are `team.changed` with `{ team }` and `team.removed` with
`{ teamId }`. Neither carries the list. A client that shows it calls `team.get`
when `epoch` or `rev` differ from what it has.

### The list

A delta takes a list from one revision to another:

```json
{ "epoch": 5120934417702143, "rev": 43, "reset": false, "items": [], "removed": [], "members": [], "left": [] }
```

`items` and `members` are whole and replace what has the same id. `removed` and
`left` are ids. With `reset` the delta is the whole list. That is the answer to
another `epoch`, to a revision that is too old, and to `0`.

`team.do` takes `{ id, kind, … }`. The client makes the `id`, of 8 to 64 letters,
digits, `-` and `_`. Sending a command again under the same id is safe, and is
what to do when an answer was lost.

| `kind` | Takes | |
|---|---|---|
| `add` | `title`, `body?` | The item gets the id of the command |
| `edit` | `itemId`, `title`, `body?`, `expect` | `conflict` unless `expect` is the item's `textRev` |
| `claim` | `itemId`, `branch?`, `force?` | `conflict` when another member has it. The first to arrive gets it |
| `release` | `itemId` | |
| `done` | `itemId`, `force?` | |
| `reopen` | `itemId` | |
| `note` | `itemId`, `text` | |
| `remove` | `itemId`, `force?` | |

While the host is away, `add`, `note`, `done` and `release` without `force` are
kept in `pending`, on disk, and handed in when it is back, in their order. The
others need the host and answer `unavailable`. One that the host then refuses
stays in `pending` with an `error` until `team.discard`.

A list holds 500 items that are not done, the last 100 that are, 20 notes for
each, 32 members and 768 KiB in all. What was done longest ago makes way. A
member that sends more than 64 commands at once has them carried out at five a
second.

### Joining, and another host

An invitation is good for 7 days or until `renew`, for as many as use it.
Removing a member ends it. The link names the host's key and the ways to reach
it, so it leads to that computer and no other.

When a host does not come back, `team.host` has a member keep the list from its
copy. The others then `team.join` with a link from the new host. They are known
by their keys, and what they have in `pending` is handed in there. The old host
joins the same way, with `force`, and its own list is put aside. No daemon takes
over by itself: two hosts would be two lists.

### Between the daemons

What the daemons say to each other is not part of this protocol. They use TLS
1.3 with a key for each daemon, on the port that [devices](#devices) use as well.
A way to a host is written as `tcp://address:port`, or as `relay://name` for a
relay at which it waits. A daemon ignores the kinds it does not know. A relay
passes on the encrypted bytes and can neither read a list nor pass for a host.

## Devices

A device is another computer of the same user. The app talks to its own daemon
only, and that one connects to the daemons of the others. A daemon that offers
this has the methods below in the `capabilities` of `hello`, but only for a client
on its own machine. To any other they answer `permission_denied`: a device that
was let in can neither let in others nor get to the ones this daemon knows.

There are two lists. `known` has the devices this daemon connects to. `allowed`
has those that may connect to it, and then have everything the token gives.

```json
{
  "known": [
    { "id": "0Yk…", "name": "Studio", "os": "windows", "addedAt": "2030-01-01T09:00:00Z", "seenAt": "2030-01-02T09:00:00Z", "connected": true }
  ],
  "allowed": [],
  "linkUntil": "",
  "relay": { "names": ["relay.example.com"], "state": "connected" }
}
```

`id` is the fingerprint of the key of the device's daemon. `connected` says that
there is a connection at the moment, and `seenAt` about when there last was one.
`os` is missing when the device has not said it. `linkUntil` is when the link that
is good at the moment ends, or `""`. `relayed` is there, and `true`, for a device
that is connected through a relay.

`relay` is about the relays at which this daemon waits for devices, and members of
its teams, that are in no network with it. They are Worky's own, unless the daemon
was started with others. The `state` is `connected` while it waits at one of them at
least, `connecting`, `idle` while nobody may come in, for whom to wait, or `off`.
`set` is there, and `true`, when that comes from the `-relay` of the daemon. A daemon
without `device.setRelay` leaves out `relay`.

| Method | Params | Result |
|---|---|---|
| `device.list` | none | both lists |
| `device.link` | none | `{ link, expiresAt, qr }` |
| `device.unlink` | `{ link }` | `{}` |
| `device.connect` | `{ link }` | `{ device }` |
| `device.rename` | `{ deviceId, side, name }` | `{}` |
| `device.remove` | `{ deviceId, side }` | `{}` |
| `device.setRelay` | `{ on }` | `{}` |

- `device.link` makes a link that lets one device in, once, within ten minutes.
  The one before ends with it. `expiresAt` is what `linkUntil` says for as long as
  this link is the good one. `qr` is the link as a QR code: a text for each row,
  with `1` for a dark module and `0` for a light one. It needs a margin of four
  light modules. A link has at most 300 characters.
- `device.unlink` ends that link, and no other.
- `device.connect` uses a link of another device, which is on the list `known`
  from then on. Using the link of one that is there already lets this one in
  again, and says where that device is now.
- `side` is `known` or `allowed`. A name is for this machine only.
- `device.remove` ends the connections with the device at once. On the side
  `allowed` it also ends the link that is open.
- `device.setRelay` has this daemon wait at its relays, or not any more. Who is
  connected through one is cut off with it. When it is turned on, all who are
  connected have to connect again, which tells them of the relays. It is a
  `conflict` when `set` is `true`.

| Event | Data |
|---|---|
| `device.changed` | both lists, as in `device.list` |
| `device.joined` | `{ device }`, when a device has used the link. It comes before the `device.changed` in which the link is gone |

What went wrong with a link or a device can be told by the code of the error:

| Code | Meaning |
|---|---|
| `invalid_request` | It is no link to a device, or the link of this very one |
| `permission_denied` | The link was used, or has ended, or the device does not let this one in any more. The `message` says which |
| `unavailable` | The device does not answer, or another one does at its address |
| `unsupported_protocol` | The workyd of the device is too old, or the link is from a newer Worky |

### The connection to a device

`GET /v1/devices/<id>/ws` is a WebSocket to a device on the list `known`. It
takes clients on the daemon's own machine, and checks the origin as `/v1/ws` does.
The client begins with `hello`, with the token of **its own** daemon. When that is
right, the daemon connects to the device, and passes on every message as it is,
both ways, from the `hello` on, without the token. So everything in this document
goes for the other machine then, and terminal output arrives as the same bytes.
A client that does not read makes the device wait. Nothing is stored in between.

When the device cannot be reached, the answer to `hello` is one of the errors
above, and the connection ends. A client tries again after `unavailable`. The
others do not change by themselves. A connection that is lost later ends with
the close code `1001`.

## Agent view

An app can draw what an agent does itself, answer what it asks and send it
messages. The agent still runs as its own program in the session's terminal, and
the terminal shows everything that this does not. A daemon that offers it has the
methods below in the `capabilities` of `hello`.

Nothing here is about one agent. A session has `readable` when the daemon
understands its agent and knows the conversation, which can take a moment after
the start. While the agent asks whether to trust a folder it has only that ask.
Without it a client shows the terminal. `status.can` says what works in a session.
A client offers nothing else, and is refused with `invalid_request` when it asks.
Methods that no agent of the daemon has are missing in `capabilities`.

Codex is understood from version 0.180.0 on. The daemon then starts it in two
parts: a server, `codex app-server`, and the terminal that shows it. When the
server does not start, lacks something or gets options that it does not take, Codex
runs as one program and the session has its terminal only. `readable` goes away when
Codex ends, since its server has the conversation. A server that ends by itself is
started again, and the turn that it cut off has an `error` step. When it does not come
back, `readable` goes away as well, and the terminal is what is left.

Claude Code is understood from version 2.1.340 on. It is not when it cannot call the
daemon by itself: with `allowedHttpHookUrls` or a sandbox in its settings, or with a
proxy that `NO_PROXY` does not keep the daemon's address from.

| Method | Params | Result |
|---|---|---|
| `agent.subscribe` | none | `{}` |
| `agent.open` | `{ sessionId, agentId?, limit? }` | `{ view, status?, steps, tasks?, before?, files? }` |
| `agent.more` | `{ view, before, limit? }` | `{ steps, before? }` |
| `agent.close` | `{ view }` | `{}` |
| `agent.read` | `{ sessionId, ref }` | `{ text, next? }` |
| `agent.picture` | `{ sessionId, ref }` | `{ path }` |
| `agent.follow` | `{ view, id }` | output |
| `agent.unfollow` | `{ view, id }` | `{}` |
| `agent.answer` | `{ sessionId, askId, choice?, text?, answers? }` | `{}` |
| `agent.handBack` | `{ sessionId, askId? }` | `{}` |
| `agent.send` | `{ sessionId, id, text, files?, now?, clear? }` | `{ queued }` |
| `agent.takeBack` | `{ sessionId, id }` | `{ text, files }` |
| `agent.interrupt` | `{ sessionId, turn }` | `{}` |
| `agent.setMode` | `{ sessionId, mode }` | `{}` |
| `agent.setModel` | `{ sessionId, model, effort? }` | `{}` |
| `agent.commands` | `{ sessionId }` | `{ commands }` |
| `agent.context` | `{ sessionId }` | `{ tokens, window, parts }` |

| Event | Data |
|---|---|
| `agent.changed` | `{ view, reset?, status?, steps?, append?, tasks?, gone?, before? }` |
| `agent.output` | output |

See [TypeScript](src/agent.ts) and
[Go](../../daemon/internal/protocol/agent.go) for the complete shapes. New values
can come within this version for the `kind` of a step and of an ask, the `type`
of a tool and of a task, `doing` and `can`. A client shows a step or a tool that
it does not know by its title, its texts and its `what`, and an ask as one that
only the terminal can answer.

### Following a conversation

`agent.open` gives the last steps of a conversation, and `agent.changed` what
becomes of them. Only the connection that asked receives it, never before the
response, and at most ten times a second for a view. A view ends with
`agent.close`, with the connection and with the session. A connection has at most
16. The daemon reads nothing for a conversation without a view, so a client closes
the ones it does not show.

```json
{ "event": "agent.changed", "data": {
  "view": 3,
  "steps": [
    { "id": "toolu_01A", "pos": 8120.5, "kind": "tool", "state": "done", "at": "2026-12-30T15:41:05Z", "ms": 300,
      "tool": { "name": "Bash", "type": "command", "what": "git log --oneline -3", "exitCode": 0,
        "input": { "text": "git log --oneline -3", "lines": 1 },
        "output": { "text": "8e1f0c2 …", "lines": 3 } } }
  ],
  "append": [{ "id": "m_5b2a", "text": "Two places call it.\n" }]
} }
```

- Steps are shown by their `pos`. In an event a step is new, or takes the place of
  the one with the same `id`, and so do tasks. `append` comes after `steps` and
  adds to the `text` of a step. Text that is being written comes in pieces of
  whole lines, or smaller ones where the agent gives them.
- `gone` has ids of steps and tasks that are no more. With `reset` the event is
  everything, as from `agent.open`: the agent began or went back to another
  conversation. After a lost connection a client opens the view again.
- `limit` is 60 steps when it is left out and at most 200. There are fewer when
  they would make a message of more than 256 KiB. `before` leads to older steps, also
  to those from before the conversation was compacted. It is opaque.
- A text has the start of what there is: the first 16 KiB, for what the agent
  says 64 KiB, for `input` and `output` 4 KiB, and for `patch` 32 KiB. While it is
  being written it stops there, and is whole again once the step is done.
  `lines` counts all of it. `more` is there
  when something was cut, and `agent.read` gives the whole in parts of up to
  256 KiB: call it with `more` and then with each `next`. It is `not_found` when
  the conversation is gone.
- When one step changes several files, each part of its `patch` begins with the lines
  `---` and `+++` that name the file, and there is no `path`.
- A step with `quiet` is there for a client that shows everything, such as a hook
  that had nothing to say.
- `thinking` often has no text, since agents keep it to themselves. `ms` is there.
- `images` counts the pictures of a prompt. `pictures` has the ones that can be shown,
  each with a `ref` and its media `type`, which is PNG, JPEG, GIF or WebP. A tool has
  `pictures` for what it gave the agent to see, and `[image]` in its `output` in the
  place of each. `agent.picture` answers with the `path` of a file for `fs.read`. A
  picture that is only in the conversation is written into the directory of the session
  for that, and removed with it. The daemon never fetches one from an address.

With `agentId`, the id of a task of the type `agent`, the view is of that
subagent's own conversation and has steps alone.

`tasks` are the subagents and the commands in the background: those that run and
the last 20 that ended. `agents` in a session has the subagents that run, for
clients that show no conversation. It changes when one starts, ends, asks or has
its answer, and comes with `session.updated`. `name` is made of the subagent's
kind and the first four characters of its id, or more of them where two would be
the same, and stays as it is.

`agent.follow` gives the output of a command: of a step while it runs, or of a task
of the type `command`, also when that has ended. The result has the last 4 KiB, and
`more` for `agent.read` to give all of it. `agent.output` has what comes after. With
`skipped` something in front was left out, because there was too much of it. A step
says nothing until the daemon has found where its output goes, and nothing at all
when two commands began at the same moment and cannot be told apart. When it is
done, it has its output itself.

### Questions

`status.asks` is what the agent and its subagents wait for, the oldest first.
Several can be open at a time, and be answered in any order.

```json
{ "id": "q_91c2", "kind": "permission", "at": "2026-12-30T15:42:10Z", "here": true, "stepId": "toolu_01B",
  "tool": { "name": "Bash", "type": "command", "what": "pnpm test auth", "input": { "text": "pnpm test auth", "lines": 1 } },
  "choices": [
    { "id": "1", "decision": "allow" },
    { "id": "2", "decision": "allow", "rule": "pnpm test *", "scope": "project" },
    { "id": "3", "decision": "deny", "reply": true }
  ] }
```

- `agent.answer` names the ask. The daemon ties the id to the one request that the
  agent's program made, so an answer cannot reach another. It is a `conflict` when
  the ask is not open any more, for example because it was answered in the
  terminal. The same answer again succeeds. Neither the daemon nor a client answers
  by itself.
- A `permission` and a `plan` take the `id` of a choice, and a `text` when the
  choice has `reply`. A `question` takes `answers` for all of `questions`, each with
  the ids of the chosen options, or a `text` where `other` is set.
- An ask without `here` can only be answered in the terminal. One of a subagent can
  stay open after a yes there until the tool is through, since nothing tells of it
  before. Messages get through meanwhile.
- A `trust` comes before the agent's program starts, in a directory that its user has
  not decided about, which is the `text`. It takes the `id` of a choice. The one with a
  `rule` has the agent remember that the directory is trusted. The other one with `allow`
  starts the agent without that, so that it leaves out what the directory brings along
  to run. With `deny` the program does not start, and the session ends. Until there is an
  answer the session is `running`, `readable` and `waiting`, `status.can` is empty, and
  the terminal shows the same question and takes an answer too. With Claude Code there is
  no choice between the two, and the daemon reads the question off the terminal. When it
  does not know it there, as with another version, only the terminal asks.
- With `optional` the agent goes on without an answer, and messages can be sent
  meanwhile.
- With some agents, an ask that was answered here can stay open in the terminal. An
  answer there has no effect then.
- An ask can appear while its user types. A client takes no key for an answer that
  was pressed for something else, such as the Enter of a message.

An agent's program can wait for the answer from here before it shows anything in
the terminal. So the daemon keeps asks open only while a client is connected that
can answer: one that has called `agent.subscribe`. When the last of them is gone it
leaves the asks to the terminal, and they lose `here`. `agent.handBack` does so for
one ask, or all of a session. A client calls it when its user goes to the terminal.
Codex asks in both places at the same time, so there nothing is handed back and `here`
stays.

### Messages

`agent.send` sends a message as if it was typed in the terminal. The client makes
the `id`, of 8 to 64 letters, digits, `-` and `_`. Sending a message again under the
same id is safe, and is what to do when an answer was lost. The messages of a client
to a session keep their order. `text` is at most 64 KiB.

- While the agent works, the message waits in `status.queue` until the turn is
  over, and `agent.takeBack` takes it out again. With `now` the agent gets it at once and
  reads it at its next step. It is then `fixed`, like one that was typed in the
  terminal: `agent.takeBack` answers `conflict`. It stays in the queue until it is in
  the conversation. If the turn ends before that, `now` goes on with the turn that
  begins with it, also while the agent has said nothing yet.
- What the agent never takes, such as a command that only Codex's terminal has, is
  refused at once, also while the agent works. When Codex says no to a message whose
  time has come, that is tried a few times more. Then it leaves the queue, so that the
  others go on, and an `error` step in the conversation has its words.
- It is `busy` while the agent waits for an answer, or the terminal shows something
  else that takes keys, such as a menu. A subagent that waits for one does not hold a
  message up. It is a `conflict` while text is in the terminal that was not sent,
  since it would become part of the message. `clear` throws that text away.
  `status.draft` tells of it from the keys that were typed, so it can be mistaken.
- When the agent's program ends, what waits stays in the queue and can be taken back.
  It goes on when the session is started again with `resume`, and is dropped when it
  is started without. That is so for Claude Code. The conversation of Codex can only
  be read while Codex runs, and what waits is lost with it.
- `files` are paths on the daemon's machine. A picture is shown to the agent. To
  send one from elsewhere, write it with `fs.save` into the directory `files` from
  `agent.open` first. That is there before `status.can` has `send_files`, for a view
  that opens early. What is in there stays for as long as the session.
- A message can start with a command, such as `/compact`. `agent.commands` lists
  them. After one with `terminal`, a client shows the terminal. While Claude Code
  carries out `/compact` there is a turn that is `compacting`.

`agent.interrupt` ends the turn in `status.now`. The messages that wait follow then.
It is a `conflict` when that turn is over, and `busy` while the terminal waits for an
answer. When a hook of the user's still kept the prompt from the agent, it goes back
into the terminal's input, and `status.draft` tells of it. Nothing ends one subagent or one command alone: the user tells the agent to,
by the `name` or the title of the task. A message waits for a turn and not for tasks.

`agent.setMode` takes one of `status.modes`, and `agent.setModel` a name that the
agent's program knows. The status says when it has happened. Both hold for this
session only. The capability `agent.modelVersions` says that this can be one version
of a model, such as `claude-opus-5-5`. When that is not in Claude Code's own list, new
sessions begin with it as well, and `effort` is left to Claude. With Claude Code they go through its terminal, so like `agent.send`
they are `busy` while that shows something else that takes keys, and `agent.setModel`
is a `conflict` while text is there that was not sent. Claude Code can also ask in the
terminal whether to change the model of a long conversation. That is `busy` as well.
What Claude turns out not to have is `not_found`, and such a mode is gone from
`status.modes` afterwards.

`agent.context` tells what fills the context, for an agent with the ability
`context`. `parts` add up to `window`. A part has the `id` and the `name` that the
agent's program gives it, a `state` (`used`, `free`, or `kept` for what the program
does not fill), its `tokens`, and `items` where it is known what it consists of. With
Claude Code the daemon runs `claude -p /context` for it, on a copy of the conversation
that is not saved and without hooks. That takes a second or more and starts the MCP
servers once more, so a client asks when its user wants to see it. It is
`unavailable` while there is no conversation yet, when Claude does not say, or when it
listens to a channel, whose messages the other one would take.

## Optional desktop methods

The v1 hello result may contain a `capabilities` array of method names. Missing
names mean the client must fall back to the original v1 behavior or indicate
that the feature needs a newer host. The following calls use the existing
authenticated connection and paths on that host.

| Method | Input | Result |
| --- | --- | --- |
| `host.info` | Empty object | `programs` maps detected CLI names to paths. `shell` is the default shell. Optional `claudeStatusLine` gives the local command for session-only Claude usage. `sleepAfter` is what `session.sleepAfter` sets. Optional `uploads` is the directory for the `files` of `session.create`. Optional `taskAgents` is `hello.taskAgents` as it is now, with agents that were installed since. It is absent when there are none, and from a daemon that only tells it in `hello`. Optional `models` lists by CLI name what it can use, each with an optional default `effort`. Optional `defaults` gives by CLI name the `model` and `effort` that the user's own settings name, and `efforts` by model where the CLI keeps one for each. Discovery does not run the programs. |
| `project.inspect` | `path` | `root`, `worktree`, nullable `branch` and worktree `count`. Does not register the project. |
| `project.init` | `path`, `branch`, `existing` | Registered project. An existing folder requires an explicit opt-in. |
| `project.clone` | `source`, `path` | Registered project in a new folder. HTTPS, SSH or an absolute local path. Git on the host handles credentials. |
| `git.remote` | `path`, optional `remote` | Local branch, head, available remotes, resolved fetch/push addresses, target, tracking state, counts and up to four commit subjects in each direction. For a branch the remote does not have, `ahead` counts the commits it lacks. |
| `git.remoteAdd` | `path`, `remote`, `address` | Empty object. Adds one new remote to local Git configuration. |
| `git.sync` | `path`, `remote`, `action`, `address`, `branch`, `target`, `head` | `changed` after a fast-forward and `trackingFailed` when a first push succeeded but upstream setup failed. |
| `usage.codex` | Empty object | Optional `primary` and `secondary` windows with `usedPercent`, optional `windowDurationMins` and `resetsAt`. No detailed account payload. |
| `usage.agy` | Empty object | The same for Antigravity CLI, for Google's own models. Takes a few seconds. |
| `fs.save` | `path`, `upload`, `offset`, `size`, `data`, optional `expect` and `exclusive` | Bytes accepted so far as `size`. Only the final response includes a nonempty file `version`. |

When `host.info` returns a `claudeStatusLine` command, the desktop client can
opt a new Claude launch into that integration by passing `claudeStatusLine: true`
in `session.create`. The host gives the CLI a temporary settings file,
removes the file at exit and reports the original command to clients.
Wrappers and commands that already supply `--settings` cannot use the flag.

The `git.remote` preview reads local state. An empty address means that
operation cannot be used, for example when a push has multiple destinations.
`git.sync` accepts `fetch`, `pull` and `push`. Pass the branch, target, commit
and the relevant address from the preview. The service verifies them before
execution. Pull requires a clean worktree and uses fast-forward only. Push
sends the reviewed commit to the matching branch without force or tag expansion.
Do not retry automatically if a connection drops during a write.

For `fs.save` a connection sends successive base64 chunks with the same upload
ID, path, total byte size and write conditions. Offsets start at zero. A chunk
is at most 512 KiB. The server accepts up to 8 MiB per upload and 16 MiB in
pending buffers per connection. Only the final chunk attempts a write and it
checks the original version or exclusive-create requirement at that time.
Disconnects discard incomplete uploads. An upload idle for more than two
minutes expires. Small or empty files should use `fs.write`.

## Open questions

- **The screen after a reset.** A client that does not own the size, or whose
  program is not on the alternate screen, can still see a wrong screen for a
  while after a reset that starts partway through a run. Running a terminal
  emulator in the daemon and sending a full snapshot would solve that. The
  frames above can carry one.
- **Queries with nobody attached.** Only the primary device attributes query
  is answered without a size owner. A program that asks for the cursor
  position then gets no answer.
- **Retention.** The daemon keeps the last 8 MiB of output per session, in
  memory, and none of it when it goes down. Whether to keep output on disk is
  not decided.
- **Deleting.** `fs.remove` cannot be undone. Moving to the trash instead
  works differently on every system and has no meaning on a server without a
  desktop.
- **Folders without git.** A project has to be a git repository. A plain
  folder can be browsed and can run sessions, but it cannot be a project.
