// Directory watches. The daemon tells a connection when the entries of a
// directory it watches change. Several parts of the app can care about the
// same directory, so each one is watched once and shared.

import type { FsChanged } from "@worky/protocol";

import type { DaemonClient } from "./daemon.ts";

/**
 * Called when something in the directory changed. names is null when the
 * daemon cannot say what: look at everything again. ended means the directory
 * itself is gone. Once there is one again, names is null.
 */
export type Listener = (names: string[] | null, ended: boolean) => void;

interface Entry {
  hostId: string;
  path: string;
  client: DaemonClient;
  /** The daemon's id for the watch, once it has answered. */
  id: number | null;
  /** Goes up whenever an answer that is still on its way stops mattering. */
  turn: number;
  /** How long to wait before a directory that is not there is asked for again. */
  wait: number;
  listeners: Set<Listener>;
}

const byPath = new Map<string, Entry>();
const byId = new Map<string, Entry>();

// A build makes its folder again at once, and a branch may never come back.
const SOON = 300;
const AT_MOST = 5000;

const idKey = (hostId: string, id: number) => hostId + "\n" + id;

function begin(entry: Entry): void {
  const turn = ++entry.turn;
  entry.id = null;
  const client = entry.client;
  client.request("fs.watch", { path: entry.path }).then(
    (result) => {
      if (entry.turn !== turn) {
        // Nobody is waiting for this watch any more.
        client.request("fs.unwatch", { watch: result.watch }).catch(() => {});
        return;
      }
      entry.id = result.watch;
      entry.wait = SOON;
      byId.set(idKey(entry.hostId, result.watch), entry);
      // Whoever asked has looked already, but nobody heard of what changed
      // between that and now. On a busy machine that can be a while.
      for (const fn of [...entry.listeners]) fn(null, false);
    },
    (error: { code?: string }) => {
      // Not a directory, or gone. A new connection asks by itself.
      if (entry.turn === turn && error.code !== "disconnected") again(entry);
    },
  );
}

/** Asks for a directory once more a while later, as long as somebody cares. */
function again(entry: Entry): void {
  const turn = entry.turn;
  setTimeout(() => { if (entry.turn === turn) begin(entry); }, entry.wait);
  entry.wait = Math.min(entry.wait * 2, AT_MOST);
}

/** Watches a directory on a host until the returned function is called. */
export function watchDir(client: DaemonClient, hostId: string, path: string, fn: Listener): () => void {
  const key = hostId + "\n" + path;
  let entry = byPath.get(key);
  if (!entry) {
    entry = { hostId, path, client, id: null, turn: 0, wait: SOON, listeners: new Set() };
    byPath.set(key, entry);
    begin(entry);
  }
  const mine = entry;
  mine.listeners.add(fn);
  return () => {
    mine.listeners.delete(fn);
    if (mine.listeners.size > 0 || byPath.get(key) !== mine) return;
    byPath.delete(key);
    mine.turn++;
    if (mine.id !== null) {
      byId.delete(idKey(hostId, mine.id));
      mine.client.request("fs.unwatch", { watch: mine.id }).catch(() => {});
    }
  };
}

/** Passes an event from the daemon on to whoever watches that directory. */
export function changed(hostId: string, data: FsChanged): void {
  const entry = byId.get(idKey(hostId, data.watch));
  if (!entry) return;
  if (data.ended) {
    byId.delete(idKey(hostId, data.watch));
    entry.id = null;
    again(entry);
  }
  for (const fn of [...entry.listeners]) fn(data.names ?? null, data.ended === true);
}

/**
 * A new connection has none of the old one's watches. They are asked for
 * again, and everyone looks again without waiting for that.
 */
export function reconnected(hostId: string, client: DaemonClient): void {
  for (const entry of byPath.values()) {
    if (entry.hostId !== hostId) continue;
    entry.client = client;
    if (entry.id !== null) byId.delete(idKey(hostId, entry.id));
    begin(entry);
    for (const fn of [...entry.listeners]) fn(null, false);
  }
}
