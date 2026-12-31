import assert from "node:assert/strict";
import test from "node:test";

import type { AgentAsk, AgentChoice, AgentQuestion } from "@worky/protocol";

import { answersHere, answersOf, askTitle, askToShow, choiceWords, holdsUp, nextOpen, noOf } from "./agentAsks.ts";
import { setLang } from "./i18n.ts";

const ask = (more: Partial<AgentAsk> = {}): AgentAsk => ({ id: "a", kind: "permission", at: "", here: true, choices: [{ id: "1", decision: "allow" }], ...more });
const said = (choice: Partial<AgentChoice>, kind = "permission") => choiceWords({ id: "x", decision: "allow", ...choice }, ask({ kind: kind as AgentAsk["kind"] })).join("");

setLang("en");

test("an ask stays where it is until it is answered", () => {
  const one = ask({ id: "one" });
  const two = ask({ id: "two" });
  const later = ask({ id: "later", optional: true });
  assert.equal(askToShow([one, two], undefined), one);
  assert.equal(askToShow([one, two], "two"), two);
  assert.equal(askToShow([one], "two"), one);
  assert.equal(askToShow([later, one], "later"), one, "what the agent waits for comes first");
  assert.equal(askToShow([later], "later"), later);
  assert.equal(askToShow([], "one"), undefined);
  const aside = ask({ id: "aside", taskId: "t", here: false });
  assert.equal(askToShow([aside], "aside"), aside);
  assert.equal(askToShow([aside, one], "aside"), one, "it may have its answer already");
  assert.equal(askToShow([later, aside], "aside"), aside);
});

test("only what the agent waits for holds up a message", () => {
  assert.ok(holdsUp(ask()));
  assert.ok(holdsUp(ask({ here: false })));
  assert.ok(holdsUp(ask({ taskId: "t" })));
  assert.ok(!holdsUp(ask({ taskId: "t", here: false })), "its answer may have been given in the terminal");
  assert.ok(!holdsUp(ask({ optional: true })));
});

test("only what this app understands is answered here", () => {
  assert.ok(answersHere(ask()));
  assert.ok(answersHere(ask({ kind: "trust" as AgentAsk["kind"] })));
  assert.ok(!answersHere(ask({ here: false })));
  assert.ok(!answersHere(ask({ kind: "vote" as AgentAsk["kind"] })));
  assert.ok(!answersHere(ask({ choices: [] })));
  assert.ok(!answersHere(ask({ kind: "question" })));
});

test("a choice says what it allows, and for how long", () => {
  assert.equal(said({}), "Yes");
  assert.equal(said({ rule: "pnpm test *", scope: "project" }), "Yes, and don't ask again for commands that start with pnpm test");
  assert.equal(said({ rule: "pnpm test:*", scope: "session" }), "Yes, and don't ask again for commands that start with pnpm test in this session");
  assert.equal(said({ rule: "WebFetch(domain:example.com)", scope: "user" }), "Yes, and don't ask again about WebFetch(domain:example.com) in any project");
  assert.equal(said({ mode: "edits" }), "Yes, and accept edits from now on");
  assert.equal(said({ decision: "deny", reply: true }), "No, and say what to do instead");
  assert.equal(said({ decision: "deny" }, "trust"), "No, end the session");
  assert.equal(said({ rule: "/work/shop", scope: "user" }, "trust"), "Yes, and don't ask about this folder again");
  assert.equal(said({}, "trust"), "Yes, but without the settings in the folder");
  setLang("ko");
  assert.equal(said({ rule: "pnpm test *", scope: "project" }), "예, pnpm test로 시작하는 명령은 앞으로 묻지 않기");
  assert.equal(said({ rule: "docs", scope: "session" }), "예, docs는 이 세션에서 묻지 않기");
  assert.equal(askTitle(ask({ tool: { name: "Bash", type: "command", what: "ls" } })), "Bash 명령을 실행할까요?");
  setLang("en");
});

test("Escape leads to the no that can be explained, and to none that ends the session", () => {
  assert.equal(noOf([{ id: "1", decision: "allow" }, { id: "2", decision: "deny", reply: true }]), 1);
  assert.equal(noOf([{ id: "1", decision: "allow" }, { id: "2", decision: "deny" }]), -1);
});

test("every question has its answer before any is given", () => {
  const questions = [{ id: "q1" }, { id: "q2", many: true }, { id: "q3", other: true }] as AgentQuestion[];
  assert.equal(nextOpen(questions, {}, 0), 1);
  assert.equal(nextOpen(questions, { q2: { options: ["a"] }, q3: { options: ["a"] } }, 2), 0);
  assert.equal(answersOf(questions, { q1: { options: ["a"] }, q2: { options: [] }, q3: { options: ["a"] } }), null);
  const all = { q1: { options: ["a"] }, q2: { options: ["b", "c"] }, q3: { options: ["d"], text: " my own " } };
  assert.equal(nextOpen(questions, all, 0), -1);
  assert.deepEqual(answersOf(questions, all), [
    { questionId: "q1", options: ["a"] }, { questionId: "q2", options: ["b", "c"] }, { questionId: "q3", options: [], text: "my own" },
  ]);
});
