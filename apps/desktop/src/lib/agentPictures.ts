// What a conversation shows of files: they are read from the agent's device,
// and kept for a while, since a line that leaves the screen soon comes back.

import type { AgentPicture, FsStatResult } from "@worky/protocol";

import { readFile } from "./docs.ts";
import { clientOf } from "./store.ts";
import { viewerOf } from "./viewers.ts";

/** A larger picture is not shown in a conversation. It still has its tab. */
export const MOST_PICTURE = 24 * 1024 * 1024;
/** How much of what nobody looks at is kept. */
const SPARE = 48 * 1024 * 1024;

export interface Picture {
  url: string;
  /** The file it is in, on the agent's device. */
  path: string;
}
interface Kept {
  picture: Promise<Picture>;
  url: string;
  size: number;
  users: number;
}
export interface Taken {
  picture: Promise<Picture>;
  leave: () => void;
}

// The ones that were used last are at the end.
const kept = new Map<string, Kept>();

function tidy(): void {
  let spare = 0;
  for (const [key, one] of [...kept].reverse()) {
    if (one.users) continue;
    spare += one.size;
    if (spare <= SPARE) continue;
    kept.delete(key);
    URL.revokeObjectURL(one.url);
  }
}

function take(key: string, read: () => Promise<{ path: string; type: string }>, hostId: string): Taken {
  let one = kept.get(key);
  if (one) kept.delete(key);
  else {
    const made: Kept = one = { url: "", size: 0, users: 0, picture: undefined! };
    made.picture = read().then(async ({ path, type }) => {
      const file = await readFile(hostId, path, MOST_PICTURE);
      if (file === "large") throw new Error("too large");
      made.size = file.size;
      made.url = URL.createObjectURL(new Blob([file.bytes as BlobPart], { type }));
      return { url: made.url, path };
    });
    // It is asked for again when it comes back to the screen.
    made.picture.catch(() => { if (kept.get(key) === made) kept.delete(key); });
  }
  const mine = one;
  kept.set(key, mine);
  mine.users++;
  let left = false;
  return { picture: mine.picture, leave: () => {
    if (left) return;
    left = true;
    mine.users--;
    tidy();
  } };
}

/** A picture that is a part of a conversation. Its ref only says where it is in that one. */
export const takePicture = (hostId: string, sessionId: string, conversation: string, { ref, type }: AgentPicture): Taken =>
  take([hostId, sessionId, conversation, ref].join("\n"), async () => ({ ...await clientOf(hostId).request("agent.picture", { sessionId, ref }), type }), hostId);

/** One that is a file, as it is in this version. */
export const takeFile = (hostId: string, path: string, version: string): Taken =>
  take([hostId, path, version].join("\n"), async () => ({ path, type: viewerOf(path)?.mime ?? "" }), hostId);

interface Look { at: number; stat: Promise<FsStatResult | null>; now?: FsStatResult | null }
const looks = new Map<string, Look>();
const FRESH = 15_000;

/** What is at a path, or null when nothing is there. `now` has it when that is known already. */
export function lookAt(hostId: string, path: string): Look {
  const key = hostId + "\n" + path;
  const known = looks.get(key);
  if (known && Date.now() - known.at < FRESH) return known;
  // What was there is most likely there still, so it does not go and come again.
  const look: Look = { at: Date.now(), now: known?.now, stat: clientOf(hostId).request("fs.stat", { path }).catch(() => null) };
  void look.stat.then((stat) => { look.now = stat; });
  if (looks.size > 1000) looks.clear();
  looks.set(key, look);
  return look;
}
