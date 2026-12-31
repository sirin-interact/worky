import assert from "node:assert/strict";
import { test } from "node:test";

import { setLang } from "./i18n.ts";
import { consequences, goingOn, mayStop, type Going } from "./ownDaemon.ts";

const none: Going = { running: 0, asleep: 0, ended: 0, runs: 0, devices: 0 };

test("what goes on in a daemon is counted once", () => {
  assert.deepEqual(goingOn([], [], []), none);
  const managed = { runId: "r", taskId: "t", attemptId: "a" } as never;
  assert.deepEqual(goingOn(
    [{ status: "running" }, { status: "exited", asleep: true }, { status: "exited" }, { status: "running", managed }],
    [{ status: "running", released: false }, { status: "attention", released: false }, { status: "attention", released: true }, { status: "failed", released: false }, { status: "draft", released: false }],
    [{ connected: true }, { connected: false }],
  ), { running: 1, asleep: 1, ended: 1, runs: 2, devices: 1 });
});

test("a daemon in which nothing goes on makes room without a word", async () => {
  assert.equal(await mayStop(async () => none, () => assert.fail("asked")), true);
});

test("nothing ends without a yes, or beyond what was told", async () => {
  const one = { ...none, running: 1 };
  assert.equal(await mayStop(async () => one, async () => false), false);

  // One more was started while the question was open. Then one ended.
  const seen = [one, { ...none, running: 2 }, one];
  const told: number[] = [];
  assert.equal(await mayStop(async () => seen.shift()!, async (going) => { told.push(going.running); return true; }), true);
  assert.deepEqual(told, [1, 2]);

  const lost = Error("the connection was lost");
  await assert.rejects(mayStop(() => Promise.reject(lost), async () => true), lost);
});

test("the question says what is lost and what is not", () => {
  setLang("en");
  assert.equal(consequences({ ...none, running: 1 }), "1 running session ends. Conversations stay.");
  assert.equal(consequences({ ...none, devices: 2 }), "2 connected devices are cut off for a moment.");
  assert.equal(consequences({ ...none, ended: 2 }), "2 ended sessions lose their output.");
  setLang("ko");
  assert.equal(consequences({ ...none, running: 3, asleep: 1, runs: 1 }),
    "실행 중인 세션 3개가 종료됩니다. 병렬 작업 1개가 중단됩니다. 대화는 남습니다. 쉬는 에이전트 1개는 전처럼 탭을 열면 깨어납니다.");
});
