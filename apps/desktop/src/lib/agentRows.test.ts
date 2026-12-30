import assert from "node:assert/strict";
import test from "node:test";

import type { AgentStep, AgentTask, AgentTool } from "@worky/protocol";

import { agentsWords, asideOf, headOf, inColumns, lineOf, rowsOf, sameRow, taskWords } from "./agentRows.ts";
import { setLang } from "./i18n.ts";

const start = Date.UTC(2026, 0, 1);
let n = 0;
const step = (more: Partial<AgentStep>): AgentStep => ({ id: "s" + ++n, pos: n, kind: "text", state: "done", at: new Date(start).toISOString(), ...more });
const tool = (type: AgentTool["type"], more: Partial<AgentTool> = {}, over: Partial<AgentStep> = {}) => step({ kind: "tool", tool: { name: type, type, what: "", ...more }, ...over });
const text = (text: string) => ({ text, lines: text.split("\n").length });
const shape = (steps: AgentStep[], all = false) => rowsOf(steps, all).map((row) => (row.kind === "step" ? row.steps[0].tool?.type ?? row.steps[0].kind : row.kind + row.steps.length));

test("reads in a row are one line, and so are subagents", () => {
  const read = () => tool("read");
  assert.deepEqual(shape([read(), step({}), read(), read(), read(), tool("edit"), tool("agent"), tool("agent"), read()]), ["read", "text", "reads3", "edit", "agents2", "read"]);
  // What nobody sees does not come between them.
  assert.deepEqual(shape([read(), tool("hook", {}, { quiet: true }), step({ kind: "thinking", ms: 300 }), read()]), ["reads2"]);
  // One that failed or waits for the user is seen by itself.
  assert.deepEqual(shape([read(), tool("read", {}, { state: "failed" }), read(), tool("read", {}, { state: "waiting" })]), ["read", "read", "read", "read"]);
  // One that runs is one of them already, so that the line does not jump.
  assert.deepEqual(shape([read(), tool("read", {}, { state: "running" })]), ["reads2"]);
  // With everything shown each has its own line, and the quiet ones are there.
  assert.deepEqual(shape([read(), tool("hook", {}, { quiet: true }), read()], true), ["read", "hook", "read"]);
});

test("a line is told apart by who speaks and by what is done", () => {
  const lines = (items: Parameters<typeof rowsOf>[0]) => rowsOf(items).map(lineOf);
  assert.deepEqual(lines([step({ kind: "prompt" }), step({ kind: "command" }), step({}), tool("command")]), ["mine", "mine", "says", "does"]);
  // Several in one line are something it did as well.
  assert.deepEqual(lines([tool("read"), tool("read"), tool("agent"), tool("agent")]), ["does", "does"]);
  assert.deepEqual(lines([{ gap: "g", height: 40 }, step({ kind: "error" }), step({ kind: "compaction" })]), [undefined, undefined, undefined]);
});

test("a text in columns is told from one that is only written", () => {
  for (const text of ["\tmodified:   a.ts", "src\n├── a.ts\n└── b.ts", "NAME   STATE\nweb    up", "| a | b |\n|---|---|", "let x = y;\n        ^", "+---+\n| a |", "Name:         web\nNamespace:    default", "src\n|-- a.ts\n|   `-- b.ts\n`-- c.ts"]) assert.ok(inColumns(text), text);
  for (const text of ["", "Fix the refund.  Then test it.\nThat is all.  Thanks.", "환불 흐름을 봐 줘\n- 금액\n  - 일부", "one  slip", "a | b", "if (a) {\n  b();\n}", "First:  the form.\nThen:  the tests.", "- a\n--flag"]) assert.ok(!inColumns(text), text);
});

test("a line keeps its name while more joins it, and is drawn again only then", () => {
  const steps = [tool("read"), tool("read"), step({})];
  const [one] = rowsOf(steps.slice(0, 1));
  const [two, words] = rowsOf(steps);
  assert.equal(one!.key, two!.key);
  assert.ok(!sameRow(one!, two!));
  const again = rowsOf([...steps, step({})]);
  assert.ok(sameRow(two!, again[0]!) && sameRow(words!, again[1]!));
  assert.ok(!sameRow(words!, rowsOf([{ ...steps[2]!, state: "failed" }])[0]!));
});

test("only the newest list of things to do is open", () => {
  const todos = () => tool("todos", { todos: [{ text: "a", state: "open" }] });
  const rows = rowsOf([todos(), step({}), todos(), tool("todos")]);
  assert.deepEqual(rows.map((row) => row.kind === "step" && !!row.latest), [false, false, true, false]);
});

test("a change of a file is open until something is said after it", () => {
  const open = (steps: AgentStep[]) => rowsOf(steps).map((row) => row.kind === "step" && !!row.latest);
  const edit = () => tool("edit", { path: "a.ts" });
  assert.deepEqual(open([edit(), tool("command"), edit(), step({ kind: "thinking", text: { text: "Hm.", lines: 1 } })]), [true, false, true, false]);
  assert.deepEqual(open([edit(), step({ kind: "text" }), edit()]), [false, false, true]);
  assert.deepEqual(open([edit(), step({ kind: "prompt" })]), [false, false]);
});

test("thinking says how long it took, when that was a while", () => {
  const think = (more: Partial<AgentStep>) => step({ kind: "thinking", ...more });
  assert.deepEqual(shape([think({ ms: 12000 }), think({ ms: 400 }), think({ state: "running" }), think({ text: text("Hm.") })]), ["thinking", "thinking"]);
  assert.equal(rowsOf([think({ ms: 400 }), think({})], true).length, 1);
});

test("the end of a tool's line says what matters", () => {
  setLang("ko");
  const now = start + 8000;
  const say = (step: AgentStep, all = false) => asideOf(step, now, all);
  assert.equal(say(tool("read", { output: { text: "x", lines: 142 } })), "142줄");
  assert.equal(say(tool("todos", { todos: [{ text: "a", state: "done" }, { text: "b", state: "doing" }] })), "1/2");
  assert.equal(say(tool("command", {}, { state: "running" })), "8초");
  assert.equal(say(tool("command", { exitCode: 0 }, { ms: 300 })), "");
  assert.equal(say(tool("command", { exitCode: 2 }, { state: "failed", ms: 6000 })), "종료 코드 2 · 6초");
  assert.equal(say(tool("web", { count: 8 }, { ms: 3000 })), "결과 8개 · 3초");
  assert.equal(say(tool("mcp", {}, { ms: 1000 })), "MCP · 1초");
  assert.equal(say(tool("command", { taskId: "b1" }, { ms: 20 })), "백그라운드");
  assert.equal(say(tool("command", {}, { state: "waiting" })), "확인 대기");
  assert.equal(say(tool("question", {}, { state: "waiting" })), "답변 대기");
  assert.match(say(tool("read", { output: { text: "x", lines: 142 } }, { ms: 100 }), true), /^\d\d:00:00 · 0\.1초$/);
});

test("subagents say how many are done, and how long it has been", () => {
  setLang("ko");
  const task = (id: string, from: number, to?: number): AgentTask => ({ id, type: "agent", name: id, title: id, state: to ? "done" : "running", startedAt: new Date(start + from).toISOString(),
    ...(to ? { endedAt: new Date(start + to).toISOString() } : {}), tools: 14, tokens: 38000 });
  const steps = [tool("agent", { taskId: "a" }), tool("agent", { taskId: "b" }), tool("agent", { taskId: "c" })];
  assert.deepEqual(agentsWords(steps, [task("a", 0), task("b", 0), task("c", 0, 48000)], start + 64000), { running: true, words: "1개 끝남 · 1분 4초" });
  assert.deepEqual(agentsWords(steps, [task("a", 0, 64000), task("b", 0, 80000), task("c", 0, 48000)], start + 99000), { running: false, words: "모두 끝남 · 1분 20초" });
  // The daemon forgets the oldest ones.
  assert.deepEqual(agentsWords(steps, [task("a", 0, 5)], start), { running: false, words: "모두 끝남" });
  assert.equal(taskWords(task("a", 0), start + 64000), "도구 14 · 38k · 1분 4초");
  assert.equal(taskWords({ ...task("b", 0, 41000), type: "command", exitCode: 0 }, start), "종료 코드 0 · 41초");
});

test("a long text shows its first lines, and says how many are left", () => {
  const lines = numbersOf(39);
  assert.deepEqual(headOf(lines, 39, 8), { shown: lines.slice(0, 8), left: 31 });
  assert.deepEqual(headOf(lines.slice(0, 2), 39, 8), { shown: lines.slice(0, 2), left: 37 });
  assert.deepEqual(headOf(lines.slice(0, 9), 9, 8), { shown: lines.slice(0, 9), left: 0 });
});
const numbersOf = (n: number) => Array.from({ length: n }, (_, i) => String(i));
