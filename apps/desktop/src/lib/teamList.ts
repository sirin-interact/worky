// A team's list as this window has it: made from the deltas its daemon sends.

import type { TeamDelta, TeamItem, TeamMember } from "@worky/protocol";

export interface TeamList {
  epoch: number;
  rev: number;
  items: Record<string, TeamItem>;
  members: Record<string, TeamMember>;
}

export const EMPTY: TeamList = { epoch: 0, rev: 0, items: {}, members: {} };

export function applyDelta(list: TeamList, delta: TeamDelta): TeamList {
  // An answer that was overtaken by a later one.
  if (!delta.reset && (delta.epoch !== list.epoch || delta.rev < list.rev)) return list;
  const items = delta.reset ? {} : { ...list.items };
  const members = delta.reset ? {} : { ...list.members };
  for (const item of delta.items) items[item.id] = item;
  for (const member of delta.members) members[member.id] = member;
  for (const id of delta.removed) delete items[id];
  for (const id of delta.left) delete members[id];
  return { epoch: delta.epoch, rev: delta.rev, items, members };
}

/** What is being done, with one's own first, what is left, and what is finished, the latest first. */
export function sections(list: TeamList, me: string): Record<TeamItem["state"], TeamItem[]> {
  const all = Object.values(list.items);
  const of = (state: TeamItem["state"]) => all.filter((item) => item.state === state);
  return {
    doing: of("doing").sort((a, b) => Number(b.owner === me) - Number(a.owner === me) || a.stateAt.localeCompare(b.stateAt) || a.id.localeCompare(b.id)),
    open: of("open").sort((a, b) => a.createdAt.localeCompare(b.createdAt) || a.id.localeCompare(b.id)),
    done: of("done").sort((a, b) => b.stateAt.localeCompare(a.stateAt) || a.id.localeCompare(b.id)),
  };
}

/** A branch for an item, named after its title and not used yet. */
export function branchFor(title: string, used: Iterable<string>): string {
  const words = title.normalize("NFC").toLowerCase().replace(/[^\p{L}\p{N}]+/gu, "-").replace(/^-+|-+$/g, "");
  const name = [...words].slice(0, 40).join("").replace(/-+$/, "") || "task";
  // Windows takes no two folders whose names differ in case only.
  // And to git, a branch fix/login has a folder where a branch fix would be.
  const taken = new Set([...used].flatMap((branch) => {
    const parts = branch.toLowerCase().split("/");
    return parts.map((_, i) => parts.slice(0, i + 1).join("/"));
  }));
  for (let n = 1; ; n++) {
    const candidate = n === 1 ? name : name + "-" + n;
    if (!taken.has(candidate)) return candidate;
  }
}

// A command line has room for some 32,000 characters on Windows.
const NOTES_ROOM = 8000;

/** What an agent is told about an item. The latest notes matter most. */
export function promptFor(item: TeamItem, nameOf: (id: string) => string, heading: string): string {
  let room = NOTES_ROOM;
  const notes: string[] = [];
  for (const note of [...item.notes].reverse()) {
    const line = `- ${nameOf(note.by)}: ${note.text}`;
    if ((room -= line.length) < 0) break;
    notes.unshift(line);
  }
  return [item.title, item.body, notes.length ? heading + "\n" + notes.join("\n") : ""].filter(Boolean).join("\n\n");
}
