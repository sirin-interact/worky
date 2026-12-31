import assert from "node:assert/strict";
import test from "node:test";

import { compare, editedLines, readPatch, signOf, type Hunk } from "./patch.ts";

const show = (hunks: Hunk[]) => hunks.map((h) => h.rows.map((r) => (signOf(r) || " ") + r.text));

test("a patch becomes rows with the numbers of both sides", () => {
  const hunks = readPatch([
    "diff --git a/x.ts b/x.ts", "index 1..2 100644", "--- a/x.ts", "+++ b/x.ts",
    "@@ -10,3 +10,4 @@ private retry()", " a", "-b", "+c", "+d", " e", "\\ No newline at end of file",
    "@@ -40 +41 @@", "-one", "+two", "",
  ].join("\n"));
  assert.equal(hunks.length, 2);
  assert.equal(hunks[0]!.title, "private retry()");
  assert.deepEqual(hunks[0]!.rows, [
    { before: 10, after: 10, text: "a" }, { before: 11, text: "b" }, { after: 11, text: "c" }, { after: 12, text: "d" }, { before: 12, after: 13, text: "e" },
  ]);
  assert.deepEqual(hunks[1]!.rows, [{ before: 40, text: "one" }, { after: 41, text: "two" }]);
});

test("a patch of several files says which is which", () => {
  const hunks = readPatch("--- a/one.ts\n+++ b/one.ts\n@@ -1 +1 @@\n-a\n+b\n--- /dev/null\n+++ b/two.ts\n@@ -0,0 +1 @@\n+c\n--- a/three.ts\n+++ /dev/null\n@@ -1 +0,0 @@\n-d\n");
  assert.deepEqual(hunks.map((h) => h.file), ["one.ts", "two.ts", "three.ts"]);
  assert.equal("file" in readPatch("@@ -1 +1 @@\n-a\n+b\n")[0]!, false);
});

test("lines that look like headers are read as text", () => {
  const [hunk] = readPatch("--- a/q.sql\n+++ b/q.sql\n@@ -1,2 +1,2 @@\n--- old comment\n+++ new\n @@ -1 +1 @@\r\n");
  assert.deepEqual(hunk!.rows.map((r) => r.text), ["-- old comment", "++ new", "@@ -1 +1 @@"]);
  assert.deepEqual(readPatch(""), []);
  assert.deepEqual(readPatch("Binary files a/x and b/x differ\n"), []);
});

test("a file in conflict is shown beside this side of the merge", () => {
  const [hunk, ...more] = readPatch([
    "diff --cc f.txt", "index 7c735d6,fce3a52..0000000", "--- a/f.txt", "+++ b/f.txt", "@@@ -1,3 -1,3 +1,6 @@@",
    "  one", "++<<<<<<< HEAD", " +ours", "++=======", "+ theirs", "++>>>>>>> x", "- gone here", " -gone there", "@@@ -9 -9 +12 @@@ next()", "- a", " -b", "++c", "",
  ].join("\n"));
  assert.deepEqual(hunk!.rows, [
    { before: 1, after: 1, text: "one" }, { after: 2, text: "<<<<<<< HEAD" }, { before: 2, after: 3, text: "ours" }, { after: 4, text: "=======" },
    { after: 5, text: "theirs" }, { after: 6, text: ">>>>>>> x" }, { before: 3, text: "gone here" },
  ]);
  assert.deepEqual(more, [{ title: "next()", file: "f.txt", rows: [{ before: 9, text: "a" }, { after: 12, text: "c" }] }]);
});

test("two texts are compared line by line", () => {
  assert.deepEqual(compare("a\nb\nc", "a\nb\nc"), []);
  assert.deepEqual(show(compare("a\nb\nc\nd", "a\nx\nc\nd\ne", 1)), [[" a", "−b", "+x", " c", " d", "+e"]]);
  assert.deepEqual(show(compare("", "new")), [["−", "+new"]]);
  const long = Array.from({ length: 30 }, (_, i) => String(i));
  const changed = long.map((line, i) => (i === 2 ? "two" : i === 25 ? "x" : line));
  const hunks = compare(long.join("\n"), changed.join("\n"));
  assert.equal(hunks.length, 2);
  assert.deepEqual(hunks[1]!.rows[0], { before: 23, after: 23, text: "22" });
});

test("a comparison rebuilds both texts, whatever the edits", () => {
  let seed = 7;
  const next = (n: number) => (seed = (seed * 1103515245 + 12345) % 2147483648) % n;
  for (let round = 0; round < 300; round++) {
    const a = Array.from({ length: next(12) }, () => "abc"[next(3)]!);
    const b = Array.from({ length: next(12) }, () => "abc"[next(3)]!);
    const rows = compare(a.join("\n"), b.join("\n"), 1000).flatMap((h) => h.rows);
    if (!rows.length) { assert.equal(a.join("\n"), b.join("\n")); continue; }
    assert.equal(rows.filter((r) => r.before !== undefined).map((r) => r.text).join("\n"), a.join("\n"));
    assert.equal(rows.filter((r) => r.after !== undefined).map((r) => r.text).join("\n"), b.join("\n"));
    rows.filter((r) => r.before !== undefined).forEach((r, i) => assert.equal(r.before, i + 1));
    rows.filter((r) => r.after !== undefined).forEach((r, i) => assert.equal(r.after, i + 1));
  }
});

test("the edge of the editor shows added lines and where some are gone", () => {
  const edited = (from: string, to: string) => editedLines(compare(from, to));
  assert.deepEqual(edited("a\nb\nc", "a\nx\ny\nc"), { added: [2, 3], removed: [] });
  assert.deepEqual(edited("a\nb\nc", "a\nc"), { added: [], removed: [2] });
  assert.deepEqual(edited("a\nb", "a"), { added: [], removed: [2] });
  assert.deepEqual(edited("a", "a"), { added: [], removed: [] });
});
