import assert from "node:assert/strict";
import { test } from "node:test";

import { bytesText, firstMode, readJson, readNotebook, readTable, TABLE_ROWS, viewerOf, WrittenNumber } from "./viewers.ts";

test("a file's name says how it can be shown", () => {
  assert.equal(viewerOf("C:\\a.b\\README.MD")?.id, "markdown");
  assert.equal(viewerOf("/x/logo.svg")?.text, true);
  assert.equal(viewerOf("/x/photo.JPG")?.mime, "image/jpeg");
  assert.equal(viewerOf("/x.png/notes"), undefined);
  assert.equal(viewerOf("main.ts"), undefined);
  assert.equal(viewerOf(""), undefined);
});

test("what opens as its source and what as a preview", () => {
  const mode = (path: string, markdown = "preview") => firstMode(viewerOf(path)!, markdown);
  assert.equal(mode("a.md"), "preview");
  assert.equal(mode("a.md", "split"), "split");
  assert.equal(mode("a.csv", "source"), "preview");
  assert.equal(mode("package.json"), "source");
  assert.equal(mode("index.html"), "source");
  assert.equal(mode("a.pdf", "source"), "preview");
});

test("tables with quotes, line breaks and other separators", () => {
  assert.deepEqual(readTable('이름,말\r\n"김, 철수","그는 ""네""라고\n했다"\r\n').rows, [["이름", "말"], ["김, 철수", '그는 "네"라고\n했다']]);
  assert.deepEqual(readTable("a\tb\n1\t").rows, [["a", "b"], ["1", ""]]);
  assert.deepEqual(readTable("a;b;c\n1,5;2;3").rows[1], ["1,5", "2", "3"]);
  assert.deepEqual(readTable("\ufeffa,b").rows, [["a", "b"]]);
  assert.deepEqual(readTable("").rows, []);
  assert.deepEqual(readTable('a,"open').rows, [["a", "open"]]);
});

test("a long table is cut and says so", () => {
  const long = readTable("x\n".repeat(TABLE_ROWS + 5));
  assert.equal(long.rows.length, TABLE_ROWS);
  assert.equal(long.cut, true);
  assert.equal(readTable("x\n".repeat(TABLE_ROWS)).cut, false);
});

test("a notebook's cells and what they put out", () => {
  const book = readNotebook(JSON.stringify({
    metadata: { language_info: { name: "python" } },
    cells: [
      { cell_type: "markdown", source: ["# 제목\n", "글"] },
      { cell_type: "code", execution_count: 3, source: "print(1)", outputs: [
        { output_type: "stream", text: ["\u001b[31m1\u001b[0m\n"] },
        { output_type: "display_data", data: { "image/png": "iVB\nOR", "text/plain": "<Figure>" } },
        { output_type: "error", ename: "E", evalue: "bad", traceback: [] },
        { output_type: "execute_result", data: { "application/x-unknown": {} } },
      ] },
    ],
  }));
  assert.equal(book.cells[0]!.source, "# 제목\n글");
  assert.deepEqual(book.cells[1]!.outputs.map((o) => [o.kind, o.data]), [["text", "1\n"], ["image", "iVBOR"], ["error", "E: bad"]]);
  assert.throws(() => readNotebook("{}"));
  assert.throws(() => readNotebook("not json"));
});

test("json with comments, and without losing what is in strings", () => {
  assert.deepEqual(readJson('{ // note\n "url": "http://x//y", /* z */ "a": [1, 2,], }'), { url: "http://x//y", a: [1, 2] });
  assert.deepEqual(readJson('{"a": ",]"}'), { a: ",]" });
  assert.throws(() => readJson("{ nope"));
});

test("json numbers that a number here cannot hold stay as they are written", () => {
  assert.deepEqual(readJson('{"id": 12345678901234567890, "n": [1.0, 2, -3.5], /* c */ }'), {
    id: new WrittenNumber("12345678901234567890"), n: [new WrittenNumber("1.0"), 2, -3.5],
  });
  assert.deepEqual(readJson("9007199254740993"), new WrittenNumber("9007199254740993"));
});

test("sizes people can read", () => {
  assert.deepEqual([0, 900, 2048, 5 * 1024 ** 2, 1000 * 1024].map(bytesText), ["0 B", "900 B", "2.0 KB", "5.0 MB", "1.0 MB"]);
});
