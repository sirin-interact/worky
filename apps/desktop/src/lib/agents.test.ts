import assert from "node:assert/strict";
import { test } from "node:test";

import type { Session } from "@worky/protocol";

import { agentOf, isShell, labelOf, modelName, modelOf, statusOf, titleOf, worst } from "./agents.ts";
import { setLang } from "./i18n.ts";

function session(change: Partial<Session>): Session {
  return {
    id: "s_1",
    name: "claude",
    cwd: "/src/app",
    command: ["claude"],
    status: "running",
    exitCode: null,
    cols: 80,
    rows: 24,
    sizeOwner: null,
    worktree: null,
    createdAt: "2026-11-26T10:00:00Z",
    title: "",
    activity: "idle",
    activityAt: "2026-11-26T10:05:00Z",
    state: null,
    stateAt: null,
    model: "",
    ...change,
  };
}

const before = Date.parse("2026-11-26T10:04:00Z");
const after = Date.parse("2026-11-26T10:06:00Z");

test("a shell is told from an agent by its program, whatever the path", () => {
  assert.ok(isShell(session({ command: ["C:\\Program Files\\PowerShell\\7\\pwsh.exe"] })));
  assert.ok(isShell(session({ command: ["/bin/zsh", "-l"] })));
  assert.ok(!isShell(session({ command: ["claude"] })));
  assert.ok(!isShell(session({ command: ["my-own-agent", "--fast"] })));
});

test("known agents get their name and unknown ones keep their own", () => {
  assert.equal(agentOf(session({ command: ["claude"] })).name, "Claude Code");
  assert.equal(agentOf(session({ command: ["C:\\npm\\codex.cmd"] })).name, "Codex CLI");
  assert.equal(agentOf(session({ command: ["npx", "gemini"] })).name, "Gemini CLI");
  assert.equal(agentOf(session({ command: ["C:\\Tools\\agy.exe", "--model", "x"] })).name, "Antigravity CLI");
  assert.equal(agentOf(session({ command: ["my-own-agent"] })).name, "my-own-agent");
  assert.equal(agentOf(session({ command: ["bash"] })).id, "shell");
});

test("the model is read from the command line", () => {
  assert.equal(modelOf(session({ command: ["claude", "--model", "claude-fable-5-2"] })), "claude-fable-5-2");
  assert.equal(modelOf(session({ command: ["codex", "--model=o9"] })), "o9");
  assert.equal(modelOf(session({ command: ["codex", "-m", "o9"] })), "o9");
  assert.equal(modelOf(session({ command: ["claude"] })), "");
});

test("the model an agent reports is newer than its command line", () => {
  assert.equal(modelOf(session({ command: ["claude", "--model", "old"], model: "new" })), "new");
});

test("a model is called what people call it", () => {
  const names = ["claude-fable-5-2", "claude-opus-5-6-20261001", "gpt-6.3-astra", "gemini-3-pro", "opus", "o9", "local/qwen-3"];
  assert.deepEqual(names.map((id) => modelName(id)), ["Fable 5.2", "Opus 5.6", "GPT-6.3-Astra", "Gemini 3 Pro", "opus", "o9", "local/qwen-3"]);
  assert.equal(modelName("gpt-6.3-astra", [{ id: "gpt-6.3-astra", name: "Astra" }]), "Astra");
});

test("a title loses the symbol an agent animates in front of it", () => {
  assert.equal(titleOf(session({ title: "✳ 로그인 리다이렉트 수정" })), "로그인 리다이렉트 수정");
  assert.equal(titleOf(session({ title: "⠂ Fix the login redirect" })), "Fix the login redirect");
  assert.equal(titleOf(session({ title: "" })), "claude");
  assert.equal(titleOf(session({ title: "C:\\Program Files\\claude.exe" })), "claude");
  assert.equal(titleOf(session({ title: "/usr/local/bin/claude" })), "claude");
  // A shell's title is its own path, which says nothing.
  assert.equal(titleOf(session({ command: ["pwsh"], name: "pwsh", title: "C:\\pwsh.exe" })), "pwsh");
});

test("an agent that went quiet waits until it has been looked at", () => {
  assert.equal(statusOf(session({ activity: "busy" }), after), "run");
  assert.equal(statusOf(session({ activity: "idle" }), before), "wait");
  assert.equal(statusOf(session({ activity: "idle" }), after), "idle");
  assert.equal(statusOf(session({ status: "exited" }), before), "done");
  assert.equal(statusOf(session({ status: "exited" }), after), "idle");
});

test("what an agent says about itself goes before what its output suggests", () => {
  const stateAt = "2026-11-26T10:05:00Z";
  assert.equal(statusOf(session({ state: "working", stateAt, activity: "idle" }), before), "run");
  assert.equal(statusOf(session({ state: "waiting", stateAt, activity: "busy" }), after), "wait");
  assert.equal(statusOf(session({ state: "done", stateAt, activity: "busy" }), before), "done");
  assert.equal(statusOf(session({ state: "done", stateAt }), after), "idle");
  const asleep = { status: "exited", asleep: true, state: "done", stateAt } as const;
  assert.equal(statusOf(session({ ...asleep, activityAt: "2026-11-26T09:00:00Z" }), before), "done");
  assert.equal(statusOf(session({ ...asleep, activityAt: "2026-11-26T23:00:00Z" }), after), "idle");
  // Also when the user started it by hand in a shell.
  const byHand = session({ command: ["bash"], name: "bash", title: "✳ 로그인 고치기", state: "waiting", stateAt });
  assert.equal(statusOf(byHand, after), "wait");
  assert.equal(titleOf(byHand), "로그인 고치기");
});

test("a shell never asks for attention", () => {
  const shell = { command: ["bash"], name: "bash" };
  assert.equal(statusOf(session({ ...shell, activity: "busy" }), before), "idle");
  assert.equal(statusOf(session({ ...shell, activity: "idle" }), before), "idle");
  assert.equal(statusOf(session({ ...shell, status: "exited" }), before), "idle");
});

test("the state that needs the user most wins", () => {
  assert.equal(worst([]), "idle");
  assert.equal(worst(["idle", "done", "run"]), "run");
  assert.equal(worst(["run", "wait", "done"]), "wait");
});

test("a tab says what its session is about", () => {
  setLang("en");
  assert.equal(labelOf(session({ command: ["claude"], name: "claude", title: "✳ Fix the build" })), "Fix the build");
  assert.equal(labelOf(session({ command: ["claude"], name: "claude" })), "Claude Code");
  assert.equal(labelOf(session({ command: ["claude"], name: "mine", title: "✳ Fix the build" })), "mine");
  assert.equal(labelOf(session({ command: ["C:\\x\\powershell.exe"], name: "powershell", title: "C:\\x" })), "PowerShell");
  assert.equal(labelOf(session({ command: ["cmd.exe"], name: "cmd" })), "Command Prompt");
  assert.equal(labelOf(session({ command: ["htop"], name: "htop" })), "htop");
});
