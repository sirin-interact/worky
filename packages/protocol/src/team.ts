// Lists of things to do that several people share. See ../README.md for the
// meaning of each message. The Go side is daemon/internal/protocol/team.go.
// Change both together.

type Empty = Record<string, never>;

export interface TeamNote {
  id: string;
  by: string;
  at: string;
  text: string;
}

export interface TeamItem {
  id: string;
  title: string;
  body: string;
  state: "open" | "doing" | "done";
  /** The member who works on it or has done it, or "". */
  owner: string;
  /** Where the owner works on it, or "". */
  branch: string;
  by: string;
  createdAt: string;
  stateAt: string;
  notes: TeamNote[];
  /** The revision that last changed the title or the body. */
  textRev: number;
  rev: number;
}

export interface TeamMember {
  id: string;
  name: string;
  /** Whether this member's daemon keeps the list. */
  host: boolean;
  joinedAt: string;
  /** About when the member was last connected. */
  seenAt: string;
  rev: number;
}

/** What takes a list from one revision to another. */
export interface TeamDelta {
  /** Another one makes the revisions of before meaningless. */
  epoch: number;
  rev: number;
  /** This is the whole list. What there was is dropped. */
  reset: boolean;
  items: TeamItem[];
  removed: string[];
  members: TeamMember[];
  left: string[];
}

export interface TeamCommand {
  /** Made by whoever asks, 8 to 64 letters and digits. Asking again with the same one is safe. */
  id: string;
  kind: "add" | "edit" | "claim" | "release" | "done" | "reopen" | "note" | "remove";
  itemId?: string;
  title?: string;
  body?: string;
  text?: string;
  branch?: string;
  /** The textRev that an edit started from. */
  expect?: number;
  /** Acts on something another member works on. */
  force?: boolean;
}

export interface TeamPending {
  command: TeamCommand;
  at: string;
  /** Why the host refused it, or "" while it waits. */
  error: string;
}

export interface Team {
  id: string;
  name: string;
  /** Such as github.com/owner/name, or "". */
  repo: string;
  /** The daemon's project for that repository, or "". */
  projectId: string;
  /** Whether this daemon keeps the list. */
  host: boolean;
  status: "open" | "connecting" | "offline" | "removed" | "damaged";
  /** When this daemon lost its last connection to the host. */
  hostSeenAt?: string;
  /** This daemon's id among the members. */
  me: string;
  online: string[];
  pending: TeamPending[];
  epoch: number;
  rev: number;
  /** In bytes, like the limit. */
  size: number;
  limit: number;
}

export interface TeamMethods {
  "team.list": { params: { check?: boolean }; result: { teams: Team[] } };
  "team.get": { params: { teamId: string; epoch: number; since: number }; result: TeamDelta };
  "team.create": { params: { name: string; projectId?: string; as?: string }; result: { team: Team } };
  "team.invite": { params: { teamId: string; renew?: boolean }; result: { link: string; expiresAt: string } };
  "team.join": { params: { link: string; as?: string; force?: boolean }; result: { team: Team } };
  "team.leave": { params: { teamId: string }; result: Empty };
  "team.removeMember": { params: { teamId: string; memberId: string }; result: Empty };
  "team.link": { params: { teamId: string; projectId: string }; result: Empty };
  "team.do": { params: { teamId: string; command: TeamCommand }; result: { queued: boolean } };
  "team.discard": { params: { teamId: string; commandId: string }; result: Empty };
  "team.host": { params: { teamId: string }; result: { team: Team } };
}
