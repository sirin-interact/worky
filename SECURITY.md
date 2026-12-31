# Security

## Reporting a problem

Do not open a public issue. Use the repository's private vulnerability
reporting, under **Security → Report a vulnerability**. Fixes go into the
latest release only.

## What to expect of the daemon

`workyd` runs commands for whoever has its token, and for the devices its user
has let in, as the user it runs as. That is its purpose. These are the lines it
draws:

- **The token** is 256 random bits in a file only its user can read. On Windows
  that comes from the user's own config directory, so `-config-dir` should not
  name one that others can read. Every client on this machine has to show the
  token. Anyone who has it controls the account. The token does not leave the
  machine: the app shows it to its own daemon only.
- **The network.** The daemon listens for the app on loopback, without
  encryption. `-addr` does what it is told: on another address the token can be
  read by others on that network. Other machines have a port of their own, 7434
  when that is free. It is open on every interface with a private address, unless
  `-team-share` says otherwise, and only while there is a list of a team, a device
  that may come in or a link that is still good. Both ends prove themselves with
  keys, over TLS 1.3, and say nothing to another key. Strangers can take up a few
  connections for a few seconds each, and no more.
- **Relays.** While somebody may come in, the daemon can also be called through
  Worky's own relays, or those named with `-relay`, unless the user has turned that
  off. That can be done by whoever knows the fingerprint of its key. They have to
  prove themselves as on the port, and what they say is encrypted between the two
  daemons. A relay can refuse or end connections, and sees addresses, fingerprints,
  times and amounts. It can neither read nor change what is said, nor pass for a
  daemon.
- **Devices.** A device that is let in has all of this machine, as the token
  gives it. It gets in with a link, which holds 130 random bits, is good for one
  device and ten minutes, and is never written to disk. Whoever has the link
  first gets in, so it is worth as much as the machine: send it to yourself only.
  From then on the device is known by its key, which the link has nothing to do
  with. Removing it cuts it off at once, and ends the link that is open. What it
  has done or started until then stays. A device cannot make links, see or change
  the list of devices, or go on through this machine to others. It can run
  programs, though, and those are not held back by any of this: see below.
- **Teams.** Both ends prove themselves with keys on the port for other machines.
  A member can read and change the list and nothing else: not the sessions, files
  or token of the host. Being a member lets no device in, and being a device makes
  no member. Whoever has an invitation that is still good can become a member.
  Members trust each other: they can change each other's items, and a text in the
  list reaches the agent of whoever starts on it.
- **Web pages** cannot connect: the daemon checks the origin of a connection.
- **Programs in sessions** run as the user too, so they can read the token's
  file. The daemon does not protect the user from the agents they start. That goes
  for a device that was let in as well: with a program it starts here it can read
  the token and the daemon's key. Remove a device you have lost, and when someone
  may have used it, make a new token and a new key as well.
- **Looking for folders.** To offer projects, the daemon reads the names of the
  folders that Claude Code and Codex note to have worked in, and nothing else of
  what they keep. Looking for a folder by name goes over the disks of this machine,
  or with `-search home` over the user's home only. It follows no link, asks no
  other computer and runs nothing, also when a folder or a `.git` file points
  somewhere else.
- **What is on disk** in the config directory: the token, the projects, and the
  sessions with their commands and the variables they were created with, the
  devices with their names, keys and addresses, and the lists of teams with the
  key that proves who this daemon is. The
  output of sessions is kept in memory only, except for their window titles, in
  which agents often say what they work on.

A way across one of these lines is a vulnerability. That a client with the
token, or a device that was let in, can run commands is not.
