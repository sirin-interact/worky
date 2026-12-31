import assert from "node:assert/strict";
import test from "node:test";

import type { Token, Tokens } from "marked";

import { reader, talker, type Formula } from "./reader.ts";

function formulas(text: string): string[] {
  const out: string[] = [];
  talker.walkTokens(talker.lexer(text), (token: Token) => {
    if (token.type === "formula" || token.type === "formulaBlock") out.push(((token as Formula).display ? "D " : "") + (token as Formula).tex);
  });
  return out;
}

test("formulas are found in each way to write them", () => {
  const cases: Record<string, string[]> = {
    "The sum $x_1 + x_2$ is.": ["x_1 + x_2"],
    "값은 $x$이고 $y$는": ["x", "y"],
    "\\(a_1 * b_1 * c_1\\)": ["a_1 * b_1 * c_1"],
    "$$\n\\frac{a}{b}\n$$": ["D \\frac{a}{b}"],
    "One line:\n$$x^2$$\nand on": ["D x^2"],
    "\\[ E = mc^2 \\]": ["D E = mc^2"],
    "\\[\na \\\\[2pt]\nb\n\\]": ["D a \\\\[2pt]\nb"],
    "in it $$x$$ too": ["D x"],
    "- a\n\n  $$\n  x\n  $$\n": ["D x"],
    "| a |\n|---|\n| $x^2$ |": ["x^2"],
    "**so $a*b$**": ["a*b"],
    "$\\$5$ is money": ["\\$5"],
    "($n$)": ["n"],
    "$\\text{two words}$": ["\\text{two words}"],
  };
  for (const [text, want] of Object.entries(cases)) assert.deepEqual(formulas(text), want, text);
});

test("money, names of a shell and code are no formulas", () => {
  for (const text of [
    "It costs $5 to $10.", "$5, $10 and $15", "US$5 or US$6", "$HOME/bin:$PATH", "between $5-$10", "`$x$` and `\\(y\\)`", "```\n$$x$$\n```",
    "a $ b $ c", "\\$x\\$", "$", "$$", "$$$$", "$$\nnot yet over", "\\( nor this", "$one word and two$", "$5는 비싸고 10$", "${HOST}:${PORT}", "PATH=${PATH}:${HOME}/bin", "$(nproc)/$(uptime)", "a[0] \\\\[x\\\\]",
    "costs $20 with `price$`", "Price ($), tax ($)",
  ]) assert.deepEqual(formulas(text), [], text);
});

test("the parts of a text with formulas add up to it", () => {
  for (const text of ["a\n$$\nx\n$$\nb $y$ c\n\n\\[z\\]\n", "$$x$$ and more\n\n- $a$\n- \\(b\\)\n"]) assert.equal(reader.lexer(text).map((token) => token.raw).join(""), text);
});

test("a formula cannot bring HTML into a page", () => {
  const html = reader.parse('$<img src=x onerror="y">_1$', { async: false }) as string;
  assert.doesNotMatch(html, /<img/);
  assert.match(html, /^<p><span class="tex" data-raw="%24%3Cimg/);
});

test("in a file a bracket with a backslash is a bracket", () => {
  assert.equal(reader.parse("First Out \\(FIFO\\), see \\[1\\]"), "<p>First Out (FIFO), see [1]</p>\n");
  assert.match(reader.parse("\\[\nx\n\\]") as string, /^<p>\[/);
});

test("a large file is read soon, and its parts add up", () => {
  const text = "A paragraph with some words in it, and a price of $5.\n\n".repeat(20000);
  const begun = performance.now();
  assert.equal(reader.lexer(text).map((token) => token.raw).join(""), text);
  const took = performance.now() - begun;
  assert.ok(took < 3000, `it took ${took} ms`);
  for (const text of ["값 $$x$$ 은\n", "x\\[1\\] is\n", "a\n  $$\nb\n  $$\nc\n"]) for (const each of [reader, talker]) {
    assert.equal(each.lexer(text).map((token) => token.raw).join(""), text, text);
  }
});

test("a long text without an end to its formula is read soon", () => {
  const begun = performance.now();
  for (const text of ["$".repeat(20000), "$a ".repeat(20000), "\\(".repeat(20000), "$$" + "a\\".repeat(20000), "\\[" + "x ".repeat(20000), "\n$$ a".repeat(4000)]) talker.lexer(text);
  const took = performance.now() - begun;
  assert.ok(took < 3000, `it took ${took} ms`);
});

test("a table keeps its cells", () => {
  const table = talker.lexer("| a | b |\n|---|---|\n| $x$ | 1 |\n")[0] as Tokens.Table;
  assert.equal(table.rows[0]!.length, 2);
});

/** The text as the names of its pieces, such as strong(a)b. */
function pieces(text: string): string {
  const say = (tokens: Token[]): string => tokens.map((token) => {
    const inner = "tokens" in token && token.tokens ? say(token.tokens) : (token as Tokens.Text).text ?? token.raw;
    return token.type === "text" || token.type === "paragraph" ? inner : token.type === "escape" ? (token as Tokens.Escape).text : `${token.type}(${inner})`;
  }).join("");
  return say(talker.lexer(text));
}

test("Korean stands right behind words", () => {
  const cases: Record<string, string> = {
    "1~2시간, 길면 3~4시간": "1~2시간, 길면 3~4시간",
    "~~지움~~ 남음": "del(지움) 남음",
    "**`config.ts`**를 고침": "strong(codespan(config.ts))를 고침",
    "**값(value)**은 **100%**로": "strong(값(value))은 strong(100%)로",
    "**굵게** 쓰고 **또**": "strong(굵게) 쓰고 strong(또)",
    "2 ** 3 ** 4은": "2 ** 3 ** 4은",
    "http://localhost:3000입니다": "link(http://localhost:3000)입니다",
    "https://a.dev/pull/12에서 봄": "link(https://a.dev/pull/12)에서 봄",
    "https://velog.io/@me/React에서-상태관리": "link(https://velog.io/@me/React에서-상태관리)",
    "https://ko.wikipedia.org/wiki/C언어 참고": "link(https://ko.wikipedia.org/wiki/C언어) 참고",
    "(https://a.dev/docs/에서는)": "(link(https://a.dev/docs/)에서는)",
    "src/**와 test/**를 제외": "src/**와 test/**를 제외",
    "https://ko.wikipedia.org/wiki/한글 참고": "link(https://ko.wikipedia.org/wiki/한글) 참고",
    "C:\\Users\\me\\.claude": "C:\\Users\\me\\.claude",
    "1\\. 하나": "1. 하나",
  };
  for (const [text, want] of Object.entries(cases)) assert.equal(pieces(text), want, text);
});
