// What an agent says, in Markdown. It is read into pieces and each becomes an
// element here. None of it is ever put into the page as HTML: a tag in the text
// is shown as the characters it is made of.

import { Lexer, Marked, type Token, type Tokens } from "marked";
import type { ComponentChildren } from "preact";
import { useMemo } from "preact/hooks";

const reader = new Marked({ gfm: true, breaks: true });

const NAMED: Record<string, string> = { amp: "&", lt: "<", gt: ">", quot: '"', apos: "'", nbsp: " " };
const decode = (text: string) => text.replace(/&(?:#(\d{1,7})|#x([\da-f]{1,6})|([a-z]+));/gi, (all, tens?: string, hex?: string, name?: string) => {
  const code = tens ? Number(tens) : hex ? parseInt(hex, 16) : 0;
  return name ? NAMED[name.toLowerCase()] ?? all : code > 0 && code <= 0x10ffff ? String.fromCodePoint(code) : all;
});

const inside = (token: { tokens?: Token[]; text?: string }): ComponentChildren => (token.tokens ? token.tokens.map(inline) : decode(token.text ?? ""));

function inline(token: Token, key: number): ComponentChildren {
  switch (token.type) {
    case "strong": return <b key={key}>{inside(token as Tokens.Strong)}</b>;
    case "em": return <i key={key}>{inside(token as Tokens.Em)}</i>;
    case "del": return <s key={key}>{inside(token as Tokens.Del)}</s>;
    case "codespan": return <code key={key}>{(token as Tokens.Codespan).text}</code>;
    case "br": return <br key={key} />;
    case "escape": return (token as Tokens.Escape).text;
    case "link": {
      const { href } = token as Tokens.Link;
      // The window opens it in the browser, and a file's path is only a word here.
      return /^(?:https?:|mailto:)/i.test(href) ? <a key={key} href={href} title={href}>{inside(token as Tokens.Link)}</a> : <span key={key} title={href}>{inside(token as Tokens.Link)}</span>;
    }
    case "image": return <span key={key} title={(token as Tokens.Image).href}>{(token as Tokens.Image).text || (token as Tokens.Image).href}</span>;
    case "text": return inside(token as Tokens.Text);
    default: return token.raw;
  }
}

function block(token: Token, key: number): ComponentChildren {
  switch (token.type) {
    case "space": case "def": return null;
    case "heading": return <p key={key} class="heading-line" role="heading" aria-level={Math.min(6, (token as Tokens.Heading).depth + 2)}><b>{inside(token as Tokens.Heading)}</b></p>;
    case "paragraph": case "text": return <p key={key}>{inside(token as Tokens.Paragraph)}</p>;
    case "code": return <pre key={key} class="cli-code">{(token as Tokens.Code).text}</pre>;
    case "blockquote": return <blockquote key={key}>{(token as Tokens.Blockquote).tokens.map(block)}</blockquote>;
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

export function Talk({ text }: { text: string }) {
  const parts = useMemo(() => reader.lexer(text), [text]);
  return <div class="talk">{parts.map(block)}</div>;
}

/** The same for words that go on in one line, without paragraphs and lists. */
export function Words({ text }: { text: string }) {
  return <>{useMemo(() => Lexer.lexInline(text, reader.defaults), [text]).map(inline)}</>;
}
