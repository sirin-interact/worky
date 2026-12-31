import assert from "node:assert/strict";
import test from "node:test";

import { anyUnsent, draftsOf, dropDrafts, holdsUnsent } from "./unsent.ts";

test("a text that was begun counts while it can still be sent", () => {
  const there = new Set(["a"]);
  const kept = draftsOf((key) => there.has(key));
  assert.equal(anyUnsent(), false);
  kept.set("a", "  \n");
  kept.set("b", "for something that is gone");
  assert.equal(anyUnsent(), false);
  kept.set("a", "word");
  assert.equal(anyUnsent(), true);
  there.delete("a");
  assert.equal(anyUnsent(), false);
});

test("what takes the place of something does not get its texts", () => {
  const [prompts, messages] = [draftsOf(() => true), draftsOf(() => true)];
  prompts.set("task", "one");
  messages.set("task", "two");
  messages.set("other", "three");
  dropDrafts("task");
  assert.deepEqual([[...prompts], [...messages]], [[], [["other", "three"]]]);
  messages.clear();
  assert.equal(anyUnsent(), false);
});

test("a place that is let go is not asked any more", () => {
  const stop = holdsUnsent(() => true);
  assert.equal(anyUnsent(), true);
  stop();
  assert.equal(anyUnsent(), false);
});
