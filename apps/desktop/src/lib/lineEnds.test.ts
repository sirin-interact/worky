import assert from "node:assert/strict";
import test from "node:test";

import { carryEnds, readEnds, writeEnds } from "./lineEnds.ts";

/** What is saved when a file is changed in the editor, which only knows "\n". */
function saved(raw: string, change: (text: string) => string): string {
  const { text, ends } = readEnds(raw);
  const next = change(text);
  return writeEnds(next, carryEnds(next, text, ends));
}

test("a file that nobody wrote in is what it was", () => {
  for (const raw of ["", "a", "a\nb\n", "a\r\nb\r\n", "a\nb\r\nc", "\r\n\n\r\n", "10%\r50%\r100%\ndone\n", "a\r\r\nb\n", "a\rb\r\nc\r\n"]) {
    assert.equal(saved(raw, (text) => text), raw, JSON.stringify(raw));
  }
});

test("the editor gets no CRLF, and keeps a lone carriage return", () => {
  assert.deepEqual(readEnds("a\r\nb\r\n"), { text: "a\nb\n", ends: "\r\n" });
  assert.deepEqual(readEnds("1\r2\n"), { text: "1\r2\n", ends: "\n" });
  assert.deepEqual(readEnds("a\nb\r\n").ends, ["\n", "\r\n"]);
});

test("only the lines that were written in can end in another way", () => {
  assert.equal(saved("a\nb\nc\r\nd\n", (text) => "X" + text), "Xa\nb\nc\r\nd\n");
  assert.equal(saved("a\nb\nc\r\nd\n", (text) => text.replace("c", "see")), "a\nb\nsee\r\nd\n");
  assert.equal(saved("a\nb\nc\r\nd\n", (text) => text.replace("b\n", "")), "a\nc\r\nd\n");
  // A new line ends like the one it was begun from.
  assert.equal(saved("a\nb\r\nc\n", (text) => text.replace("b", "b\nnew")), "a\nb\r\nnew\r\nc\n");
  assert.equal(saved("a\r\nb\nc", (text) => text + "\nd"), "a\r\nb\nc\nd");
  assert.equal(saved("a\r\nb\n", () => ""), "");
  assert.equal(saved("a\r\nb\r\n", (text) => text + "c\n"), "a\r\nb\r\nc\r\n");
});

test("two edits far from each other leave what is between them", () => {
  const raw = Array.from({ length: 60 }, (_, i) => i + (i % 7 ? "\n" : "\r\n")).join("");
  const next = saved(raw, (text) => text.replace("\n3\n", "\nthree\n").replace("\n55\n", "\nfifty\nfive\n"));
  assert.equal(next, raw.replace("\n3\n", "\nthree\n").replace("\n55\n", "\nfifty\nfive\n"));
});
