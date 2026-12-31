// How Markdown is read everywhere in the app: as GitHub does, with formulas.
// Without a word about them "\(" would be a bracket, and "_" the start of
// something slanted. And with a few rules for Korean, whose particles stand right
// behind a word: the rules of Markdown were made for spaces there.

import { Marked, Renderer, type RendererObject, type TokenizerAndRendererExtension, type TokenizerObject, type Tokens } from "marked";

/** A formula. Its raw has the signs around it. */
export interface Formula extends Tokens.Generic {
  type: "formula" | "formulaBlock";
  raw: string;
  tex: string;
  /** It stands by itself, and is as large as it needs to be. */
  display: boolean;
}

/** Whether what stands between two single dollars is a formula, and no two prices or names of a shell. */
function isFormula(tex: string): boolean {
  if (/^[\s)]|\s$|`/.test(tex)) return false;
  // Words in a row are a sentence, unless there is a sign that only formulas have.
  return /[\\^_{}=]/.test(tex) || !/[A-Za-z]{2,}[ ,.]+[A-Za-z]{2,}|[가-힣ぁ-ヿ一-鿿]/.test(tex);
}

const INLINE: [open: string, find: RegExp, display: boolean][] = [
  ["$$", /^\$\$(?!\$)((?:\\[\s\S]|[^\\$]|\$(?!\$))+?)\$\$(?!\$)/, true],
  ["$", /^\$(?!\$)((?:\\[^\n]|[^\\$\n]|\n(?!\s*\n))+?)\$(?![\w${(])/, false],
  ["\\(", /^\\\(((?:[^\\]|\\(?!\)))+?)\\\)/, false],
  ["\\[", /^\\\[((?:[^\\]|\\(?!\]))+?)\\\]/, true],
];

function inline(src: string, all: boolean): Formula | undefined {
  for (const [open, find, display] of INLINE) {
    if (!src.startsWith(open) || !all && open.startsWith("\\")) continue;
    const [raw, tex] = find.exec(src) ?? [];
    if (raw && tex!.trim() && !/\n\s*\n/.test(tex!) && (open !== "$" || isFormula(tex!))) return { type: "formula", raw, tex: tex!.trim(), display };
  }
  return undefined;
}

// The ones with a backslash are for conversations alone. In a file, as on GitHub,
// "\(" is a bracket.
const BLOCK = [
  /^ {0,3}\$\$((?:\\[\s\S]|[^\\$]|\$(?!\$))+?)\$\$[ \t]*(?:\n+|$)/,
  /^ {0,3}\\\[((?:[^\\]|\\(?!\]))+?)\\\][ \t]*(?:\n+|$)/,
];

const attribute = (text: string) => text.replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
/** How a formula was written, for whoever writes the page back. As it stands, what cleans a page could take it for a trick. */
const rawOf = (raw: string) => encodeURIComponent(raw.replace(/\n+$/, "").replace(/[\ud800-\udfff]/gu, "\ufffd"));
/** A formula on a page made of HTML. The page draws it later, from what stands in it. */
const html = (tag: "div" | "span") => (token: Tokens.Generic) =>
  `<${tag} class="tex"${(token as Formula).display ? ' data-display=""' : ""} data-raw="${rawOf(token.raw)}">${attribute((token as Formula).tex)}</${tag}>${tag === "div" ? "\n" : ""}`;

const formulas = (all: boolean): TokenizerAndRendererExtension[] => [
  {
    name: "formulaBlock",
    level: "block",
    // Only the paragraph that is being read can end for it. To look any further
    // each time takes very long in a large file.
    start(src) {
      const end = src.search(/\n[ \t]*\n/);
      return (all ? /\n {0,3}(?:\$\$|\\\[)/ : /\n {0,3}\$\$/).exec(end < 0 ? src : src.slice(0, end))?.index;
    },
    tokenizer(src): Formula | undefined {
      for (const find of all ? BLOCK : BLOCK.slice(0, 1)) {
        const [raw, tex] = find.exec(src) ?? [];
        if (raw && tex!.trim()) return { type: "formulaBlock", raw, tex: tex!.trim(), display: true };
      }
      return undefined;
    },
    renderer: html("div"),
  },
  {
    name: "formula",
    level: "inline",
    // Not in the middle of a word, where a dollar is one: US$5.
    start: (src) => (all ? /(?<![\w$\\])\$|\\[([]/ : /(?<![\w$\\])\$/).exec(src)?.index,
    tokenizer: (src) => inline(src, all),
    renderer: html("span"),
  },
];

const BESIDE = "\u1100-\u11ff\u3040-\u30ff\u3130-\u318f\u4e00-\u9fff\uac00-\ud7a3";
const BOLD = new RegExp("^\\*\\*(?=\\S)((?:[^*`\\n]|`[^`\\n]*`|\\*(?!\\*))+)(?<!\\s)\\*\\*(?=[" + BESIDE + "])");

// What stands right behind an address and is no part of it. Other letters are, as
// in /wiki/C언어 or /React에서-시작.
const PARTICLES = "은|는|이|가|을|를|에|의|로|와|과|도|만|나|랑|에서|에게|으로|까지|부터|처럼|보다|마다|이나|이랑|라고|이라고|라는|이라는|라서|이라서|이고|이며|인데|입니다|이에요|예요|이다|다";
const ADDRESS = new RegExp(`^(?:https?:\\/\\/|www\\.)[^\\s<]*?[A-Za-z0-9/](?=(?:${PARTICLES}){1,3}[.,!?;:)\\]}"'’”」*~]*(?:[\\s<]|$))`, "i");

const korean: TokenizerObject = {
  // One ~ stands between two numbers, as in 1~2. Only two of them strike out.
  del(src) {
    return src.startsWith("~~") ? false : undefined;
  },
  // **a(b)**c ends there, although a sign is before the end and a letter after it.
  emStrong(src, _, before = "") {
    if (/[/\\.*]/.test(before)) return false; // src/** of a path
    const [raw, text] = BOLD.exec(src) ?? [];
    return raw ? { type: "strong", raw, text: text!, tokens: this.lexer.inlineTokens(text!) } : false;
  },
  url(src) {
    const address = ADDRESS.exec(src)?.[0];
    return address ? { type: "link", raw: address, text: address, href: (/^www/i.test(address) ? "http://" : "") + address, tokens: [{ type: "text", raw: address, text: address, escaped: false }] } : false;
  },
};

/** In a conversation a backslash before a dot and a letter is one of a path, such as C:\Users\me\.claude. */
const paths: TokenizerObject = {
  escape(src) {
    return /^\\\.[A-Za-z]/.test(src) ? { type: "escape", raw: "\\.", text: "\\." } : false;
  },
};

/**
 * A browser gets an address with each Korean letter as signs such as %ED. Where
 * that makes another one of it, the one in the text stands beside it, for whoever
 * writes the page back.
 */
function addressed(html: string, href: string): string {
  let given = href;
  try { given = encodeURI(href).replace(/%25/g, "%"); } catch { /* Then there is only this one. */ }
  // With these signs in it, only the browser's can be written back as it is.
  return given === href || /[<>\\\n]/.test(href) ? html : html.replace(/^<(?:a|img)/, (tag) => `${tag} data-to="${attribute(href)}"`);
}
const addresses: RendererObject = {
  link(token) { return addressed(Renderer.prototype.link.call(this, token), token.href); },
  image(token) { return addressed(Renderer.prototype.image.call(this, token), token.href); },
};

export const reader = new Marked({ gfm: true, extensions: formulas(false), tokenizer: korean, renderer: addresses });
/** The same for what is written in a conversation, where a line ends where it ends. */
export const talker = new Marked({ gfm: true, breaks: true, extensions: formulas(true), tokenizer: { ...korean, ...paths } });
