import { test } from "node:test";
import assert from "node:assert/strict";
import type { GitRemote } from "@worky/protocol";
import { remoteAddress, remoteNameValid, syncBlock } from "./sync.ts";

const info: GitRemote = {
  remotes: ["origin"], remote: "origin", fetchUrl: "/source", pushUrl: "/source",
  branch: "main", target: "main", tracking: "origin/main", head: "abcd", dirty: false,
  known: true, ahead: 0, behind: 0, outgoing: [], incoming: [],
};

test("only offer a fast-forward into a clean worktree and editor", () => {
  assert.equal(syncBlock(info, "pull", false), "");
  assert.ok(syncBlock(info, "pull", true));
  assert.ok(syncBlock({ ...info, dirty: true }, "pull", false));
  assert.equal(syncBlock({ ...info, dirty: true }, "fetch", true), "");
  for (const state of [{ head: "" }, { branch: "" }, { behind: 1, ahead: 2 }]) {
    for (const action of ["pull", "push"] as const) assert.ok(syncBlock({ ...info, ...state }, action, false));
  }
});

test("show the chosen destination and disallow mismatched or ambiguous pushes", () => {
  const separate = { ...info, pushUrl: "/publish" };
  assert.equal(remoteAddress(separate, "push"), "/publish");
  assert.equal(remoteAddress(separate, "fetch"), "/source");
  assert.equal(syncBlock(separate, "push", false), "");
  assert.equal(syncBlock({ ...info, dirty: true, ahead: 1 }, "push", true), "");
  for (const state of [{ target: "release" }, { pushUrl: "" }, { behind: 1 }]) {
    assert.ok(syncBlock({ ...info, ...state }, "push", false));
  }
});

test("validate the remote name before updating Git configuration", () => {
  for (const name of ["origin", "fork_1", "team-2.dev"]) assert.ok(remoteNameValid(name));
  for (const name of ["", "-bad", "x..x", "a.lock", "a.", "a b", "a/b", "a\nb", "a".repeat(101)]) {
    assert.ok(!remoteNameValid(name));
  }
});
