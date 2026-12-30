import assert from "node:assert/strict";
import test from "node:test";

import { Guard, QUIET, QUIET_TYPING } from "./agentKeys.ts";

test("keys that were meant for the message answer nothing", () => {
  const guard = new Guard(1000);
  // Someone types on, with an Enter at the end.
  for (const at of [1050, 1200, 1400, 1650, 1900, 2300]) assert.equal(guard.key(at), false, String(at));
  assert.equal(guard.left(2300), QUIET);
  // Then it is quiet for a moment, and the next key is an answer.
  assert.equal(guard.key(2300 + QUIET), true);
  assert.equal(guard.key(2300 + QUIET + 20), true, "from then on they come as fast as they like");
  assert.equal(guard.left(5000), 0);
});

test("who was typing just before gets more time, for the Enter after a thought", () => {
  const guard = new Guard(1000, 700);
  assert.equal(guard.key(1000 + QUIET + 200), false);
  assert.equal(guard.left(1700), QUIET_TYPING);
  assert.equal(guard.key(1700 + QUIET_TYPING), true);
  // Long ago is not just before.
  assert.equal(new Guard(9000, 700).key(9000 + QUIET), true);
});

test("a key that is held down never answers", () => {
  const guard = new Guard(0);
  for (let at = 400; at < 3000; at += 30) assert.equal(guard.key(at, true), false);
  assert.equal(guard.key(3010), false, "nor does what follows at once");
  assert.equal(guard.key(4000), true);
  assert.equal(guard.key(4030, true), false);
});

test("a click counts once the ask has been there for a moment", () => {
  const guard = new Guard(100);
  assert.equal(guard.click(300), false);
  assert.equal(guard.click(100 + QUIET), true);
  guard.key(550);
  assert.equal(guard.click(100 + QUIET, true), false, "a key makes one as well");
  assert.equal(guard.click(550 + QUIET, true), true);
});

test("the next ask has a guard of its own", () => {
  const first = new Guard(0);
  assert.ok(first.key(1000));
  // The second Enter of a double press meets the next ask.
  assert.equal(new Guard(1100).key(1150), false);
});
