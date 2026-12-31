# Worky desktop

## Windows

The 0.2.4 Windows x64 build needs Git on PATH and the WebView2 runtime.
Get them from the [releases](https://github.com/sirin-interact/worky/releases).
Open the installer and choose Install. It installs the app for the current user
and starts it. `/S` installs without a window, and `/D=D:\Apps\Worky`, as the
last argument, into another folder. Or extract the entire portable package and
open `Worky.exe`. They are not signed yet, so Windows asks before it runs one
it has not seen: choose **More info**, then **Run anyway**. `SHA256SUMS` in the
release says what the files should be. Keep `workyd.exe` next to it. A Korean walkthrough is in
[WINDOWS.ko.txt](WINDOWS.ko.txt).
The app connects to the daemon that runs for the user, wherever that listens. A
packaged build starts its own copy if there is none, on 127.0.0.1 port 7433 or,
when another program or another user has that, on a free one. When it does not
start, the app says why, and `workyd.log` in `%APPDATA%\worky` has more. The
daemon continues to run after the window closes to keep terminals and agent
processes alive.
It does not install an OS startup service. With no clients and no retained
sessions, a service started by this package exits after about a minute.
Standalone servers stay up by default.

The app looks for a new release when it starts and every four hours. When there
is one, **Update** at the foot of the sidebar downloads it and **Restart**
installs it. Nothing is downloaded or restarted without that, and
**Settings → About** turns the looking off. A workyd without running sessions is
replaced at once. One with sessions goes on with them, and the app asks once
whether to end them for the new one. Without a yes it waits until the app starts
and nothing runs any more, or for **Update** in **Settings → Devices**. Opening a
newer installer with the app closed does the same.
The portable package only tells you that there is a new release. End workyd
yourself before you replace it.
A running server remains in control
of its sessions. Older servers keep their original feature set. The app only
replaces a daemon that an app has started, and never a newer one or a standalone
server.

The app speaks English and Korean. It starts in the system's language, and
**Settings → General** switches it. The names below are the English ones.

A **project** is a Git repository. A **task** is one of its worktrees with
whatever runs in it.

1. **Add project** has one line. A part of a folder's name looks for it on the
   device, a path lists what is in it, and an address of a repository clones it,
   from HTTPS, SSH or an absolute path. Until something is typed it shows the
   folders you and your agents have worked in. The arrow keys pick a row and
   Enter takes it. A folder that is no repository can be made one, and from one
   with several repositories in it you choose the ones to add. Git handles
   authentication. Embedded passwords are rejected. A directory inside a linked
   worktree opens that worktree. A clone goes on when the window is closed.
2. Use **+** on a project to start something in it. The main branch is filled in,
   and opens one more agent there, beside the tabs it has. So does any branch that
   a task has already. Type another one, new or existing, to create a task for it.
   Under it are the project, where the branch starts, and what to work with: an
   agent or a shell. An agent can be given a model, an effort and a mode, as far
   as its CLI takes them, and an account where there are several. What is not
   picked is not passed, so the CLI's own settings decide, permissions included.
   The model and effort that those settings name are shown, as far as the user's
   own settings of Claude Code and Codex say. A project's settings can differ.
   The last line there is the command that will run, and can be edited. The
   options are kept for the next time. Agents have to be installed and signed in
   on that device.
3. The list on the left shows what each task is about and whether its agent
   works, waits for you or is done. A task is named after what its agent does
   until you rename it. Where several agents share a task, each has a line of its
   own. Worktrees that other tools made are folded into one line under the tasks.
   One becomes a task when you open it. A right click on a task or a project can
   pin it to the top, copy its path or branch, show its folder and archive it.
   What is archived is folded under the others with its files as they were, and
   comes back when an agent works there.
4. Pick files on the right. Drag tabs to order them. Drag a tab or a file to an
   edge of what is open to split it there, beside or below, for up to four groups
   at a time. In the middle of a group it joins that one. **Split to the right** in
   the tab bar and the menu of a tab do the same. Double-click a divider to reset it.
   A window that is too small shows them as one until it is larger.
5. Files that are more than their text have a preview: Markdown, SVG, HTML,
   CSV and TSV, JSON, Jupyter notebooks, pictures, PDF, video, sound and
   fonts. The icons under the file switch between preview, source and both
   side by side. Pages are shown without running their scripts. A Markdown
   preview can be written in: what is typed goes into the file's text, and
   the parts of the text that were not touched stay as they were. Ctrl+B and
   Ctrl+I make text bold and italic there, and `#`, `-`, `1.` or `>` followed
   by a space at the start of a line begins a heading, a list or a quote.
   HTML in the text is shown and not written in, and formulas are drawn.
6. **Changes** on the right lists what Git says is different. A click opens
   the review, which goes through the files one by one: stage, discard or
   open. F7 and Shift+F7 move between them. Discarding asks first and cannot
   be undone. Only staged files are committed.
7. The button beside the branch pushes or pulls what is due. The branch itself
   lists the commits that one side has and the other lacks, with a button that
   pushes, pulls or fetches. The button opens that list too where there is
   something to decide: a branch that is not on the remote yet, commits on both
   sides, or changed files in the way of a pull. The remote at the top changes
   to another one, or adds one. A pull needs a clean worktree and refuses a
   merge commit or rebase. A push goes to one branch of the same name. Use the
   terminal for merges, other refspecs or interactive authentication.

The last task, open tabs, window bounds, panel sizes and theme are remembered
locally. Save edits before quitting. Worky asks before discarding unsaved
edits. When a program changes a file you are editing, the two versions can be
compared before one is kept. The editor opens UTF-8 text up to 4 MiB,
preserves UTF-8 BOM and CRLF, and uploads large saves in chunks. Automatic
saving is off by default. If a file disappears while you edit, restoring it
uses an exclusive create to protect any replacement.

### Start with a request

A new task opens with an empty line for a request. Enter starts it and
Shift+Enter inserts a line. Without a word in it, Enter just opens what stands
under the line, which also changes the agent and its options. **New request** in
the menu of **+** shows the line again in a task that has tabs. An ordinary
request starts one interactive session in the task's worktree. Custom commands
and shells still open as terminals.

If a worker asks through Worky, **Your decisions** above the tasks leads to the
task it works in, where the question is answered at the bottom. With several,
it lists them first. A worker may have to regain an execution slot after you
answer. Approving a verified commit is a separate action. What
the CLI itself asks is answered in its own tab.

For independent edits, start with `In parallel` or `병렬로 처리해줘` and list
two to four edits with exact repository-relative paths on separate lines.

```text
In parallel
- README.md: Correct the project description
- docs/guide.md: Add the first-run instructions
```

![A request for two independent edits in a new task](docs/parallel-request.png)

The hint under the line shows when the request qualifies. Worky uses up
to two slots. It keeps a single interactive session for a dirty worktree,
a single-slot device, dependencies, ambiguous instructions and unsupported
files. The built-in checks cover whitespace for documentation, syntax for
JavaScript and Python, and package tests for Go. They cannot judge the
meaning of an edit.

Parallel edits run the selected CLI noninteractively. Use a trusted
project and a CLI already configured to edit and commit in its worktree.
Worky does not raise its permissions. No commit, edits outside the
specified path or a failing check stop that result from being integrated.
**Parallel tasks** above the task list has verification details and the
integration branch. The workers stand under the task they were started from.
The menu of the run, which each of them has as well,
retries and stops them. If an agent runs into its usage limit, the edits it has
not started are held. **Retry** on the failed one lets them go on too.
Before the merge starts, **Add an edit** there
takes one more file and edit instruction with the same launcher settings,
up to four edits in total. It uses the original base and includes the new
result in the pending merge. The original workers and answers stay in place.

![A worker waits for a decision while the others go on](docs/pending-decision.png)

On a daemon with `worker.inbox`, **Worker updates** shows facts sent between
parallel tasks. Workers are prompted to check at startup, after an answer
and before committing. The CLI must cooperate. A fetched update stays
pending until the recipient reports it as applied or skipped. An expired
update was never confirmed. Worky verifies the resulting files separately.

![The recipient reported applying the API update and all checks passed](docs/worker-updates.png)

Your starting branch stays where it was. Review and
merge the result yourself. **Release worktrees** removes reservations and
keeps the branches, files and history.

### What an agent does

Where the daemon can read what an agent writes down, its tab shows the
conversation and not the terminal: what was said, each tool with its input and
output, changed files, and what it is doing now. That goes for Claude Code from
2.1.340 on and Codex from 0.180.0 on. Others show their terminal, and so does
everything with an older daemon. Nothing about the agent changes. It runs
in its terminal as before, and the second button at the top right goes there and
back. The first one opens every line, with times.

Enter sends. While the agent works, a message waits until its turn is over and
can be taken back until then. `/` lists the commands, `@` finds a file, and the arrow
up brings back what was sent before. Pictures and files are pasted, dropped or picked
with the paperclip, up to 100 MB each. A very long text goes along as a file. The line under the input shows the mode,
how full the context is and the model, and all three are buttons. The mode and
the model change for this session only. The context
opens a panel. For Claude Code it shows what fills the context: the system prompt,
tools, MCP servers, skills, memory files and the conversation. There it can also be
compacted or cleared.
The other buttons list the subagents and the commands in the background.
Subagents also stand under their task on the left, and lead to what each does.

What an agent says is Markdown with formulas (`$…$`, `$$…$$`, `\(…\)`, `\[…\]`) and
code in its colours. Pictures that it was given or has made are shown, and a file that
it names opens with a click once it is there. Nothing is loaded from the internet for
that, nor from a server that a path names.

When an agent does not get ready, because it asks something that only its terminal
shows, the view says so and leads there.

A question or a request for leave takes the place of the input. Keys are not
taken for an answer in the first half second, or longer while you were typing,
and what you typed is still there afterwards. What only the terminal can answer
says so and leads there.

Only the lines near the screen are drawn, and of a long conversation only a part
is kept. The rest is read again when you scroll there.

### Other devices

**Settings → Devices** connects this computer with others. On the one to work on,
*Create link* shows a link and a QR code of it. A server without a screen prints
them with `workyd link`. On the one to work from, *Add device* takes the link. It
is good for one device and ten minutes, and whoever uses it gets the files and
terminals of that computer.

The connection is encrypted between the two daemons, which know each other by
their keys. The same page lists the devices that may come in here. *Lock out* cuts
one off at once. Removing a device leaves its files and processes as they are.
With the app closed, the daemon stays as long as a device may come in. After the
computer was started again, the app has to be opened once.

The computers have to be in a network with each other, or meet at a
[relay](../../daemon/README.md#through-a-relay). *Add relay* takes the address of
one, on the computer that the others are to reach. It can be done before or after
they were connected: they hear of it by themselves, as long as they are connected
once afterwards. There is no relay in the list to begin with, and a device that
comes through one says so.

Devices that an earlier version connected to by address and token stay in the list
and need a link once. Their tokens are deleted from the OS credential store then,
or when they are removed.

| Shortcut | Action |
| --- | --- |
| Ctrl+Shift+N | New task |
| Ctrl+O | Add project. In a conversation, open every line |
| Ctrl+Enter | In a conversation, have the agent read the message right away |
| Esc | In a conversation, stop the agent |
| ↑ / ↓ | In an empty input, go through what was sent |
| Ctrl+K | Find a task |
| Ctrl+Shift+J | Next task that needs input |
| Ctrl+T / Ctrl+W | New tab, close tab |
| Ctrl+Tab / Ctrl+Shift+Tab | Next or previous tab |
| Ctrl+` / Ctrl+Shift+` | Terminal below, a new one there |
| Ctrl+P | Find a file by name |
| Ctrl+Shift+F | Search in files |
| Ctrl+F | Find in the file |
| Ctrl+S / Ctrl+Shift+S | Save, save all |
| Ctrl+Shift+G | Changes |
| F7 / Shift+F7 | Next or previous changed file |
| Ctrl+Enter | Commit from the message field |
| Ctrl+B / Ctrl+Alt+B | Toggle the left or right panel |
| Ctrl+, | Settings |

Shells retain their usual editing shortcuts. When a terminal is focused, only
the ones for the panels, the terminal below and the next task work.

### Sleeping agents

A Claude Code that has had nothing to do for 30 minutes is ended to give its
memory back. Its tab stays as it was, and opening the tab starts it again with
the same conversation. It is left alone while its tab is open, a command or a
subagent still runs in the background, something is scheduled, there is text
that was not sent, or a command such as `/model` changed a setting that a new
start would not have. The switch is under Claude Code in **Settings → Agents**.

### Accounts

Claude Code and Codex can be signed in to several accounts at a time.
**Settings → Agents** lists them. **Add account** opens the agent's own sign-in
in a terminal. Worky keeps the login in a directory of its own for that account
and does not look at it. Conversations, skills and settings are the same in all
accounts.

- One account is the default. **Settings → Projects** gives a project another.
  **Open with options…** picks one for a single tab.
- With more than one account, the line under a terminal names the one in use. A
  click there continues the conversation in another account. That is for Claude
  Code: Codex continues a conversation only in the account that began it.
- When an account reaches its limit, its tab says so and offers the others with
  what they have used. Nothing switches by itself.

### Teams

*Share a to-do list* in a project's menu makes a list and an invitation link.
Whoever gets the link picks *Join a team* under **+** and pastes it. *Start* on
an item takes it, makes a task with a branch and starts the last used agent with
the item's text and notes. Others see at once who has it, and where.

The computer that made the list has to be on for others to take items. While it
is away they see their copy, and what they add or finish is sent later. The
[daemon's page](../../daemon/README.md#share-a-to-do-list) says what happens when
it does not come back.

## Local development

Run `pnpm install --frozen-lockfile` in the repository root. Start
`go run ./cmd/workyd -allow-origin http://localhost:1420` in `daemon/`,
then run `pnpm dev` at the root in a second terminal. The dev build connects
to an existing daemon. If a packaged daemon is already using the default
port, run the dev daemon with a separate `-addr 127.0.0.1:PORT` and
`-config-dir DIR`. Set `WORKY_CONFIG_DIR` for the desktop process to match. It
reads there where the daemon listens.

Run `pnpm typecheck` and `pnpm test` at the root. For the Rust shell run
`cargo fmt --check` and `cargo clippy --all-targets --all-features -- -D warnings`
in `src-tauri/`. The root `pnpm build:portable` compiles Go for the local
machine and packages the Rust app with the matching sidecar.
The UI-only build is `pnpm --filter @worky/desktop build`.

On Windows x64, `pnpm package:windows` builds an NSIS installer, a portable
distribution and a matching source archive in `output/desktop`. It writes a
`SHA256SUMS.txt` file for all three, and wants a clean checkout, as the source
archive is made from the commit. The portable
archive includes only the executables, licensing and help files, and the
optional usage helper. Both carry `THIRD_PARTY_LICENSES.txt`, which
[licenses.mjs](licenses.mjs) collects. They have no Windows code signature,
which requires a separately configured signing identity.

To release, set the version in `package.json`, `src-tauri/Cargo.toml` and
`src-tauri/tauri.conf.json`, and push a tag such as `v0.2.0`. The release
workflow builds the daemon for every system and the app for Windows, tries the
installers, and puts everything into a draft release to look at and publish.

Installed apps find it through `latest.json` in the newest full release. They
only take an installer that is signed with the key whose public half is in
`src-tauri/tauri.conf.json`. The workflow has the private half as the secret
`TAURI_SIGNING_PRIVATE_KEY`. Keep a copy of it: without it the apps that are out
there can't be updated any more. [latest.mjs](latest.mjs) checks the signature
before it writes the file, and [tests/update.mjs](tests/update.mjs) has an older
app update itself in CI.

To run the Go tests use `go test -count=1 ./...` and `go vet ./...` from
`daemon/`. The Rust checks also include `cargo test --locked --all-features --lib`.

### Desktop integration test

The optional [smoke test](tests/smoke.py) serves the production frontend
on loopback, starts a real workyd process with a temporary home, and
runs a headless Chromium session. It exercises all settings pages in both
languages and at two window sizes, Git init and clone,
tasks, previews, file saves, conflict handling, reviewing and discarding
changes, a commit and a complete fetch, pull and push cycle against a
disposable bare repository on disk. The test supplies local CLI fixtures for
agent options, Codex RPC, the Claude status line and Gemini terminal output.
It uses no agent accounts or external Git services.

From the repository root, with Python 3.11+ and Playwright available, run

```sh
pnpm --filter @worky/desktop build
python -m playwright install chromium
python apps/desktop/tests/smoke.py
```

Set `WORKY_BROWSER` to an installed Chromium executable to skip the browser
download. Set `WORKY_TEST_DAEMON` to an existing workyd executable to
test a distribution instead of building the daemon from source.

`python apps/desktop/tests/team.py` does the same for teams, with two daemons
and two windows. It kills the host, brings it back and then has the other one
take over. `python apps/desktop/tests/device.py` connects two daemons with a link
and works in a terminal over it. `python apps/desktop/tests/windows.py` goes
through the windows with the keyboard alone, in both languages and all themes.
`python apps/desktop/tests/agent.py` goes through a conversation with the
daemon's stand-ins for Claude Code and Codex. Names of its parts, such as
`asks queue`, run only these, and `WORKY_TEST_LANGUAGE=ko` or `en` only one language.

## Usage data

The bottom of the task list shows how much of their limits the installed agents
have used. It reads small JSON snapshots from the selected device's home folder at
`~/.worky/usage/{claude,codex,gemini}.json` every minute and when the window
becomes visible. Claude Code and Codex show a dimmed mark until there is a
reading, Gemini only appears with one. A click opens every limit of each agent
with the time until it resets.

**Settings → Agents** has a switch for each agent, all on at first. The app
looks for installed agents by itself, also while it is open.

For Codex, the daemon asks the installed, signed-in CLI every five minutes
while the app is active. It starts the CLI's app server over stdio and
forwards only usage windows.

For Claude Code, new sessions started from Worky's menus on this device get a
status line through a temporary
[session setting](https://code.claude.com/docs/en/cli-reference). Worky removes
the temporary file after the process exits. The original CLI configuration is
left intact. A status line of your own shows as before and Worky only gets a
copy of its input. A custom wrapper, a settings file named on the command line
or a status line in the project's own settings takes precedence.
The command `"path/to/workyd" usage claude` can be copied there for other
sessions. It reads stdin, stores the supported limits and prints a summary.

For Gemini, Worky recognizes a used percentage and reset interval shown
together on the visible Gemini CLI screen, for example after a
[model stats request](https://geminicli.com/docs/reference/commands/#stats).
It ignores context percentages, partial readings and terminal scrollback.
Only the normalized usage and reset time are kept, in memory.

The optional Node helper requires Node.js 22.18+ and runs on the host whose
usage you want to show. Run it from the repository or use an absolute
path to the helper. It writes only usage windows and an update timestamp.

- **Codex** — Run `node apps/desktop/usage.mjs codex` to request a snapshot
  from the signed-in CLI through
  [account/rateLimits/read](https://developers.openai.com/codex/app-server/).
  Pass `--stdin` to import a JSON response instead.
- **Claude** — Use `node "/absolute/path/to/apps/desktop/usage.mjs" claude`
  as a [Claude Code status line command](https://code.claude.com/docs/en/statusline)
  or supply the status-line JSON on stdin. Only the `rate_limits` fields
  are needed. The helper prints a short summary.
- **Gemini** — Supply the JSON format below to
  `node apps/desktop/usage.mjs gemini` on stdin. Worky does not retrieve
  Gemini account data.

Any exporter can write the same format directly. Each snapshot can contain
one or two windows. `usedPercent` is a number from 0 to 100. The optional
`resetsAt` is a Unix timestamp in seconds or milliseconds. Expired windows
are hidden. The following example shows the shape of the data.

```json
{ "windows": [{ "usedPercent": 12, "label": "5h" }, { "usedPercent": 34, "label": "주간" }] }
```

Worky does not edit existing CLI configuration files or open agents' private session logs.
