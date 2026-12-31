<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./brand/logo-dark.png">
    <source media="(prefers-color-scheme: light)" srcset="./brand/logo.png">
    <img alt="Worky" src="./brand/logo.png" width="294">
  </picture>
</p>

<p align="center">
  <strong>One Git worktree per coding agent. One desktop app to follow them all.</strong>
</p>

<p align="center">
  <a href="#run-locally">Run locally</a> ·
  <a href="#how-it-works">How it works</a> ·
  <a href="./CONTRIBUTING.md">Contribute</a>
</p>

> [!NOTE]
> Worky is in pre-alpha. It's open for development and testing, but isn't ready for daily use.

## Working in parallel

Say one agent is fixing a failing test while another updates the same module.
Worky gives each session its own Git worktree, so both agents can edit the same
file without overwriting each other's changes.

- **Use your usual CLI.** Run any coding agent that works in a terminal.
- **See who needs input.** The session list puts work that needs your attention first, across local and remote machines.
- **Pick up where you left off.** Reconnect to a running terminal and keep its output, including wide characters in Korean, Japanese and Chinese.
- **Check the result.** Go through the changed files, open them in the built-in editor or preview documents, pictures and data beside the session.
- **Finish the change.** Compare, stage and commit, then fetch, fast-forward or push from the Git panel.

## Install

On Windows, get the installer from the
[releases](https://github.com/sirin-interact/worky/releases). It is not signed
yet, so Windows asks before it runs. Git has to be installed. The app brings
the daemon for this computer along.

On another machine you want to reach, with Linux or macOS, install the daemon:

```sh
curl -fsSL https://github.com/sirin-interact/worky/releases/latest/download/install.sh | sh
workyd service install
workyd link
```

`workyd link` prints a link and a QR code of it. Paste the link in the app, under
**Settings → Devices → Add device**. The [daemon's page](./daemon/README.md) has the details, also for a
Windows machine. For Linux and macOS, the app has to be built from the source
so far.

## Run locally

You'll need Git, Go 1.26+, stable Rust, Node.js 22+, pnpm 9+ and the
[Tauri prerequisites](https://tauri.app/start/prerequisites/) for your OS.

Start both terminals in the repository root.

**1. Install dependencies and start the daemon** in the first terminal.

```sh
pnpm install
cd daemon
go run ./cmd/workyd -allow-origin http://localhost:1420
```

The daemon listens on `127.0.0.1:7433` by default. The `-allow-origin` flag
lets the development server connect. Leave the daemon running.

**2. Launch the desktop app** in the second terminal.

```sh
pnpm dev
```

### Use another machine

Machines reach each other over a network they are both in, such as the one at home
or [Tailscale](https://tailscale.com), and otherwise through a relay of Worky's, which
cannot read what they say. On the other machine, in `daemon/`:

```sh
go run ./cmd/workyd          # in one terminal
go run ./cmd/workyd link     # in another
```

Paste the link it prints under **Settings → Devices → Add device**. It lets one
device in and is good for ten minutes. Whoever uses it gets full access to that
machine, so keep it to yourself. The connection is encrypted between the two
daemons.

## How it works

Each machine runs a small Go daemon called `workyd`. It owns the worktrees
and terminal sessions, so agents can keep running while the desktop app is
disconnected. The app connects to the one on its own machine over WebSocket.
That one connects to those of your other machines, and the app uses the same
protocol for local and remote sessions.

| Component | Responsibility |
| --- | --- |
| [Desktop app](./apps/desktop) | Tauri and TypeScript UI for sessions, terminals and files |
| [Daemon](./daemon) | Git worktrees, process lifecycle and terminal output |
| [Protocol](./packages/protocol) | Messages exchanged between the app and the daemon |

The [desktop guide](./apps/desktop/README.md) covers building the installer and
the portable package, shortcuts and usage indicators. A
[Korean quick start](./apps/desktop/WINDOWS.ko.txt) comes with the package.

## Contributing

Design feedback, reproducible terminal bugs and testing on different shells
are especially useful right now. See the [contributing guide](./CONTRIBUTING.md)
for development checks and pull request guidelines.

## License

[AGPL-3.0-only](./LICENSE) © 2026 SiRin
