import assert from "node:assert/strict";
import test from "node:test";

import { caughtUp, namesApart } from "./lists.ts";

test("what was heard while a list was on its way counts for more than the list", () => {
  const item = (id: string, at = 0) => ({ id, at });
  const heard = new Map([["b", item("b", 2)], ["c", null], ["d", item("d")]]);
  assert.deepEqual(caughtUp([item("a"), item("b"), item("c")], heard), [item("a"), item("b", 2), item("d")]);
  assert.deepEqual(caughtUp([], new Map()), []);
});

test("projects of the same name are told apart by their folders", () => {
  const names = (...projects: [name: string, path: string][]) =>
    [...namesApart(projects.map(([name, path], i) => ({ id: String(i), name, path }))).values()];
  assert.deepEqual(names(["web", "C:\\a\\web"], ["api", "C:\\a\\api"]), []);
  assert.deepEqual(names(["web", "C:\\a\\web"], ["web", "C:\\b\\web"], ["api", "C:\\a\\api"]), ["web (a)", "web (b)"]);
  assert.deepEqual(names(["web", "/x/a/web"], ["web", "/y/a/web"]), ["web (x/a)", "web (y/a)"]);
  // One of them was given the name of the other.
  assert.deepEqual(names(["web", "/x/web"], ["web", "/x/old"]), ["web (web)", "web (old)"]);
  assert.deepEqual(names(["web", "/web"], ["web", "/x/web"]), ["web (/)", "web (x)"]);
});
