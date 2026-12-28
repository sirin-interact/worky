import assert from "node:assert/strict";
import test from "node:test";

import type { DaemonClient } from "./daemon.ts";
import { changed, reconnected, watchDir } from "./watch.ts";

/** A daemon that answers when it is told to. */
function daemon(id: number) {
  const asked: { method: string; answer: () => Promise<void> }[] = [];
  const request = (method: string) => new Promise((resolve) => {
    asked.push({ method, answer: async () => { resolve({ watch: id }); await new Promise((done) => setTimeout(done)); } });
  });
  return { client: { request } as unknown as DaemonClient, asked };
}

test("what changed before the watch began is looked at once it does", async () => {
  const { client, asked } = daemon(1);
  const heard: (string[] | null)[] = [];
  const stop = watchDir(client, "local", "/a", (names) => heard.push(names));
  // The daemon does not know of the watch yet, so it says nothing.
  changed("local", { watch: 1, names: ["early"] });
  assert.deepEqual(heard, []);
  await asked[0]!.answer();
  assert.deepEqual(heard, [null]);
  changed("local", { watch: 1, names: ["one.ts"] });
  assert.deepEqual(heard, [null, ["one.ts"]]);
  stop();
  assert.equal(asked.at(-1)!.method, "fs.unwatch");
  changed("local", { watch: 1, names: ["late"] });
  assert.equal(heard.length, 2);
});

test("a directory is watched once for all who care, and again on a new connection", async () => {
  const first = daemon(2);
  let calls = 0;
  const stops = [watchDir(first.client, "local", "/b", () => calls++), watchDir(first.client, "local", "/b", () => calls++)];
  assert.equal(first.asked.length, 1);
  await first.asked[0]!.answer();
  assert.equal(calls, 2);
  const second = daemon(3);
  reconnected("local", second.client);
  assert.equal(calls, 4);
  await second.asked[0]!.answer();
  assert.equal(calls, 6);
  changed("local", { watch: 2, names: ["x"] });
  assert.equal(calls, 6);
  stops.forEach((stop) => stop());
});

test("a watch nobody waits for any more is given back", async () => {
  const { client, asked } = daemon(4);
  let calls = 0;
  watchDir(client, "local", "/c", () => calls++)();
  await asked[0]!.answer();
  assert.deepEqual([asked.map((a) => a.method), calls], [["fs.watch", "fs.unwatch"], 0]);
});
