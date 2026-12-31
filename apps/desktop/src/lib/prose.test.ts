import assert from "node:assert/strict";
import test from "node:test";

import { block, cut } from "./prose.ts";
import { reader } from "./reader.ts";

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

/** Just enough of a page for one paragraph with links and pictures in it. */
function paragraph(html: string): HTMLElement {
  const element = (tagName: string, attributes = "") => {
    const has = new Map([...attributes.matchAll(/([\w-]+)="([^"]*)"/g)].map((m) => [m[1]!, m[2]!]));
    const childNodes: unknown[] = [];
    return {
      nodeType: 1, tagName, className: "", childNodes, getAttribute: (name: string) => has.get(name) ?? null, hasAttribute: (name: string) => has.has(name),
      get textContent(): string { return childNodes.map((node) => (node as Node).textContent).join(""); },
    };
  };
  const root = element("P");
  const open = [root];
  for (const [, end, tag, attributes, text] of html.trim().replace(/^<p>|<\/p>$/g, "").matchAll(/<(\/?)(\w+)([^>]*)>|([^<]+)/g)) {
    if (text !== undefined) open.at(-1)!.childNodes.push({ nodeType: 3, textContent: text });
    else if (end) open.pop();
    else {
      const made = element(tag!.toUpperCase(), attributes);
      open.at(-1)!.childNodes.push(made);
      if (tag !== "img") open.push(made);
    }
  }
  return root as unknown as HTMLElement;
}

test("addresses are written back as they stood in the text", () => {
  for (const text of [
    "보기: [문서](문서/가이드.md) 참고", "![그림](이미지/화면.png)", "[a](<내 문서.md>)", "[a](<내 문서.md> \"제목\")", "https://ko.wikipedia.org/wiki/한글 참고",
    "[![그림](그림.png)](링크.md)", "[a](%ED%95%9C.md)", "[a](plain.md)", "https://example.com/a_b",
  ]) assert.equal(block(paragraph(reader.parse(text, { async: false }) as string)), text);
  // The address of a reference is written out where it is used.
  assert.equal(block(paragraph(reader.parse("[a][r]\n\n[r]: 한글.md", { async: false }) as string)), "[a](한글.md)");
});

test("a text with nothing in it has no parts", () => {
  assert.deepEqual(cut("")?.raws, []);
});
