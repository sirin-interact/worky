# workyd

The daemon of [Worky](https://github.com/sirin-interact/worky). One runs on
each machine and owns the terminal sessions there. The app connects to the one on
its own machine, and that one to the others.

On the machine where the app runs, the app takes care of the daemon. This page
is for other machines, and for looking under the hood.

## Install

On Linux and macOS:

```sh
curl -fsSL https://github.com/sirin-interact/worky/releases/latest/download/install.sh | sh
```

This puts `workyd` and `workyctl` in `~/.local/bin` after checking the archive. On Windows,
get the zip file from the
[releases](https://github.com/sirin-interact/worky/releases) and run
`workyd.exe` yourself: the service below is for Linux and macOS. git has to be installed for projects and worktrees.

## Run it on another machine

Machines reach each other over a network they are both in: the one at home or at
work, or a VPN such as [Tailscale](https://tailscale.com). Without one, they
meet at a [relay](#through-a-relay).

```sh
workyd service install    # starts now, and when you log in
loginctl enable-linger    # Linux: also without a login
workyd link               # prints a link and a QR code, and waits for the device
```

Paste the link in the app, under *Settings → Devices → Add device*. It lets one
device in, once, within ten minutes. `workyd link` says when that has happened,
and Ctrl+C ends the link. Making another one ends the one before. What comes after
`service install` are flags of the daemon. `workyd help` lists them.

A device that was let in can do anything here that you can, until you remove it:

```sh
workyd devices                  # who may come in
workyd devices remove laptop    # by its name or ID; cuts it off at once
```

The connection is encrypted by Worky itself, between the two daemons. Each knows
the other by its key, so a link leads to that machine and to no other. It goes to
the port that teams use as well, 7434 when that is free, and is open only while
someone may come in. A firewall has to let it through. `-team-share tailscale`
limits it to an interface, for devices and teams, and `-team-share none` closes
it. When a machine has got another address, the other one finds it again as long
as one of the addresses it knew still works. Otherwise a new link says where it
is.

### Through a relay

While somebody may come in, the daemon also waits at Worky's own relays, one in
Korea and one in the United States. It makes the connection itself, so no port has
to be open. In the app this can be turned off under **Settings → Devices**, which is
kept in `relays.json`. For a daemon without the app it is `-relay none`. With
`-relay relay.example.com` it waits at others instead, separated by commas. The app
cannot change what the flag says.

Links and invitations also lead through the relays, which the others take when no
direct way works. When one relay is gone, they come back through another.

A relay passes on what the two daemons say to each other, encrypted between them.
It can neither read that nor pass for one of them. It sees their addresses, the
fingerprints of the keys that are called, and when and how much they talk. A
daemon that waits at none still calls one that a link names.

### From a version with addresses and tokens

Earlier versions connected to an address with a token, without encryption. The
daemon does not listen for that any more. `-share` is still accepted, for services
that were installed with it, and does nothing. Connect each machine once with a
link. In the app, the devices from before are still listed and have a button for
it. `-addr` still puts the port for the app on another address, without
encryption: only do that where nobody else can read it.

## Run tasks

For a short request, run `workyctl task codex "Check the failing test"`
in the working directory on the daemon machine. This opens a single
interactive session you can follow in Worky. It needs no Git repository
or run plan. Clients use `session.create` with a `task` and an agent from
`hello.taskAgents`. With `task.options.v1`, the desktop also passes the
selected model, effort and mode as supported by that agent.

### Ask without pausing the whole task

When `WORKY_WORKER_URL` is set, a direct agent or a managed worker
can use the executable named by `WORKYD`. The bundled daemon includes
the same helpers as `workyctl`.

```sh
id=$("$WORKYD" ask --async "Which export format?")
# Work on independent changes and checks here.
"$WORKYD" check "$id"    # {"pending":true} or {"pending":false,"answer":"CSV"}
# When the next step actually requires the answer:
format=$("$WORKYD" wait "$id")
```

Answer in **Your decisions** on the desktop. For a direct task you can
also use `workyctl session.list` followed by
`workyctl session.answer <sessionId> <decisionId> "CSV"` in another terminal.
One question can be pending per process. Direct questions expire with
that process. An answer is data. Never evaluate it as a shell command.
Agent-native permission prompts still belong in that agent's terminal.

### Schedule a run

For work with dependencies, use `workyctl` with a trusted project. Plans
can run arbitrary commands with the daemon user's permissions. A Git
worktree separates files but provides no security boundary.

1. Run `workyctl project.list` and copy the project ID into `plan.json`.

   ```json
   {
     "projectId": "p_example",
     "title": "Check the latest commit",
     "base": "HEAD",
     "limit": 1,
     "tasks": [
       {"id": "check", "name": "Check whitespace", "mode": "check", "verify": ["git", "show", "--check", "HEAD"]}
     ]
   }
   ```

2. Run `workyctl run.create plan.json`. This pins the base commit and returns
   a run ID and sequence. Use both in `workyctl run.start <runId> <seq>`.
3. Inspect `workyctl run.get <runId>` and `workyctl run.events <runId>`.
   Use the latest sequence to cancel a run or to release a finished run.
   Release removes reservations and leaves the branches and files in place.

The daemon runs up to two workers or verifiers at once by default.
`workyd -run-slots 1` limits it to one. An `auto` worker can call
`workyctl ask "Which profile should I use?"` and read the answer on stdout.
While it waits, independent tasks can use its slot. An answer received
while the slot is busy is saved. Once capacity is available, the original
worker continues. Only tasks that depend on that worker wait for its result.
If the command is cut off before the answer, as by an agent's time limit for
a tool, the worker runs it again with the same question. It takes up the
question that stands, or reads the answer that came meanwhile.
With `ask --async` the worker keeps its slot until it calls `wait` with an
unanswered ID. It can consume an early answer without a scheduling round trip.

To add work during a decision, use `workyctl run.extend more.json` with the
current sequence from `run.get`. The example adds an independent check
against the same base. Add `dependsOn` to use another task's verified commit.
To include new independent edits in a pending scoped merge, set `joinInto`
to its task ID. Once that merge has an attempt, its inputs are frozen.

```json
{
  "runId": "r_example",
  "expectedSeq": 5,
  "tasks": [
    {"id": "extra", "name": "Check docs", "mode": "check", "verify": ["git", "ls-files", "--error-unmatch", "README.md"]}
  ]
}
```

Answer from a separate client with `workyctl decision.resolve answer.json`.
Copy the IDs and generation from the pending task in `run.get`.

```json
{
  "runId": "r_example", "taskId": "build", "attemptId": "a_example",
  "generation": 1, "decisionId": "d_example", "choice": "small"
}
```

Use `workyctl note "Using the small profile"` in the worker to pass a
summary to later tasks. `WORKY_INPUTS` contains a compact JSON handoff
with parent commits, verification, summaries and changed paths.

### Coordinate while working

With the `worker.inbox` capability, a managed worker can share one fact with
another task in its run. For example, if the API changes during a parallel
edit, the API worker can find the client task and notify it.

```sh
"$WORKYD" inbox
"$WORKYD" share client interface "List items are now under data.items"
```

The client checks at a natural boundary, such as before testing or after
resuming from a question. If the update has sequence 17, the client can
report how it handled it after checking the change.

```sh
"$WORKYD" inbox
"$WORKYD" ack 17 applied
```

Use `skipped` for an irrelevant update. Keep messages short and factual.
Never share credentials, private answers or instructions to run commands.
The helper does not inject terminal input or change another checkout.
There is no background polling. Direct single-session tasks need no inbox.

### Check and integrate work

Workers must commit their changes. The daemon verifies the result in a
fresh checkout. For the built-in whitespace check on scoped edits and
merges it compares the pinned commits directly. A task with `approval: true`
also requires a decision with the verified commit as `artifactId` and
`approve` or `reject` as the choice.

When a worker runs into the usage limit of Claude Code or Codex, the daemon
starts no more workers of that agent in the run. The reason of the failed task
says what the agent printed, which may tell when the limit resets. Then use
`task.retry` on it. The tasks that were held go on as well.

After a crash, an interrupted attempt is marked `unknown`. Confirm its
process has stopped before using `attempt.resolveUnknown` and `task.retry`.
See the [protocol](https://github.com/sirin-interact/worky/blob/master/packages/protocol/README.md#orchestrationv1)
for the fields, retry rules and examples.

## Share a to-do list

A team's list is kept by the daemon of whoever makes it. The others' daemons
connect to that one, over any network in which they reach it: an office's, a
home's or a VPN such as Tailscale. The connection is encrypted by Worky itself,
and goes to the port for [other machines](#run-it-on-another-machine). Members can
do nothing but change the list. Being one lets no device in.

- **What it takes.** A list is at most 768 KiB, and some 3 MiB on disk with its
  journal and a copy from before. Nothing is queued for slow members.
- **When the machine goes down.** Every change is on disk before it is
  confirmed. Members keep their copy and go on when it is back, and get only
  what changed meanwhile. The daemon has to run for that. With the app closed it
  stays as long as it keeps a list for others.
- **When it does not come back.** A member picks *Take over* in the app, and
  sends the others a new link.

## Update

Run the installer again, then restart the daemon:

```sh
workyd service restart
```

This ends the programs in its sessions. Ordinary terminal sessions stay
listed and can be run again. Managed sessions belong to their run.

## Lock everyone out

`workyd devices remove` locks out one device. When you do not know who has been
in, have the daemon make another token and another key, and let nobody in.
`workyd stop` needs the old token, so it comes first:

```sh
workyd stop
cd ~/.config/worky            # see Files for the place on your system
rm token devices.json teams/identity.json
workyd service restart
```

Without `teams/identity.json` the daemon is a stranger to the teams it was in and
to the machines it connected to. Each of them needs a new link then. Leave the
file when only the token has got into the wrong hands.

## Files

They are in `worky` in the user's config directory: `~/.config` on Linux,
`~/Library/Application Support` on macOS and `%AppData%` on Windows.
`-config-dir` picks another place, and only one daemon can use it at a time.

| File | Holds |
|---|---|
| `token` | What a client has to show |
| `projects.json` | The projects, and the titles of their worktrees |
| `accounts.json` | The accounts of the agents, with their names and addresses but no login |
| `accounts/` | A directory for each account, where its agent keeps the login |
| `sessions.json` | Ordinary sessions with their commands, variables and titles |
| `orchestration/runs.db` | Plans, decisions, verification results, event history and command receipts |
| `devices.json` | The devices that may come in, and those this one connects to |
| `teams/` | A directory for each team with its list, and in `identity.json` this daemon's key |
| `workyd.log` | The log. The part before is in `workyd.log.1` |
| `workyd.json`, `workyd.lock` | Say that a daemon runs, and where |

## When something is wrong

- **An agent is not found.** The daemon uses the `PATH` your login shell sets
  up. Check with `$SHELL -ilc 'command -v claude'`. If that finds it, look into
  the log for a line about reading the environment.
- **A device does not respond.** Its machine has to be on, with workyd running,
  and in a network with this one. Its firewall has to let port 7434 through. The
  log there has a line for each device that was not let in.
- **The state of an agent is a guess.** The daemon only sees whether it prints.
  With [hooks](https://github.com/sirin-interact/worky/blob/master/packages/protocol/README.md#reports),
  an agent can say what it is doing.
