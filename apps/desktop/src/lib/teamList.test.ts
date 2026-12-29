import assert from "node:assert/strict";
import { test } from "node:test";

import type { TeamDelta, TeamItem } from "@worky/protocol";

import { applyDelta, branchFor, EMPTY, promptFor, sections } from "./teamList.ts";

const item = (id: string, more: Partial<TeamItem> = {}): TeamItem => ({
  id, title: id, body: "", state: "open", owner: "", branch: "", by: "a", createdAt: "2026-12-29T10:00:00Z", stateAt: "2026-12-29T10:00:00Z",
  notes: [], textRev: 1, rev: 1, ...more,
});
const delta = (more: Partial<TeamDelta>): TeamDelta => ({ epoch: 7, rev: 1, reset: false, items: [], removed: [], members: [], left: [], ...more });

test("a list follows its deltas", () => {
  const whole = applyDelta(EMPTY, delta({ reset: true, rev: 3, items: [item("one"), item("two")] }));
  const next = applyDelta(whole, delta({ rev: 5, items: [item("two", { state: "doing" })], removed: ["one"] }));
  assert.deepEqual(Object.keys(next.items), ["two"]);
  assert.equal(next.items.two!.state, "doing");
  assert.equal(whole.items.one!.id, "one", "the list of before is left alone");
  assert.equal(applyDelta(next, delta({ rev: 4, items: [item("one")] })), next, "an answer that was overtaken");
  assert.equal(applyDelta(next, delta({ epoch: 8, rev: 9, items: [item("x")] })), next, "a delta of another line");
  assert.deepEqual(Object.keys(applyDelta(next, delta({ epoch: 8, rev: 1, reset: true, items: [item("x")] })).items), ["x"]);
});

test("what is mine comes first, and what was finished last", () => {
  const list = applyDelta(EMPTY, delta({ reset: true, items: [
    item("theirs", { state: "doing", owner: "b" }), item("mine", { state: "doing", owner: "a", stateAt: "2026-12-29T12:00:00Z" }),
    item("early", { state: "done" }), item("late", { state: "done", stateAt: "2026-12-29T11:00:00Z" }),
  ] }));
  const { doing, done } = sections(list, "a");
  assert.deepEqual([doing.map((i) => i.id), done.map((i) => i.id)], [["mine", "theirs"], ["late", "early"]]);
});

test("a branch is named after the title", () => {
  assert.equal(branchFor("로그인 오류: 다시 시도하면 멈춤!", []), "로그인-오류-다시-시도하면-멈춤");
  assert.equal(branchFor("Fix ../../etc and @{x}~1", []), "fix-etc-and-x-1");
  assert.equal(branchFor("Fix", ["fix", "FIX-2"]), "fix-3");
  assert.equal(branchFor("Fix", ["fix/login", "fix-2/a/b"]), "fix-3");
  assert.equal(branchFor("!!!", []), "task");
  assert.ok(branchFor("a".repeat(300), []).length <= 40);
});

test("a prompt has the latest notes and stays short", () => {
  const notes = Array.from({ length: 20 }, (_, i) => ({ id: "n" + i, by: i % 2 ? "a" : "gone", at: "", text: i + " " + "x".repeat(900) }));
  const text = promptFor(item("Fix it", { body: "Details", notes }), (id) => (id === "a" ? "Ann" : "?"), "Notes:");
  assert.ok(text.startsWith("Fix it\n\nDetails\n\nNotes:\n"));
  assert.ok(text.includes("- Ann: 19 ") && !text.includes(": 0 ") && text.length < 9000);
  assert.equal(promptFor(item("Fix it"), () => "", "Notes:"), "Fix it");
});
