import assert from "node:assert/strict";
import test from "node:test";

import { cut } from "./prose.ts";

test("a text is cut into parts that add up to it again", () => {
  const text = "---\ntitle: T\n---\n# One\n\nA line\nand another.\n\n* a\n    * b\n\n[r]: https://example.invalid\n\n<details>\n\nx\n\n</details>\n";
  const parts = cut(text)!;
  assert.equal(parts.front, "---\ntitle: T\n---\n");
  assert.equal(parts.front + parts.raws.join(""), text);
  assert.equal(parts.raws.length, parts.whole.length);
  // Each part stands behind a mark that carries its number and a word the text cannot know.
  assert.equal(parts.html.match(new RegExp(`<i data-part="${parts.tag}-\\d+"></i>`, "g"))?.length, parts.raws.length);
});

test("a part with HTML that the page does not show whole is not written in", () => {
  const whole = (text: string) => cut(text)!.whole.join();
  for (const text of ["H<sub>2</sub>O<br>x", "**a** `<name>`", "a < b"]) assert.equal(whole(text), "true", text);
  for (const text of ["a <!-- b --> c", "Use <name> here", '<a name="x"></a>y', '- a\n\n  <div align="center">\n\n  b\n\n  </div>']) assert.equal(whole(text), "false", text);
});

test("what stands behind a fence is kept with its code", () => {
  assert.deepEqual(cut('```js title="a.js" {1,3}\nx\n```\n\n- a\n  ```\n  b\n  ```\n')!.infos, ['js title="a.js" {1,3}', ""]);
});

test("a text with nothing in it has no parts", () => {
  assert.deepEqual(cut("")?.raws, []);
});
