import assert from "node:assert/strict";
import { test } from "node:test";
import type { Run, RunTask } from "@worky/protocol";
import type { DaemonClient } from "./daemon.ts";
import { canRequest } from "./requests.ts";
import { cancelRun, needsAnswer, RunFeed } from "./runs.ts";

test("direct tasks require support for exactly the chosen launcher", () => {
  const old = { taskAgents: ["codex"] };
  const opts = ["codex", "-m", "large", "-c", "model_reasoning_effort=high"];
  assert.equal(canRequest(old, "codex", opts, false), false);
  assert.equal(canRequest({ ...old, capabilities: ["task.options.v1"] }, "codex", opts, false), true);
  assert.equal(canRequest(old, "codex", ["codex"], false), true);
  assert.equal(canRequest(old, "codex", ["codex"], true), false);
  assert.equal(canRequest(old, "codex", ["shell"], false), false);
  assert.equal(canRequest(old, "claude", ["claude"], false), false);
  assert.equal(canRequest(null, "codex", ["codex"], false), false);
});

test("only live questions and approvals for this exact output are actionable", () => {
  const decision = { id: "d", question: "x?" };
  const task = (status: string, props = {}) => ({
    status, attempt: { outputSHA: "sha", decision: { ...decision, ...props } },
  } as RunTask);
  assert.equal(needsAnswer(task("waiting_input")), true);
  assert.equal(needsAnswer(task("running", { async: true })), true);
  assert.equal(needsAnswer(task("running", { async: true, answer: "done" })), false);
  assert.equal(needsAnswer(task("resume_ready", { answer: "done" })), false);
  assert.equal(needsAnswer(task("cancelled", { async: true })), false);
  assert.equal(needsAnswer(task("awaiting_approval", { artifactId: "other" })), false);
  assert.equal(needsAnswer(task("awaiting_approval", { artifactId: "sha" })), true);
});

test("subscribe before listing, coalesce hints, and ignore the old connection", async () => {
  const calls: string[] = [];
  const published: Run[][] = [];
  let finish!: (run: Run) => void;
  const client = { request(method: string, params: { before?: number }) {
    calls.push(method);
    if (method === "run.list") return params.before ? { runs: [{ id: "r", seq: 2, status: "attention" }] } : { runs: [], next: 5 };
    if (method === "run.get") return new Promise<Run>((resolve) => { finish = resolve; });
    return {};
  } } as Pick<DaemonClient, "request">;
  const feed = new RunFeed(client, (runs) => published.push(runs), (e) => assert.fail(String(e)));
  await feed.start();
  assert.deepEqual(calls, ["run.subscribe", "run.list", "run.list", "run.get"]);
  feed.changed({ runId: "r", seq: 4 });
  feed.changed({ runId: "r", seq: 5 });
  finish({ id: "r", seq: 5, status: "attention" } as Run);
  await Promise.resolve();
  assert.equal(calls.length, 4);
  assert.equal(published[0]?.[0]?.seq, 5);
  feed.changed({ runId: "r", seq: 4 });
  assert.equal(calls.length, 4);
  feed.changed({ runId: "r", seq: 6 });
  feed.stop();
  finish({ id: "r", seq: 6, status: "succeeded" } as Run);
  await Promise.resolve();
  assert.equal(published.length, 1);
});

test("the feed skips released history and does not show a superseded question", async () => {
  const seen: number[] = [];
  let next!: (run: Run) => void;
  const client = { request(method: string, params: { openOnly?: boolean }) {
    if (method === "run.list") {
      assert.equal(params.openOnly, true);
      return { runs: [{ id: "r", status: "attention", seq: 1 }] };
    }
    if (method === "run.get") return new Promise<Run>((resolve) => { next = resolve; });
    return {};
  } } as Pick<DaemonClient, "request">;
  const feed = new RunFeed(client, (rows) => seen.push(rows[0]?.seq ?? -1), (e) => assert.fail(String(e)));
  await feed.start(true);
  feed.changed({ runId: "r", seq: 2 });
  next({ id: "r", seq: 1, status: "attention" } as Run);
  await Promise.resolve();
  assert.deepEqual(seen, []);
  next({ id: "r", seq: 2, status: "running" } as Run);
  await Promise.resolve();
  assert.deepEqual(seen, [2]);
  feed.changed({ runId: "r", seq: 3 });
  next({ id: "r", seq: 3, released: true } as Run);
  await Promise.resolve();
  assert.deepEqual(seen, [2, -1]);
});

test("a run is stopped whatever has come of it since the menu was opened", async () => {
  const conflict = () => Object.assign(new Error("run has changed; reload before continuing"), { code: "conflict" });
  /** A daemon whose run goes on with each look at it, until it stands still or ends. */
  const daemon = (seq: number, moves: number, status = "running") => {
    const sent: number[] = [];
    const client = { async request(method: string, params: { expectedSeq?: number }) {
      if (method === "run.get") { if (moves-- > 0) seq++; return { id: "r", seq, status } as Run; }
      sent.push(params.expectedSeq!);
      if (params.expectedSeq !== seq || moves > 0) throw conflict();
      return { runId: "r", seq: seq + 1 };
    } } as Pick<DaemonClient, "request">;
    return { client, sent };
  };
  const still = daemon(4, 0);
  assert.deepEqual(await cancelRun(still.client, "s", { id: "r", seq: 4 }), { runId: "r", seq: 5 });
  assert.deepEqual(still.sent, [4]);

  const going = daemon(6, 2);
  assert.deepEqual(await cancelRun(going.client, "s", { id: "r", seq: 4 }), { runId: "r", seq: 9 });
  assert.deepEqual(going.sent, [4, 7, 8]);

  // There is nothing left to stop.
  const over = daemon(9, 0, "succeeded");
  assert.deepEqual(await cancelRun(over.client, "s", { id: "r", seq: 4 }), { runId: "r", seq: 9 });

  await assert.rejects(cancelRun(daemon(1, 100).client, "s", { id: "r", seq: 1 }), { code: "conflict" });
  const refused = { request: () => Promise.reject(Object.assign(new Error(), { code: "not_found" })) } as Pick<DaemonClient, "request">;
  await assert.rejects(cancelRun(refused, "s", { id: "r", seq: 1 }), { code: "not_found" });
});
