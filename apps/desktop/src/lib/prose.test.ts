import assert from "node:assert/strict";
import test from "node:test";

import { cut } from "./prose.ts";

test("a text is cut into parts that add up to it again", () => {
  const text = "---\ntitle: T\n---\n# One\n\nA line\nand another.\n\n* a\n    * b\n\n[r]: https://example.invalid\n\n<details>\n\nx\n\n</details>\n";
  const parts = cut(text)!;
  assert.equal(parts.front, "---\ntitle: T\n---\n");
  assert.equal(parts.front + parts.raws.join(""), text);
  assert.equal(parts.raws.length, parts.kinds.length);
  // Each part stands behind a mark that carries its number and a word the text cannot know.
  assert.equal(parts.html.match(new RegExp(`<i data-part="${parts.tag}-\\d+"></i>`, "g"))?.length, parts.raws.length);
  assert.ok(parts.kinds.includes("heading") && parts.kinds.includes("list") && parts.kinds.includes("html"));
});

test("a text with nothing in it has no parts", () => {
  assert.deepEqual(cut("")?.raws, []);
});
