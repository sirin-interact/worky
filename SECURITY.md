# Security

## Reporting a problem

Do not open a public issue. Use the repository's private vulnerability
reporting, under **Security → Report a vulnerability**. Fixes go into the
latest release only.

## What to expect of the daemon

`workyd` runs commands for whoever has its token, as the user it runs as. That
is its purpose. These are the lines it draws:

- **The token** is 256 random bits in a file only its user can read. On Windows
  that comes from the user's own config directory, so `-config-dir` should not
  name one that others can read. Every client has to show the token, also over
  loopback. Anyone who has it controls the account.
- **The network.** The daemon listens on loopback. It listens on other
  interfaces only when its user picks them, and not on public addresses then.
  `-addr` does what it is told.
- **Encryption.** The connection is not encrypted. Over a network that is not a
  VPN such as Tailscale, others on it can read the token.
- **Teams.** Lists of teams are served on a port of their own, once someone has
  made a team, on every interface with a private address unless `-team-share`
  says otherwise. Both ends prove themselves with keys over TLS. A member can
  read and change that list and nothing else: not the sessions, files or token of
  the host. Whoever has an invitation that is still good can become a member.
  Members trust each other: they can change each other's items, and a text in the
  list reaches the agent of whoever starts on it.
- **Web pages** cannot connect: the daemon checks the origin of a connection.
- **Programs in sessions** run as the user too, so they can read the token's
  file. The daemon does not protect the user from the agents they start.
- **What is on disk** in the config directory: the token, the projects, and the
  sessions with their commands and the variables they were created with, and the
  lists of teams with the key that proves who this daemon is. The
  output of sessions is kept in memory only, except for their window titles, in
  which agents often say what they work on.

A way across one of these lines is a vulnerability. That a client with the
token can run commands is not.
