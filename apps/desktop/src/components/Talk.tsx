// What an agent says, in Markdown. It is read into pieces and each becomes an
// element here. None of it is ever put into the page as HTML: a tag in the text
// is shown as the characters it is made of.

import { Lexer, type Token, type Tokens } from "marked";
import type { ComponentChildren } from "preact";
import { useContext, useEffect, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";

import { mayBeFile, placeOf, showsAs, type Ground, type Place } from "../lib/agentFiles.ts";
import type { Token as Piece } from "../lib/highlight.ts";
import { talker, type Formula } from "../lib/reader.ts";
import { drawFormula } from "../lib/tex.ts";
import { FilePicture, FilesContext, FileWord, Told } from "./AgentFiles.tsx";
import { ALERTS } from "./alerts.ts";
import { CopyButton } from "./Copy.tsx";
import { Icon } from "./Icons.tsx";

const NAMED: Record<string, string> = { amp: "&", lt: "<", gt: ">", quot: '"', apos: "'", nbsp: " " };
const decode = (text: string) => text.replace(/&(?:#(\d{1,7})|#x([\da-f]{1,6})|([a-z]+));/gi, (all, tens?: string, hex?: string, name?: string) => {
  const code = tens ? Number(tens) : hex ? parseInt(hex, 16) : 0;
  return name ? NAMED[name.toLowerCase()] ?? all : code > 0 && code <= 0x10ffff ? String.fromCodePoint(code) : all;
});

/** The file that a piece of a text is about, if there may be one. */
function placeIn(token: Token, ground: Ground | undefined): Place | undefined {
  if (!ground) return undefined;
  if (token.type === "codespan") return mayBeFile(token.text) ? placeOf(token.text, ground) : undefined;
  return token.type === "link" || token.type === "image" ? placeOf((token as Tokens.Link).href, ground, true) : undefined;
}

/** A formula. What draws it owns what is inside. */
function Tex({ tex, display }: { tex: string; display: boolean }) {
  const ref = useRef<HTMLSpanElement>(null);
  useLayoutEffect(() => drawFormula(ref.current!, tex, display), [tex, display]);
  return <span class="tex" ref={ref} />;
}

function CodeSpan({ token }: { token: Tokens.Codespan }) {
  const place = placeIn(token, useContext(FilesContext)?.ground);
  const code = <code>{token.text}</code>;
  return place ? <FileWord place={place}>{code}</FileWord> : code;
}

const OUTSIDE = /^(?:https?:|mailto:)/i;
function Link({ token }: { token: Tokens.Link }) {
  const place = placeIn(token, useContext(FilesContext)?.ground);
  const { href } = token;
  // The window opens it in the browser.
  if (OUTSIDE.test(href)) return <a href={href} title={href}>{inside(token)}</a>;
  const words = <span title={href}>{inside(token)}</span>;
  return place ? <FileWord place={place}>{words}</FileWord> : words;
}

/** A picture on the agent's device is shown. One from elsewhere is only a link: to load it would tell its server something. */
function Drawn({ token }: { token: Tokens.Image }) {
  const place = placeIn(token, useContext(FilesContext)?.ground);
  const { href, text } = token;
  if (place && showsAs(place.path) === "picture") return <FilePicture place={place} label={text || href} />;
  return OUTSIDE.test(href) ? <a href={href} title={href}>{text || href}</a> : <span title={href}>{text || href}</span>;
}

const inside = (token: { tokens?: Token[]; text?: string }): ComponentChildren => (token.tokens ? token.tokens.map(inline) : decode(token.text ?? ""));

function inline(token: Token, key: number): ComponentChildren {
  switch (token.type) {
    case "strong": return <b key={key}>{inside(token as Tokens.Strong)}</b>;
    case "em": return <i key={key}>{inside(token as Tokens.Em)}</i>;
    case "del": return <s key={key}>{inside(token as Tokens.Del)}</s>;
    case "codespan": return <CodeSpan key={key} token={token as Tokens.Codespan} />;
    case "formula": return <Tex key={key} tex={(token as Formula).tex} display={(token as Formula).display} />;
    case "br": return <br key={key} />;
    case "escape": return (token as Tokens.Escape).text;
    case "link": return <Link key={key} token={token as Tokens.Link} />;
    case "image": return <Drawn key={key} token={token as Tokens.Image} />;
    case "text": return inside(token as Tokens.Text);
    // The one tag that says nothing but how the text goes on. Tables need it.
    case "html": return /^<br\s*\/?>$/i.test(token.raw.trim()) ? <br key={key} /> : token.raw;
    default: return token.raw;
  }
}

/** More than this is not worth the time its colours take. */
const MOST_COLOURED = 60_000;

/** A block of code in its colours. While it is being written, they are there for what came before. */
function CodeBlock({ text, name }: { text: string; name: string }) {
  const [known, setKnown] = useState<{ text: string; lines: Piece[][] }>();
  useEffect(() => {
    if (!name || text.length > MOST_COLOURED) return setKnown(undefined);
    let live = true;
    // What knows the languages is not there before the first block needs it.
    void import("../lib/highlight.ts").then(async ({ highlight, languageNamed }) => {
      const language = languageNamed(name);
      const lines = language && await highlight(text, language);
      if (live) setKnown(lines ? { text, lines } : undefined);
    }).catch(() => {});
    return () => { live = false; };
  }, [text, name]);
  const begun = known && text.startsWith(known.text) ? known : undefined;
  return <div class="cli-block"><pre class="cli-code">{begun ? <>{begun.lines.map((line, i) => <>{i > 0 && "\n"}{line.map((piece, at) => (piece.cls ? <span key={at} class={piece.cls}>{piece.text}</span> : piece.text))}</>)}{text.slice(begun.text.length)}</> : text}</pre>
    <div class="cli-block-head">{name && <span>{name}</span>}<CopyButton text={text} name="cli-copy" /></div></div>;
}

function Quote({ token }: { token: Tokens.Blockquote }) {
  const kind = /^\s*\[!([A-Z]+)\][ \t]*(?:\n|$)/.exec(token.text);
  const alert = kind && ALERTS[kind[1]!];
  if (!alert) return <blockquote>{token.tokens.map(block)}</blockquote>;
  return <div class="cli-alert talk" role="note" aria-label={alert.label()} title={alert.label()} style={{ "--tone": `var(--${alert.color})` }}><Icon name={alert.icon} size={16} />{talker.lexer(token.text.slice(kind[0].length)).map(block)}</div>;
}

function block(token: Token, key: number): ComponentChildren {
  switch (token.type) {
    case "space": case "def": return null;
    case "heading": return <p key={key} class="heading-line" role="heading" aria-level={Math.min(6, (token as Tokens.Heading).depth + 2)}><b>{inside(token as Tokens.Heading)}</b></p>;
    case "paragraph": case "text": return <p key={key}>{inside(token as Tokens.Paragraph)}</p>;
    case "formulaBlock": return <p key={key}><Tex tex={(token as Formula).tex} display /></p>;
    case "code": {
      const { text, lang } = token as Tokens.Code;
      const name = lang?.split(/[\s{]/)[0] ?? "";
      return name === "math" || name === "latex-display" ? <p key={key}><Tex tex={text} display /></p> : <CodeBlock key={key} text={text} name={name} />;
    }
    case "blockquote": return <Quote key={key} token={token as Tokens.Blockquote} />;
    case "hr": return <hr key={key} />;
    case "list": {
      const { ordered, start, items } = token as Tokens.List;
      const rows = items.map((item, i) => <li key={i} class={item.task ? "ticked" : undefined}>
        {item.task && <span class={item.checked ? "cli-tick did" : "cli-tick"} aria-hidden="true">{item.checked && "✓"}</span>}
        {item.tokens.filter((part) => part.type !== "checkbox").map((part, at) => (part.type === "text" ? <span key={at}>{inside(part as Tokens.Text)}</span> : block(part, at)))}</li>);
      return ordered ? <ol key={key} start={typeof start === "number" ? start : 1}>{rows}</ol> : <ul key={key}>{rows}</ul>;
    }
    case "table": {
      const { header, rows } = token as Tokens.Table;
      const cell = (Name: "th" | "td") => (one: Tokens.TableCell, at: number) => <Name key={at} style={one.align ? { textAlign: one.align } : undefined}>{one.tokens.map(inline)}</Name>;
      return <div key={key} class="cli-table"><table><thead><tr>{header.map(cell("th"))}</tr></thead><tbody>{rows.map((row, at) => <tr key={at}>{row.map(cell("td"))}</tr>)}</tbody></table></div>;
    }
    default: return <p key={key} class="as-is">{token.raw.replace(/\n+$/, "")}</p>;
  }
}

/** The most files that are shown under one text. */
const MOST_TOLD = 8;

/** With `told`, the pictures and papers that the text names are shown under it. */
export function Talk({ text, told }: { text: string; told?: boolean }) {
  const ground = useContext(FilesContext)?.ground;
  const parts = useMemo(() => talker.lexer(text), [text]);
  const places = useMemo(() => {
    const found = new Map<string, Place>();
    const drawn = new Set<string>();
    if (told) talker.walkTokens(parts, (token) => {
      const place = placeIn(token, ground);
      if (!place || !showsAs(place.path)) return;
      if (token.type === "image" && showsAs(place.path) === "picture") drawn.add(place.path);
      else found.set(place.path, place);
    });
    return [...found.values()].filter((place) => !drawn.has(place.path)).slice(0, MOST_TOLD);
  }, [parts, told, ground]);
  return <div class="talk">{parts.map(block)}<Told places={places} /></div>;
}

/** The same for words that go on in one line, without paragraphs and lists. */
export function Words({ text }: { text: string }) {
  return <>{useMemo(() => Lexer.lexInline(text, talker.defaults), [text]).map(inline)}</>;
}
