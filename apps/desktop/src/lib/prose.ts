// Markdown as a document that can be written in. Its text is cut into the
// parts it is made of, and what was changed on the page is written back as
// text, part by part: a part nobody touched keeps the text it had.

import type { Tokens } from "marked";

import { reader } from "./reader.ts";

export interface Cut {
  /** Facts about the file at its top, which are not shown. */
  front: string;
  /** The text of each part, in order. Together they are the rest of the file. */
  raws: string[];
  /** Whether a part can be written back without losing something that stood in it. */
  whole: boolean[];
  /** What stands behind the fence of each block of code, in order. */
  infos: string[];
  /** The parts as HTML, each behind a mark that carries its number. */
  html: string;
  /** What the marks of this cut begin with. A file cannot guess it. */
  tag: string;
}

// HTML that comes back from the page as it was. Of any other, such as a comment,
// an attribute or a <name> meant as a word, the page does not show everything.
const KEPT = /^<\/?(?:abbr|b|br|cite|del|em|i|ins|kbd|mark|q|s|small|strong|sub|sup|u|var)\s*\/?>$/i;

/** Cuts a text into its parts, or says null where they would not add up to it again. */
export function cut(text: string): Cut | null {
  const front = /^---\r?\n[\s\S]*?\r?\n---\r?\n/.exec(text)?.[0] ?? "";
  const rest = text.slice(front.length);
  const tokens = reader.lexer(rest);
  const raws = tokens.map((token) => token.raw);
  if (raws.join("") !== rest) return null;
  const tag = Math.random().toString(36).slice(2);
  const html = tokens.map((token, i) => `<i data-part="${tag}-${i}"></i>` + reader.parser([token])).join("");
  const infos: string[] = [];
  const whole = tokens.map((token) => {
    let kept = true;
    reader.walkTokens([token], (inner) => {
      if (inner.type === "html" && !KEPT.test(inner.raw.trim())) kept = false;
      if (inner.type === "code") infos.push(inner.lang ?? "");
    });
    return kept;
  });
  return { front, raws, whole, infos, html, tag };
}

/** One thing on the page that came from the text, and the text it came from. */
export interface Unit {
  raw: string;
  /** What follows it in the text and shows nothing: blank lines, link definitions. */
  tail: string;
  /** Shown as it is, and not written in. */
  fixed: boolean;
}

const WRITABLE = new Set(["P", "H1", "H2", "H3", "H4", "H5", "H6", "UL", "OL", "BLOCKQUOTE", "PRE", "HR", "TABLE"]);

/**
 * Finds what each part became in a page made from a cut, and marks it with
 * its number. HTML in the text can hold several parts in one element. That
 * element is then one unit, and is not written in.
 */
export function arrange(root: ParentNode, parts: Cut): { units: Unit[]; head: string } {
  const units: Unit[] = [];
  let head = "";
  const number = (node: Node): number => {
    const mark = node.nodeType === 1 && (node as Element).tagName === "I" ? (node as Element).getAttribute("data-part") : null;
    return mark?.startsWith(parts.tag + "-") ? Number(mark.slice(parts.tag.length + 1)) : -1;
  };
  // Everything from one mark at the top to the next belongs together.
  let from = 0;
  let group: Node[] = [];
  const close = (to: number) => {
    const raw = parts.raws.slice(from, to).join("");
    const seen = group.filter((node) => node.nodeType === 1 || (node.nodeType === 3 && node.textContent!.trim()));
    if (!seen.length) {
      if (units.length) units.at(-1)!.tail += raw;
      else head += raw;
      group.forEach((node) => node.parentNode?.removeChild(node));
      return;
    }
    const only = seen.length === 1 && to - from === 1 && parts.whole[from] && seen[0]!.nodeType === 1 ? seen[0] as Element : null;
    const fixed = !only || !WRITABLE.has(only.tagName);
    let element = only;
    if (!element || fixed) {
      element = document.createElement("div");
      element.setAttribute("contenteditable", "false");
      group[0]!.parentNode!.insertBefore(element, group[0]!);
      group.forEach((node) => element!.appendChild(node));
    }
    element.setAttribute("data-unit", String(units.length));
    units.push({ raw, tail: "", fixed });
  };
  for (const node of [...root.childNodes]) {
    const part = number(node);
    if (part < 0) {
      group.push(node);
      continue;
    }
    close(part);
    from = part;
    group = [];
  }
  close(parts.raws.length);
  for (const mark of root.querySelectorAll(`i[data-part^="${parts.tag}-"]`)) mark.remove();
  // A page knows only the first word behind a fence. The rest is for other tools.
  const codes = root.querySelectorAll("pre > code");
  if (codes.length === parts.infos.length) codes.forEach((code, i) => code.setAttribute("data-info", parts.infos[i]!));
  return { units, head };
}

// ---- A page back into text ----

const BLOCKS = new Set(["P", "DIV", "H1", "H2", "H3", "H4", "H5", "H6", "UL", "OL", "BLOCKQUOTE", "PRE", "HR", "TABLE", "DETAILS", "FIGURE", "SECTION"]);
const isBlock = (node: Node): node is HTMLElement => node.nodeType === 1 && BLOCKS.has((node as Element).tagName);
/** What the viewer adds to a page, and the text never had. */
const added = (node: Node) => node.nodeType === 1 && /\b(code-head|alert-icon)\b/.test((node as Element).className);

/**
 * Letters that would mean something to Markdown, told to mean themselves. What
 * means nothing here stays bare, as it can mean something elsewhere: a
 * footnote [^1], a [[link]] of a wiki, the \alpha of a formula.
 */
function plain(text: string): string {
  return text.replace(/\u00a0/g, " ")
    .replace(/\\(?=[!-/:-@[-`{-~]|$)/g, "\\\\")
    .replace(/[*`]/g, "\\$&")
    .replace(/\[(?!\^[^\]\s]+\]|[^[\]]*\](?![(:[]))/g, (sign, at: number, all: string) => /^\[\[[^[\]]+\]\]/.test(all.slice(at)) ? sign : "\\" + sign)
    .replace(/~~/g, "\\~\\~")
    .replace(/(?<![\p{L}\p{N}])_|_(?![\p{L}\p{N}])/gu, "\\_")
    .replace(/<(?=[a-zA-Z/!?])/g, "\\<")
    .replace(/&(?=#?\w+;)/g, "\\&");
}

/** Marks around a text, with the spaces at its ends outside them. */
function wrap(mark: string, text: string): string {
  const core = text.trim();
  if (!core) return text;
  const at = text.indexOf(core);
  return text.slice(0, at) + mark + core + mark + text.slice(at + core.length);
}

/** The letters of something as they stand, with a line for each break. */
function letters(node: Node): string {
  if (node.nodeType === 3) return node.textContent ?? "";
  if (node.nodeType !== 1 || added(node)) return "";
  if ((node as Element).tagName === "BR") return "\n";
  return [...node.childNodes].map(letters).join("");
}

function span(code: string): string {
  const longest = Math.max(0, ...(code.match(/`+/g) ?? []).map((run) => run.length));
  const fence = "`".repeat(longest + 1);
  const edge = /^`|`$/.test(code) ? " " : "";
  return fence + edge + code.replace(/\u00a0/g, " ") + edge + fence;
}

/** Where something leads, the way the text has it. See reader.ts. */
const target = (el: Element, given: string | null) => el.getAttribute("data-to") ?? given ?? "";

function inline(node: Node): string {
  if (node.nodeType === 3) return plain(node.textContent ?? "");
  if (node.nodeType !== 1 || added(node)) return "";
  const el = node as HTMLElement;
  // A formula is drawn from its text, which is what stands in the file.
  if (el.hasAttribute("data-raw")) return decodeURIComponent(el.getAttribute("data-raw")!);
  const inner = () => [...el.childNodes].map(inline).join("");
  switch (el.tagName) {
    case "STRONG": case "B": return wrap("**", inner());
    case "EM": case "I": return wrap("*", inner());
    case "DEL": case "S": case "STRIKE": return wrap("~~", inner());
    case "CODE": return span(letters(el));
    case "BR": return "\\\n";
    case "INPUT": return "";
    case "SPAN": case "FONT": return inner();
    case "A": {
      const href = target(el, el.getAttribute("href"));
      const shown = el.textContent ?? "";
      if (!href) return inner();
      // An address written out is a link by itself.
      if (shown === href || "mailto:" + shown === href || "http://" + shown === href) {
        const [first] = (reader.lexer(shown)[0] as Tokens.Paragraph).tokens;
        return /^https?:/i.test(shown) && first?.raw !== shown ? `<${shown}>` : shown;
      }
      const title = el.getAttribute("title");
      return `[${inner()}](${/[\s()]/.test(href) ? `<${href}>` : href}${title ? ` "${title.replace(/"/g, '\\"')}"` : ""})`;
    }
    case "IMG": {
      const src = target(el, el.getAttribute("data-beside") ?? el.getAttribute("src"));
      const title = el.getAttribute("title");
      return `![${plain(el.getAttribute("alt") ?? "")}](${/[\s()]/.test(src) ? `<${src}>` : src}${title ? ` "${title.replace(/"/g, '\\"')}"` : ""})`;
    }
  }
  if (BLOCKS.has(el.tagName)) return el.outerHTML;
  // Markdown has no word for it, so it stays the HTML it was.
  const tag = el.tagName.toLowerCase();
  const attributes = [...el.attributes].filter((a) => !/^(data-unit|contenteditable|spellcheck|id|data-slug)$/.test(a.name))
    .map((a) => ` ${a.name}="${a.value.replace(/"/g, "&quot;")}"`).join("");
  return `<${tag}${attributes}>${inner()}</${tag}>`;
}

/** A run of text and what stands in it, as one paragraph. */
function paragraph(nodes: Node[]): string {
  const text = nodes.map(inline).join("").replace(/(\\\n)+$/, "").replace(/[ \t]+\n/g, "\n").replace(/\n[ \t]+/g, "\n").trim();
  // A line that would begin another kind of block is told to be text.
  return text.split("\n").map((line) => line
    .replace(/^(#{1,6}\s|>|[-+]\s|-{3,}\s*$|={3,}\s*$|_{3,}\s*$|~~~)/, "\\$1")
    .replace(/^(\d+)([.)]\s)/, "$1\\$2")).join("\n");
}

/** The same where a line cannot end, in a heading or a cell. */
const oneLine = (nodes: Node[]) => paragraph(nodes).replace(/\\\n/g, "<br>").replace(/\n/g, " ");

/** What an element holds, as the blocks it is made of. */
function flow(nodes: Node[], bullet: string): string[] {
  const out: string[] = [];
  let run: Node[] = [];
  const end = () => {
    const text = paragraph(run);
    if (text) out.push(text);
    run = [];
  };
  for (const node of nodes) {
    if (isBlock(node)) {
      end();
      const text = block(node, bullet);
      if (text) out.push(text);
    } else if (!added(node)) run.push(node);
  }
  end();
  return out;
}

const indent = (text: string, pad: string) => text.split("\n").map((line, i) => (i && line ? pad + line : line)).join("\n");

function list(el: HTMLElement, bullet: string): string {
  const ordered = el.tagName === "OL";
  let count = Number(el.getAttribute("start") ?? 1);
  const loose = [...el.children].some((li) => [...li.children].some((child) => child.tagName === "P"));
  const items: string[] = [];
  for (const child of el.children) {
    // A list set in by the browser stands beside the item it belongs to.
    if (child.tagName !== "LI") {
      if (items.length && isBlock(child)) items[items.length - 1] += "\n" + "  " + indent(block(child, bullet), "  ");
      continue;
    }
    const mark = ordered ? `${count++}. ` : bullet + " ";
    const box = child.querySelector<HTMLInputElement>(":scope > input[type=checkbox], :scope > p:first-child > input[type=checkbox]");
    const text = flow([...child.childNodes], bullet).join(loose ? "\n\n" : "\n");
    items.push(mark + indent((box ? (box.checked ? "[x] " : "[ ] ") : "") + text, " ".repeat(mark.length)));
  }
  return items.join(loose ? "\n\n" : "\n");
}

function table(el: HTMLElement): string {
  const rows = [...el.querySelectorAll("tr")].map((row) => [...row.children]);
  if (!rows.length) return "";
  const width = Math.max(...rows.map((row) => row.length));
  const cell = (item?: Element) => (item ? oneLine([...item.childNodes]).replace(/\|/g, "\\|") : "") || " ";
  const line = (cells: string[]) => "| " + cells.join(" | ") + " |";
  const across = <T>(row: T[], each: (item?: T) => string) => Array.from({ length: width }, (_, i) => each(row[i]));
  const side = (item?: Element) => ({ center: ":-:", right: "--:", left: ":--" })[item?.getAttribute("align") ?? ""] ?? "---";
  return [line(across(rows[0]!, cell)), line(across(rows[0]!, side)), ...rows.slice(1).map((row) => line(across(row, cell)))].join("\n");
}

function fenced(el: HTMLElement): string {
  // A browser can cut the code in two where a line was begun.
  const codes = [...el.querySelectorAll(":scope > code")];
  const name = codes[0]?.getAttribute("data-info") ?? /language-(\S+)/.exec(codes[0]?.className ?? "")?.[1] ?? "";
  const text = (codes.length ? codes.map(letters).join("\n") : letters(el)).replace(/\n$/, "");
  const fence = "`".repeat(Math.max(3, 1 + Math.max(0, ...(text.match(/`+/g) ?? []).map((run) => run.length))));
  return fence + name + "\n" + text + "\n" + fence;
}

/** One block as Markdown, without the blank line after it. */
export function block(el: HTMLElement, bullet = "-"): string {
  if (el.hasAttribute("data-raw")) return decodeURIComponent(el.getAttribute("data-raw")!);
  switch (el.tagName) {
    case "HR": return "---";
    case "PRE": return fenced(el);
    case "UL": case "OL": return list(el, bullet);
    case "TABLE": return table(el);
    // A browser puts a list that was begun in a paragraph inside it.
    case "P": case "DIV": return flow([...el.childNodes], bullet).join("\n\n");
    case "BLOCKQUOTE": {
      const kind = el.getAttribute("data-alert");
      const text = (kind ? `[!${kind}]\n` : "") + flow([...el.childNodes], bullet).join("\n\n");
      return text.split("\n").map((line) => (line ? "> " + line : ">")).join("\n");
    }
  }
  const level = /^H([1-6])$/.exec(el.tagName);
  if (level) return "#".repeat(Number(level[1])) + " " + oneLine([...el.childNodes]);
  return el.outerHTML;
}

/** The bullet a list was written with, to write it with again. */
const bulletOf = (raw: string) => /^\s*([-*+])\s/.exec(raw)?.[1] ?? "-";

/** What a unit on the page says now, to tell whether it was changed. */
export function reading(el: HTMLElement, units: Unit[]): string {
  const unit = units[Number(el.getAttribute("data-unit"))];
  return unit?.fixed ? "\0" : block(el, unit ? bulletOf(unit.raw) : "-");
}

/**
 * The text of a page that was made from units and written in since. A unit
 * that still reads as it did at first gives back the text it came from.
 */
export function compose(root: HTMLElement, units: Unit[], head: string, first: Map<number, string>): string {
  let out = head;
  let fresh = false;
  const seen = new Set<number>();
  const apart = () => { if (out.length > head.length) out = out.replace(/\n*$/, "\n\n"); };
  const write = (text: string) => {
    if (!text) return;
    apart();
    out += text + "\n\n";
    fresh = true;
  };
  let run: Node[] = [];
  const end = () => {
    write(paragraph(run));
    run = [];
  };
  for (const node of root.childNodes) {
    if (!isBlock(node)) {
      if (!added(node)) run.push(node);
      continue;
    }
    end();
    const number = node.hasAttribute("data-unit") ? Number(node.getAttribute("data-unit")) : -1;
    const unit = seen.has(number) ? undefined : units[number];
    if (unit) seen.add(number);
    if (unit && reading(node, units) === first.get(number)) {
      if (fresh) apart();
      out += unit.raw + unit.tail;
      fresh = false;
    } else if (node.getAttribute("contenteditable") !== "false") {
      write(block(node, unit ? bulletOf(unit.raw) : "-"));
      // Definitions that stood after it are still used by the rest.
      if (unit && /\S/.test(unit.tail)) out += unit.tail.replace(/^\n+/, "");
    }
  }
  end();
  units.forEach((unit, number) => {
    if (!seen.has(number) && /\S/.test(unit.tail)) { apart(); out += unit.tail.replace(/^\n+/, ""); }
  });
  return fresh ? out.replace(/\n+$/, "\n") : out;
}
