import assert from "node:assert/strict";
import { test } from "node:test";

import { setLang } from "./i18n.ts";
import { commandOf, describeStart, installed, lastStart, lineOf, shortName, startOf, takesRequest, type Start } from "./launch.ts";
import { rememberOptions, setPref } from "./preferences.ts";
import type { Host } from "./store.ts";

setLang("en");

const host = (programs: Record<string, string>, id = "h") => ({
  config: { id }, state: "open", info: { programs, shell: "C:\\Windows\\System32\\cmd.exe" },
  taskAgents: ["claude", "codex"], capabilities: ["task.options.v1"],
}) as unknown as Host;
const both = host({ claude: "/bin/claude", codex: "/bin/codex", pwsh: "/bin/pwsh" });

test("what is picked says what runs, and how it is called", () => {
  const start: Start = { agent: "claude", options: { model: "opus", effort: "high" } };
  assert.deepEqual(commandOf(both, start), ["claude", "--model", "opus", "--effort", "high"]);
  assert.equal(lineOf(both, start), "claude --model opus --effort high");
  assert.equal(describeStart(both, start), "Claude · Opus · high");
  // Without any options it goes by its own name.
  assert.equal(describeStart(both, startOf(both, "codex")), "Codex");
  // What the device's settings say is shown, and not passed.
  const told = { ...both, info: { ...both.info, defaults: { codex: { model: "gpt-a", effort: "xhigh" } } } } as Host;
  assert.equal(describeStart(told, startOf(told, "codex")), "Codex · GPT-A · xhigh");
  assert.deepEqual(commandOf(told, startOf(told, "codex")), ["codex"]);
  assert.equal(shortName("Antigravity CLI"), "Antigravity");
});

test("a shell has a command only when it is another one than by default", () => {
  assert.equal(commandOf(both, { agent: "shell", options: {} }), undefined);
  assert.equal(lineOf(both, { agent: "shell", options: {} }), "Command Prompt");
  assert.deepEqual(commandOf(both, { agent: "shell", options: {}, shell: "pwsh" }), ["pwsh"]);
  assert.equal(describeStart(both, { agent: "shell", options: {}, shell: "pwsh" }), "PowerShell 7");
});

test("a command that was written runs as it is, and takes no request", () => {
  const written: Start = { agent: "claude", options: { model: "opus" }, written: 'claude --name "two words"' };
  assert.deepEqual(commandOf(both, written), ["claude", "--name", "two words"]);
  assert.equal(takesRequest(both, written), false);
  assert.equal(takesRequest(both, { agent: "claude", options: { model: "opus" } }), true);
  assert.equal(takesRequest(both, { agent: "shell", options: {} }), false);
  assert.equal(takesRequest(both, { agent: "gemini", options: {} }), false);
});

test("the last one that is on the device comes first", () => {
  setPref("launcher", "codex");
  rememberOptions("h", "codex", { effort: "low" });
  assert.deepEqual(lastStart(both), { agent: "codex", options: { effort: "low" } });
  assert.equal(lastStart(host({ claude: "/bin/claude" })).agent, "claude");
  assert.equal(lastStart(host({})).agent, "shell");
  assert.equal(installed(host({}), "codex"), false);
  setPref("launcher", "claude");
});
