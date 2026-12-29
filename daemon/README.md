# workyd

The daemon of [Worky](https://github.com/sirin-interact/worky). One runs on
each machine and owns the terminal sessions there. The app connects to it.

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
`workyd.exe -share tailscale` yourself: the service below is for Linux and
macOS. git has to be installed for projects and worktrees.

## Run it on another machine

Worky has no relay. Machines reach each other over a private network, such as
[Tailscale](https://tailscale.com).

```sh
workyd service install -share tailscale   # starts now, and when you log in
loginctl enable-linger                    # Linux: also without a login
workyd status                             # shows the address
workyd token                              # shows the token
```

Add the machine in the app with that address and token. What comes after
`service install` are flags of the daemon. `workyd help` lists them.

The connection is not encrypted by itself. Tailscale encrypts it. Do not share
an ordinary network with `-share` unless you trust everyone on it.

## Run tasks

For a short request, run `workyctl task codex "Check the failing test"`
in the working directory on the daemon machine. This opens a single
interactive session you can follow in Worky. It needs no Git repository
or run plan. Clients use `session.create` with a `task` and a single
agent name from `hello.taskAgents`.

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

Answer from a separate client with `workyctl decision.resolve answer.json`.
Copy the IDs and generation from the pending task in `run.get`.

```json
{
  "runId": "r_example", "taskId": "build", "attemptId": "a_example",
  "generation": 1, "decisionId": "d_example", "choice": "small"
}
```

Use `workyctl note "Using the small profile"` in the worker to pass a
summary to later tasks. Workers must commit their changes. The daemon
verifies the result in a fresh checkout. A task with `approval: true`
also requires a decision with the verified commit as `artifactId` and
`approve` or `reject` as the choice.

After a crash, an interrupted attempt is marked `unknown`. Confirm its
process has stopped before using `attempt.resolveUnknown` and `task.retry`.
See the [protocol](https://github.com/sirin-interact/worky/blob/master/packages/protocol/README.md#orchestrationv1)
for the fields, retry rules and examples.

## Share a to-do list

A team's list is kept by the daemon of whoever makes it. The others' daemons
connect to that one, over any network in which they reach it: an office's, a
home's or a VPN such as Tailscale. The connection is encrypted by Worky itself,
and on a port of its own, 7434 when that is free. A firewall has to let it
through. Members can do nothing but change the list.

`-team-share tailscale` limits it to an interface. `-team-share none` closes it.

- **What it takes.** A list is at most 768 KiB, and some 3 MiB on disk with its
  journal and a copy from before. Nothing is queued for slow members. Without a
  team no port is open.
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

When the token has reached the wrong hands, have the daemon make another one.
`workyd stop` needs the old one, so it comes first:

```sh
workyd stop
rm ~/.config/worky/token      # see Files for the place on your system
workyd service restart
```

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
| `teams/` | A directory for each team with its list, and in `identity.json` this daemon's key |
| `network.json` | The network interfaces picked in the app |
| `workyd.log` | The log. The part before is in `workyd.log.1` |
| `workyd.json`, `workyd.lock` | Say that a daemon runs, and where |

## When something is wrong

- **An agent is not found.** The daemon uses the `PATH` your login shell sets
  up. Check with `$SHELL -ilc 'command -v claude'`. If that finds it, look into
  the log for a line about reading the environment.
- **The app cannot connect.** `workyd status` shows the addresses. The
  machine's firewall has to let the port through on that interface.
- **The state of an agent is a guess.** The daemon only sees whether it prints.
  With [hooks](https://github.com/sirin-interact/worky/blob/master/packages/protocol/README.md#reports),
  an agent can say what it is doing.
