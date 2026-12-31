import assert from "node:assert/strict";
import { test } from "node:test";

import { abilities, argumentsFor, CLAUDE_VERSIONS, describeOptions, fit, inEffect, NEWEST } from "./options.ts";
import { joinCommand, splitCommand } from "./util.ts";

const known = { codex: [
  { id: "gpt-a", name: "GPT-A", efforts: ["low", "medium", "high", "xhigh", "max", "ultra", "persistent"], fast: true },
  { id: "gpt-b", name: "GPT-B", efforts: ["low", "medium", "high"], fast: false },
] };

test("nothing picked passes nothing", () => {
  for (const agent of ["claude", "codex", "agy", "gemini", "shell"]) assert.deepEqual(argumentsFor(agent, {}), []);
});

test("each agent is told in its own words", () => {
  assert.deepEqual(argumentsFor("claude", { model: "opus", effort: "high" }), ["--model", "opus", "--effort", "high"]);
  assert.deepEqual(argumentsFor("claude", { effort: "low", ultracode: true, fast: true }), ["--effort", "ultracode", "--settings", '{"fastMode":true}']);
  assert.deepEqual(argumentsFor("codex", { model: "gpt-a", effort: "ultra", fast: true }), ["-m", "gpt-a", "-c", "model_reasoning_effort=ultra", "-c", "service_tier=fast"]);
  assert.deepEqual(argumentsFor("gemini", { model: "pro", effort: "high", fast: true }), ["--model", "pro"]);
  assert.deepEqual(argumentsFor("agy", { model: "gemini-helium", effort: "high", fast: true }), ["--model", "gemini-helium", "--effort", "high"]);
});

test("a model that can do less lowers what was picked", () => {
  const able = abilities("codex", known, "gpt-b");
  const { options, lowered } = fit({ model: "gpt-b", effort: "ultra", fast: true, ultracode: true }, able);
  assert.deepEqual(options, { model: "gpt-b", effort: "high" });
  assert.deepEqual(lowered, { from: "ultra", to: "high" });
  assert.equal(fit({ effort: "high" }, able).lowered, undefined);
  assert.deepEqual(fit({ effort: "high" }, abilities("gemini")).options, {});
});

test("what is not picked is as the agent's own settings have it", () => {
  const saved = (efforts: Record<string, string>, model?: string) => ({ defaults: { claude: { model, efforts } } });
  assert.deepEqual(inEffect("claude", {}, saved({ "claude-opus-5-6": "xhigh" }, "opus")), { model: "opus", effort: "xhigh" });
  assert.deepEqual(inEffect("claude", { model: "sonnet" }, saved({ "claude-opus-5-6": "xhigh" }, "opus")), { model: "sonnet", effort: "medium" });
  assert.deepEqual(inEffect("claude", { effort: "low" }, saved({ "claude-opus-5-6": "xhigh" }, "opus")), { model: "opus", effort: "low" });
  // The name stands for the newest version, which an older one says nothing of.
  assert.equal(inEffect("claude", { model: "opus" }, saved({ "claude-opus-5-5": "xhigh" })).effort, "medium");
  assert.equal(inEffect("claude", { model: "opus" }, saved({ "claude-opus-5-6": "low", "claude-opus-5-10": "max" })).effort, "max");
  assert.equal(inEffect("claude", { model: "opus" }, saved({ "claude-opus-5-6": "" })).effort, "medium");
  assert.equal(inEffect("claude", { model: "claude-opus-5-5[1m]" }, saved({ "claude-opus-5-5": "high" })).effort, "high");

  const codex = { models: known, defaults: { codex: { model: "gpt-b", effort: "xhigh" } } };
  assert.deepEqual(inEffect("codex", {}, codex), { model: "gpt-b", effort: "high" });
  assert.equal(inEffect("codex", { model: "gpt-a" }, codex).effort, "xhigh");
  assert.equal(inEffect("codex", { model: "gpt-c" }, { models: { codex: [{ id: "gpt-c", name: "C", efforts: ["low"], effort: "low", fast: false }] } }).effort, "low");
  // Nothing is made up for what is not known.
  assert.equal(describeOptions(inEffect("claude", {}, {}), []), "");
  assert.equal(inEffect("claude", { model: "claude-opus-4-1" }, {}).effort, undefined);
});

test("a version of a Claude model can be picked, with what that one can do", () => {
  const { models } = abilities("claude");
  for (const [id, name] of [["claude-opus-4-7", "Opus 4.7"], ["claude-opus-4-8", "Opus 4.8"], ["claude-opus-5-5", "Opus 5.5"], ["claude-opus-5-6", "Opus 5.6"]]) {
    assert.equal(models.find((m) => m.id === id)?.name, name);
    assert.deepEqual(argumentsFor("claude", { model: id }), ["--model", id]);
  }
  assert.equal(new Set(models.map((m) => m.id)).size, models.length);
  for (const id of NEWEST) assert.ok(CLAUDE_VERSIONS.some((m) => m.id === id), id);
  assert.equal(inEffect("claude", { model: "claude-opus-4-7" }).effort, "xhigh");
  const old = abilities("claude", {}, "claude-opus-4-6");
  assert.deepEqual(fit({ effort: "xhigh", fast: true, ultracode: true }, old), { options: { effort: "high" }, lowered: { from: "xhigh", to: "high" } });
  assert.deepEqual(fit({ effort: "high", fast: true }, abilities("claude", {}, "claude-haiku-4-5")).options, {});
  assert.equal(abilities("claude", {}, "claude-opus-5-5").fast, true);
});

test("a model of Antigravity that names its effort takes no other", () => {
  assert.equal(abilities("agy").efforts.length, 5);
  assert.deepEqual(fit({ model: "gemini-helium-low", effort: "high" }, abilities("agy", known, "gemini-helium-low")).options, { model: "gemini-helium-low" });
});

test("an unknown model gets the steps every model has", () => {
  assert.equal(abilities("codex", known, "typed-by-hand").efforts.length, 5);
  assert.equal(abilities("codex", undefined).models.length, 0);
  assert.equal(abilities("claude", known, "sonnet").fast, false);
});

test("a command survives being shown and read again", () => {
  for (const args of [["claude", "--settings", '{"fastMode":true}'], ["C:\\Program Files\\x.exe", "a b", "it's"], ["", "x"]]) {
    assert.deepEqual(splitCommand(joinCommand(args)), args);
  }
});

test("options in a few words", () => {
  assert.equal(describeOptions({ model: "gpt-a", effort: "high", fast: true }, known.codex), "GPT-A · high · fast");
  assert.equal(describeOptions({}, []), "");
});
