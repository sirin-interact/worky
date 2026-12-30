import assert from "node:assert/strict";
import test from "node:test";

import type { RunTask } from "@worky/protocol";

import { parentOf, workerName, workerState } from "./workers.ts";

const task = (more: object) => ({ id: "edit-1", mode: "auto", ...more }) as unknown as RunTask;

test("a worker is named by the start of its id, and a step without an agent by what it is", () => {
  assert.equal(workerName(task({ attempt: { id: "a_lzj3k8qp" } })), "worker-lzj3");
  assert.equal(workerName(task({})), "worker");
  assert.equal(workerName(task({ id: "join", mode: "merge", attempt: { id: "a_zzzz" } })), "join");
  assert.equal(workerName(task({ id: "test-3", mode: "check" })), "test-3");
});

test("workers stand under the task they were started from", () => {
  const places = [{ key: "m", path: "/shop", main: true }, { key: "d", path: "/shop-docs", main: false }, { key: "w", path: "/shop/a_1", main: false }];
  const run = { id: "r1", tasks: [task({ attempt: { id: "a_1", worktree: "/shop/a_1" } })] };
  assert.equal(parentOf(run, places, { r1: "d" })?.key, "d");
  assert.equal(parentOf(run, places, {})?.key, "m");
  assert.equal(parentOf(run, places, { r1: "gone" })?.key, "m");
  assert.equal(parentOf(run, places, { r1: "w" })?.key, "m", "none stands under itself");
  assert.equal(parentOf(run, places.slice(1), {}), undefined);
});

test("a state is told in a word", () => {
  assert.deepEqual((["waiting_input", "blocked", "running", "verifying", "passed", "conflict", "cancelled"] as const).map(workerState), ["asks", "waits", "works", "checks", "passed", "failed", "stopped"]);
});
