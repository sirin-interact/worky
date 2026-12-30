import assert from "node:assert/strict";
import test from "node:test";

import { drawn, lineAt, placesOf, short } from "./agentWindow.ts";

test("only the lines around the screen are drawn", () => {
  const places = placesOf(Array(5000).fill(40));
  assert.equal(places.at(-1), 200_000);
  const now = drawn(places, 100_000, 600, 600);
  assert.deepEqual(now, { from: 2485, to: 2531 });
  assert.deepEqual(drawn(places, 0, 600, 600), { from: 0, to: 31 });
  assert.deepEqual(drawn(places, 199_400, 600, 600), { from: 4970, to: 5000 });
  // A short way does not have it drawn again, and half of what is around does.
  assert.ok(!short(places, now, 100_100, 600, 600));
  assert.ok(short(places, now, 100_400, 600, 600));
  assert.ok(short(places, now, 99_600, 600, 600));
  // At the ends there is nothing more.
  assert.ok(!short(places, { from: 0, to: 31 }, 0, 600, 600));
  assert.ok(!short(places, { from: 4970, to: 5000 }, 199_400, 600, 600));
});

test("lines have heights of their own", () => {
  const places = placesOf([10, 500, 20, 20]);
  assert.deepEqual([-5, 0, 9, 10, 509, 510, 549, 9999].map((at) => lineAt(places, at)), [0, 0, 0, 1, 1, 2, 3, 3]);
  assert.deepEqual(drawn(places, 100, 50, 0), { from: 1, to: 2 });
  assert.deepEqual(drawn(placesOf([]), 0, 100, 100), { from: 0, to: 0 });
  assert.equal(lineAt(placesOf([]), 5), 0);
});
