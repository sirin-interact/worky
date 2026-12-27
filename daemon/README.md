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

This puts `workyd` in `~/.local/bin` after checking its checksum. On Windows,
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

## Update

Run the installer again, then restart the daemon:

```sh
workyd service restart
```

This ends the programs in its sessions. The sessions stay listed and can be run
again.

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
| `sessions.json` | The sessions, with their commands, variables and titles |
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
