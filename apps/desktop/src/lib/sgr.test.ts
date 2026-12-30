import assert from "node:assert/strict";
import test from "node:test";

import { plain, sgrLines, tintOf } from "./sgr.ts";

test("an output keeps its lines, and what its colours say", () => {
  assert.deepEqual(sgrLines("\x1b[2mRUN\x1b[22m  v3\n\n \x1b[32m✓\x1b[39m a.ts"), [
    [{ text: "RUN", tint: "d" }, { text: "  v3" }], [], [{ text: " " }, { text: "✓", tint: "g" }, { text: " a.ts" }],
  ]);
  // A colour goes on in the next line, until something ends it.
  assert.deepEqual(sgrLines("\x1b[1;31ma\nb\x1b[0mc"), [[{ text: "a", tint: "r", bold: true }], [{ text: "b", tint: "r", bold: true }, { text: "c" }]]);
});

test("any colour becomes one that each theme has", () => {
  assert.deepEqual(sgrLines("\x1b[38;2;8;145;178mx\x1b[38;5;208my\x1b[38;5;244mz\x1b[48;5;1mw")[0]!.map((s) => s.tint), ["s", "y", "d", "d"]);
  assert.equal(tintOf(255, 255, 255), undefined);
  assert.equal(tintOf(200, 60, 60), "r");
  assert.equal(tintOf(60, 200, 90), "g");
  assert.equal(tintOf(180, 90, 240), "m");
  assert.equal(plain("\x1b[38;5;9mred\x1b[m and plain"), "red and plain");
});
