import assert from "node:assert/strict";
import { test } from "node:test";
import type { Run } from "@worky/protocol";
import { additionalEdit, parallelPlan, splitRequest, workerCommand } from "./planning.ts";

test("one request stays direct unless separate edits and checks are clear", () => {
  for (const prompt of [
    "로그인 버튼 색상을 변경해줘",
    "병렬로 처리해줘\n- a.md: 읽고 요약\n- b.md: 수정 방법 설명",
    "병렬로\n- a.md: 고쳐줘\n- b.md: 수정하지마",
    "병렬로\n- a.md: b.md도 수정\n- c.md: 오타 수정",
    "In parallel\n- a.py: review this fix\n- b.md: edit",
    "In parallel\n- a.go: update token\n- b.md: edit",
    "In parallel\n- a.py: edit and push\n- b.md: fix",
    "In parallel\n- a.py: edit\n- b.md: should we change it?",
    "병렬로 처리해줘\n- a.md: 고쳐\n- A.md: 수정",
    "병렬로\n- a.md: 고쳐\n- ../a.md: 수정",
    "병렬로\n- a.md: 고쳐\n- b.md: 이후 수정",
    "병렬로\n- a.go: 결제 수정\n- b.go: 수정",
    "Do not run in parallel\n- a.md: edit\n- b.md: edit",
    "In parallel\n- a.py: change\n- b.md: then update",
    "In parallel\n- a.py: change\n- b.kt: format",
    "In parallel\n- a.md: fix\n- b.md: fix\nkeep these local",
    "In parallel\n- a.md: fix",
    "병렬로 해줘\n- a.md: 수정\n- b.md: 수정\n- c.md: 수정\n- d.md: 수정\n- e.md: 수정",
  ]) assert.equal(splitRequest(prompt), undefined, prompt);
});

test("bounded isolated workers keep the model and commit scope, merge is explicit", () => {
  const parts = splitRequest("병렬로 처리해줘\n- `소개.md`: 오타 수정\n- docs/faq.md: update & keep $PATH")!;
  const command = ["codex", "-m", "test", "-c", "model_reasoning_effort=high"];
  const plan = parallelPlan("project", "sha", parts, command, 8);
  assert.equal(plan.limit, 2);
  assert.equal(plan.base, "sha");
  assert.equal(plan.tasks.length, 3);
  const [first, second, join] = plan.tasks;
  assert.deepEqual(first?.command, ["codex", "exec", ...command.slice(1), "{task}"]);
  assert.deepEqual(first?.paths, ["소개.md"]);
  assert.equal(first?.strictPaths, true);
  assert.equal(first?.spec?.includes("faq.md"), false);
  assert.ok(second?.spec?.endsWith("update & keep $PATH"));
  assert.deepEqual(join?.dependsOn, ["edit-1", "edit-2"]);
  assert.equal(join?.mode, "merge");
  assert.deepEqual(join?.verify, ["git", "diff", "--check", "{input}", "{output}", "--"]);
  assert.deepEqual(workerCommand(["claude", "--model", "opus"]), ["claude", "--model", "opus", "-p", "{task}"]);
  assert.deepEqual(workerCommand(["gemini"]), ["gemini", "--prompt", "{task}"]);
  assert.deepEqual(workerCommand(["agy", "--effort", "high"]), ["agy", "--effort", "high", "--print", "{task}"]);
  assert.throws(() => workerCommand(["cmd"]));
});

test("only capable managed workers get the checkpoint and receipt instructions", () => {
  const parts = splitRequest("병렬로\n- a.md: 오타 수정\n- b.md: update examples")!;
  const cmd = ["codex"];
  const legacy = parallelPlan("p", "base", parts, cmd, 2);
  assert.ok(legacy.tasks.every((t) => !t.spec?.includes("inbox")));
  const plan = parallelPlan("p", "base", parts, cmd, 2, true);
  for (const task of plan.tasks.slice(0, 2)) {
    assert.match(task.spec!, /inbox/);
    assert.match(task.spec!, /share .+blocker/);
    assert.match(task.spec!, /ack .+applied.+skipped/);
    assert.ok(new TextEncoder().encode(task.spec).length < 4096);
  }
  assert.equal(plan.tasks[2]?.spec, undefined);
  const run = { ...plan, baseSHA: "base", status: "attention", scoped: true,
    tasks: plan.tasks.map((t) => ({ ...t, status: "blocked" })) } as Run;
  assert.match(additionalEdit(run, cmd, "c.md: fix typos", true)!.tasks[0]!.spec!, /inbox/);
});

test("Python syntax checking does not leave bytecode in the clean checkout", () => {
  const edits = splitRequest("In parallel\n- lib/a.py: edit\n- b.md: update usage")!;
  assert.deepEqual(edits[0]?.verify.slice(0, 2), ["python", "-c"]);
  assert.equal(edits[0]?.verify.at(-1), "lib/a.py");
  assert.match(edits[0]!.verify[2]!, /compile\(/);
});

test("focused package tests are repeated once on integration", () => {
  const edits = splitRequest("In parallel:\n1. lib/a.go: fix A\n2. lib/b.go: fix B")!;
  const plan = parallelPlan("project", "sha", edits, ["claude"], 2);
  assert.deepEqual(plan.tasks[0]?.verify, ["go", "-C", "lib", "test", "."]);
  assert.equal(plan.tasks.length, 4);
  assert.deepEqual(plan.tasks.at(-1)?.dependsOn, ["join"]);
});

test("append an independent edit while the previous worker needs input", () => {
  const cmd = ["codex", "-m", "test"];
  const plan = parallelPlan("p", "base", splitRequest("병렬로\n- a.md: 수정\n- b.go: 수정")!, cmd, 2);
  const run = { ...plan, tasks: plan.tasks.map((t) => ({ ...t, status: "blocked" })), baseSHA: "base", status: "attention", scoped: true } as Run;
  const snapshot = JSON.stringify(run);
  for (const invalid of ["a.md: edit", "A.md: edit", "c.md: look", "c.go: 권한 변경", "d.js: update after a.md"]) {
    assert.equal(additionalEdit(run, cmd, invalid), undefined);
  }
  assert.equal(additionalEdit(run, ["claude"], "c.md: fix"), undefined);
  const next = additionalEdit(run, cmd, "c.md: fix headings")!;
  assert.equal(JSON.stringify(run), snapshot);
  assert.equal(next.joinInto, "join");
  assert.equal(next.tasks.length, 1);
  assert.equal(next.tasks[0]?.dependsOn, undefined);
  assert.deepEqual(next.tasks[0]?.paths, ["c.md"]);
  const golang = additionalEdit(run, cmd, "pkg/c.go: fix header")!;
  assert.equal(golang.tasks.length, 2);
  assert.deepEqual(golang.tasks[1]?.dependsOn, ["join"]);
  assert.deepEqual(golang.tasks[1]?.verify, ["go", "-C", "pkg", "test", "."]);
  const three = { ...run, tasks: [...run.tasks, ...next.tasks] } as Run;
  const join = three.tasks.find((t) => t.id === "join")!;
  join.paths = [...join.paths!, "c.md"];
  const last = additionalEdit(three, cmd, "d.md: add intro")!;
  assert.deepEqual(last.tasks[0]?.id, "edit-4");
  assert.equal(additionalEdit({ ...three, tasks: [...three.tasks, ...last.tasks] } as Run, cmd, "z.md: edit"), undefined);
  assert.equal(additionalEdit({ ...run, status: "succeeded" }, cmd, "d.md: edit"), undefined);
  join.status = "preparing";
  assert.equal(additionalEdit(run, cmd, "d.md: edit"), undefined);
});
