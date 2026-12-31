// Colours for code that is shown and not edited. The classes are the ones the
// editor uses, so both look the same.

import { LanguageDescription } from "@codemirror/language";
import { languages } from "@codemirror/language-data";
import { classHighlighter, highlightTree } from "@lezer/highlight";

export interface Token {
  text: string;
  cls: string;
}

export const languageOf = (path: string): LanguageDescription | null => LanguageDescription.matchFilename(languages, path);
// "text" has "tex" in it, and is none.
export const languageNamed = (name: string): LanguageDescription | null => /^(?:text|txt|plain|plaintext)$/i.test(name) ? null : LanguageDescription.matchLanguageName(languages, name, true);

/** Splits code into lines, and each line into pieces of one colour. */
export async function highlight(code: string, language: LanguageDescription): Promise<Token[][]> {
  const support = await language.load();
  const lines: Token[][] = [[]];
  let at = 0;
  const add = (to: number, cls: string) => {
    code.slice(at, to).split("\n").forEach((text, i) => {
      if (i) lines.push([]);
      if (text) lines.at(-1)!.push({ text, cls });
    });
    at = to;
  };
  highlightTree(support.language.parser.parse(code), classHighlighter, (from, to, cls) => {
    add(from, "");
    add(to, cls);
  });
  add(code.length, "");
  return lines;
}
