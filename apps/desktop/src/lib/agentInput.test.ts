import assert from "node:assert/strict";
import test from "node:test";

import { commandOf, commandsFor } from "./agentInput.ts";

const all = ["clear", "compact", "context", "security-review", "review"].map((name) => ({ name, text: "", hint: "" }));
const names = (text: string) => commandsFor(text, all).map((command) => command.name).join(" ");

test("commands come up while their name is typed", () => {
  assert.equal(names("/"), "clear compact context security-review review");
  assert.equal(names("/co"), "compact context");
  assert.equal(names("/re"), "review security-review");
  assert.equal(names("/compact now"), "");
  assert.equal(names("see /co"), "");
  assert.equal(names("/co\n"), "");
  assert.equal(names(""), "");
});

test("a message is a command only with its whole name", () => {
  assert.equal(commandOf("/review the last one", all)?.name, "review");
  assert.equal(commandOf("/rev", all), undefined);
  assert.equal(commandOf("/usr/bin is full", all), undefined);
});
