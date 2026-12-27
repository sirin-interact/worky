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
- **Check the result.** Open files in the built-in editor or preview Markdown alongside the session.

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

Worky has no relay server. Machines reach each other over a private network you
already have, such as [Tailscale](https://tailscale.com). On the other machine,
run the daemon with its network interface:

```sh
workyd -share tailscale
```

Then add the machine in the app with its Tailscale address, port `7433` and the
token. The token is in `worky/token` in that machine's user config directory. It
gives full access to the machine, so keep it to yourself. For an app you run
with `pnpm dev`, add `-allow-origin http://localhost:1420` there as well.

## How it works

Each machine runs a small Go daemon called `workyd`. It owns the worktrees
and terminal sessions, so agents can keep running while the desktop app is
disconnected. The app connects to one or more daemons over WebSocket and
uses the same protocol for local and remote sessions.

| Component | Responsibility |
| --- | --- |
| [Desktop app](./apps/desktop) | Tauri and TypeScript UI for sessions, terminals and files |
| [Daemon](./daemon) | Git worktrees, process lifecycle and terminal output |
| [Protocol](./packages/protocol) | Messages exchanged between the app and the daemon |

## Contributing

Design feedback, reproducible terminal bugs and testing on different shells
are especially useful right now. See the [contributing guide](./CONTRIBUTING.md)
for development checks and pull request guidelines.

## License

[AGPL-3.0-only](./LICENSE) © 2026 SiRin
