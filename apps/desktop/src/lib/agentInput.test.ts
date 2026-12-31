import assert from "node:assert/strict";
import test from "node:test";

import { commandOf, commandsFor, mentionAt, stepBack, takesFiles, withMention } from "./agentInput.ts";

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

test("a file is named after an @", () => {
  assert.deepEqual(mentionAt("see @src/a", 10), { from: 4, query: "src/a" });
  assert.deepEqual(mentionAt("@", 1), { from: 0, query: "" });
  assert.deepEqual(mentionAt("@ab and on", 3), { from: 0, query: "ab" });
  for (const text of ["a@b.c", "see @src/a ", "no", '@"a b']) assert.equal(mentionAt(text, text.length), undefined, text);
  assert.deepEqual(withMention("see @re now", { from: 4, query: "re" }, 7, "README.md"), { text: "see @README.md now", cursor: 14 });
  assert.deepEqual(withMention("@no", { from: 0, query: "no" }, 3, "my notes.md"), { text: '@"my notes.md" ', cursor: 15 });
});

test("a picture that only stands beside a text is not sent", () => {
  const shot = { name: "image.png", type: "image/png" };
  assert.ok(takesFiles([shot], ""));
  assert.ok(!takesFiles([shot], "a\tb"));
  assert.ok(takesFiles([{ name: "a.pdf", type: "application/pdf" }], "a.pdf"));
  assert.ok(takesFiles([{ name: "photo.png", type: "image/png" }], "photo.png"));
  assert.ok(!takesFiles([], "x"));
});

test("one goes through what was sent up to its ends", () => {
  assert.deepEqual([stepBack(2, -1, 1), stepBack(2, 1, 1), stepBack(2, 0, -1), stepBack(0, -1, 1)], [0, 1, -1, -1]);
});
