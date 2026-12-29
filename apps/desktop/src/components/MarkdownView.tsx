// The Markdown viewer: a file's text shown as a document, and written in as
// one. What is typed on the page goes back into the text.

import DOMPurify from "dompurify";
import { marked } from "marked";
import { useEffect, useRef, useState } from "preact/hooks";

import { currentText, docKey, editText, rememberScroll, restoreScroll } from "../lib/docs.ts";
import { activeHeading, outlines, type Heading } from "../lib/docViews.ts";
import { highlight, languageNamed, type Token } from "../lib/highlight.ts";
import { t } from "../lib/i18n.ts";
import { dirName, join } from "../lib/paths.ts";
import { arrange, compose, cut, reading, type Unit } from "../lib/prose.ts";
import { clientOf, openFile, report, type Workspace } from "../lib/store.ts";
import { openLink } from "../lib/ui.ts";
import { fromBase64 } from "../lib/util.ts";
import { viewerOf } from "../lib/viewers.ts";
import { paths, type IconName } from "./iconPaths.ts";

/** A file in a repository is not trusted: its HTML is cleaned before use. */
export const clean = (html: string): string =>
  DOMPurify.sanitize(html, { FORBID_TAGS: ["style", "form", "button"], FORBID_ATTR: ["style", "data-tauri-drag-region"] });

const elsewhere = (address: string) => /^([a-z][a-z0-9+.-]*:|\/\/|#)/i.test(address);

export function markdown(text: string): string {
  // Facts about the file at its top, as many tools keep them, are not text.
  const page = document.createElement("template");
  page.innerHTML = clean(marked.parse(text.replace(/^---\r?\n[\s\S]*?\r?\n---\r?\n/, ""), { gfm: true, async: false }) as string);
  beside(page.content);
  return page.innerHTML;
}

/** A picture beside the file is asked from its device, not from where the app itself was loaded. */
function beside(root: ParentNode): void {
  for (const img of root.querySelectorAll("img[src]")) {
    const src = img.getAttribute("src")!;
    if (elsewhere(src)) continue;
    img.removeAttribute("src");
    img.setAttribute("data-beside", src);
  }
}

/** A text as a page, and what it takes to turn the page into text again. */
interface Page {
  id: number;
  /** The text the page stands for: what it was made from, or what was written on it since. */
  text: string;
  html: string;
  front: string;
  head: string;
  /** Null for a text that cannot be taken apart, which is then only shown. */
  units: Unit[] | null;
}

let pages = 0;
function pageOf(text: string): Page {
  const parts = cut(text);
  if (!parts) return { id: ++pages, text, html: markdown(text), front: "", head: "", units: null };
  const page = document.createElement("template");
  page.innerHTML = clean(parts.html);
  const { units, head } = arrange(page.content, parts);
  beside(page.content);
  return { id: ++pages, text, html: page.innerHTML, front: parts.front, head, units };
}

function decoded(text: string) {
  try { return decodeURIComponent(text); } catch { return text; }
}

const drawing = (name: IconName, size: number) =>
  `<svg width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="${paths[name]}"/></svg>`;

function escapeHtml(text: string): string {
  return text.replace(/[&<>]/g, (ch) => (ch === "&" ? "&amp;" : ch === "<" ? "&lt;" : "&gt;"));
}

async function paint(block: HTMLElement, name: string): Promise<void> {
  const language = languageNamed(name);
  if (!language) return;
  const lines = await highlight(block.textContent ?? "", language);
  if (block.isConnected) {
    block.innerHTML = lines.map((line) => line.map((piece) => piece.cls ? `<span class="${piece.cls}">${escapeHtml(piece.text)}</span>` : escapeHtml(piece.text)).join("")).join("\n");
  }
}

/** A line of code in its colours, or plain until they are known. */
export function Line({ text, tokens }: { text: string; tokens?: Token[] }) {
  return <>{tokens ? tokens.map((piece, i) => <span key={i} class={piece.cls || undefined}>{piece.text}</span>) : text}</>;
}

/** A block of code by itself. */
export function Code({ text, language }: { text: string; language: string }) {
  const [lines, setLines] = useState<Token[][]>();
  useEffect(() => {
    let live = true;
    setLines(undefined);
    const found = language && languageNamed(language);
    if (found) void highlight(text, found).then((next) => { if (live) setLines(next); }).catch(() => {});
    return () => { live = false; };
  }, [text, language]);
  return <pre class="code mono">{lines ? lines.map((line, i) => <div key={i}>{line.length ? <Line text="" tokens={line} /> : "\n"}</div>) : text}</pre>;
}

// What GitHub's alerts look like: a quote that starts with its kind.
const ALERTS: Record<string, { icon: IconName; color: string; label: () => string }> = {
  NOTE: { icon: "info", color: "sky", label: () => t("Note", "참고") },
  TIP: { icon: "circle-check", color: "mint", label: () => t("Tip", "도움말") },
  IMPORTANT: { icon: "info", color: "lilac", label: () => t("Important", "중요") },
  WARNING: { icon: "triangle-alert", color: "apricot", label: () => t("Warning", "주의") },
  CAUTION: { icon: "triangle-alert", color: "del", label: () => t("Caution", "경고") },
};

function alerts(root: HTMLElement): void {
  for (const quote of root.querySelectorAll<HTMLElement>("blockquote")) {
    const first = quote.querySelector("p");
    const text = first?.firstChild;
    const kind = text?.nodeType === Node.TEXT_NODE ? /^\[!([A-Z]+)\]\s*/.exec(text.textContent ?? "") : null;
    const alert = kind && ALERTS[kind[1]!];
    if (!alert) continue;
    text!.textContent = text!.textContent!.slice(kind[0].length);
    if (first!.firstElementChild?.tagName === "BR" && !text!.textContent) first!.firstElementChild.remove();
    if (!first!.textContent?.trim() && !first!.children.length) first!.remove();
    quote.className = "alert";
    quote.setAttribute("data-alert", kind[1]!);
    quote.setAttribute("role", "note");
    quote.setAttribute("aria-label", alert.label());
    quote.title = alert.label();
    quote.style.setProperty("--tone", `var(--${alert.color})`);
    quote.insertAdjacentHTML("afterbegin", `<span class="alert-icon" contenteditable="false">${drawing(alert.icon, 17)}</span>`);
  }
}

interface Props {
  workspace: Workspace;
  /** The file's absolute path on the host. */
  path: string;
  text: string;
  /** Called when the text was changed by writing on the page. */
  onEdit?: () => void;
}

/** What typing at the start of a line turns it into, as Markdown itself would. */
function shorthand(root: HTMLElement, event: InputEvent): void {
  if (event.isComposing || event.inputType !== "insertText" || event.data !== " ") return;
  const selection = getSelection();
  const node = selection?.anchorNode;
  const line = node?.parentElement;
  if (!selection?.isCollapsed || node?.nodeType !== 3 || !line || line.parentElement !== root || !/^(P|DIV)$/.test(line.tagName) || line.firstChild !== node) return;
  const mark = /^(#{1,6}|[-*+]|1[.)]|>) $/.exec(node.textContent!.slice(0, selection.anchorOffset).replace(/\u00a0/g, " "))?.[1];
  if (!mark) return;
  const typed = document.createRange();
  typed.setStart(node, 0);
  typed.setEnd(node, selection.anchorOffset);
  selection.removeAllRanges();
  selection.addRange(typed);
  document.execCommand("delete");
  if (mark[0] === "#") document.execCommand("formatBlock", false, "h" + mark.length);
  else if (mark === ">") document.execCommand("formatBlock", false, "blockquote");
  else document.execCommand(mark[0] === "1" ? "insertOrderedList" : "insertUnorderedList");
}

export function MarkdownView({ workspace, path, text, onEdit }: Props) {
  const body = useRef<HTMLDivElement>(null);
  const os = workspace.host.os;
  const key = docKey(workspace.hostId, path);
  // What was written here comes back as the text, and is on the page already.
  // It can come back late: until then the text given is the one from before.
  const shown = useRef<Page | null>(null);
  if (!shown.current || (shown.current.text !== text && shown.current.text !== currentText(key))) shown.current = pageOf(text);
  const view = shown.current;
  const { html } = view;
  /** What each unit read as when the page was made. */
  const first = useRef(new Map<number, string>());
  const index = useRef(() => {});
  const changed = useRef(onEdit);
  changed.current = onEdit;
  const pending = useRef(0);
  const sync = () => {
    window.clearTimeout(pending.current);
    pending.current = 0;
    const root = body.current;
    const page = shown.current;
    if (!root || !page?.units) return;
    const next = page.front + compose(root, page.units, page.head, first.current);
    if (next === page.text) return;
    page.text = next;
    editText(key, next);
    changed.current?.();
    index.current();
  };
  const later = () => {
    window.clearTimeout(pending.current);
    pending.current = window.setTimeout(sync, 120);
  };

  useEffect(() => {
    const root = body.current;
    if (!root) return;
    const urls: string[] = [];
    let live = true;

    let headings: Heading[] = [];
    // Again after each change: a heading can be written, renamed or removed.
    index.current = () => {
      const used = new Map<string, number>();
      headings = [];
      for (const h of root.querySelectorAll<HTMLElement>("h1, h2, h3, h4")) {
        const label = h.textContent?.trim() ?? "";
        let id = label.toLowerCase().replace(/[^\p{L}\p{N}]+/gu, "-").replace(/^-|-$/g, "") || "section";
        const count = used.get(id) ?? 0;
        used.set(id, count + 1);
        if (count > 0) id += "-" + count;
        h.id = "md-" + encodeURIComponent(key) + "-" + id;
        h.dataset.slug = id;
        const level = Number(h.tagName[1]);
        if (level <= 3) headings.push({ id: h.id, text: label, level, element: h });
      }
      outlines.value = { ...outlines.peek(), [key]: headings };
    };
    index.current();
    const scroll = root.parentElement!;
    restoreScroll(key, scroll, true);
    const updateHeading = () => {
      rememberScroll(key, scroll, true);
      const top = scroll.getBoundingClientRect().top + 55;
      let heading = headings[0];
      for (const h of headings) {
        if (h.element.getBoundingClientRect().top > top) break;
        heading = h;
      }
      if (heading && activeHeading.peek()[key] !== heading.id) {
        activeHeading.value = { ...activeHeading.peek(), [key]: heading.id };
      }
    };
    updateHeading();
    // A heading that was written over has another name, and is still where one reads.
    const again = index.current;
    index.current = () => { again(); updateHeading(); };
    scroll.addEventListener("scroll", updateHeading, { passive: true });
    alerts(root);
    for (const box of root.querySelectorAll<HTMLInputElement>("li > input[type=checkbox], li > p > input[type=checkbox]")) {
      box.closest("li")!.classList.add("task-item");
      box.closest("ul")?.classList.add("task-list");
      // On a page that is written in, a box is there to be ticked.
      if (view.units && !box.closest("[contenteditable=false]")) box.disabled = false;
    }
    for (const code of root.querySelectorAll<HTMLElement>("pre > code")) {
      const name = /language-([\w+#-]+)/.exec(code.className)?.[1] ?? "";
      const head = document.createElement("div");
      head.className = "code-head";
      head.contentEditable = "false";
      head.innerHTML = `<span>${escapeHtml(name)}</span><button type="button" class="ib s">${drawing("copy", 14)}</button>`;
      const copy = head.querySelector("button")!;
      const label = (text: string) => { copy.title = text; copy.setAttribute("aria-label", text); };
      label(t("Copy", "복사"));
      copy.onclick = () => {
        navigator.clipboard.writeText(code.textContent ?? "").then(() => {
          copy.innerHTML = drawing("check", 14);
          label(t("Copied", "복사됨"));
          window.setTimeout(() => { copy.innerHTML = drawing("copy", 14); label(t("Copy", "복사")); }, 1500);
        }).catch(report);
      };
      code.parentElement!.prepend(head);
      if (name) void paint(code, name).catch(() => {});
    }

    // Pictures kept next to the file come from the daemon, like the file.
    for (const img of root.querySelectorAll<HTMLImageElement>("img[data-beside]")) {
      const src = img.dataset.beside!;
      const type = viewerOf(src.split(/[?#]/)[0]!)?.mime;
      if (!type?.startsWith("image/")) continue;
      const target = join(dirName(path), decoded(src.split(/[?#]/)[0]!), os);
      void clientOf(workspace.hostId)
        .request("fs.read", { path: target })
        .then((file) => {
          const bytes = fromBase64(file.data);
          // A picture that does not fit in one piece is left out.
          if (!live || bytes.length < file.size) return;
          const url = URL.createObjectURL(new Blob([bytes.buffer as ArrayBuffer], { type }));
          urls.push(url);
          img.src = url;
        })
        .catch(() => {});
    }

    // Read last, when the page looks as it will: what differs from this later was written.
    first.current = new Map([...root.querySelectorAll<HTMLElement>(":scope > [data-unit]")].map((el) => [Number(el.dataset.unit), reading(el, view.units ?? [])]));
    if (view.units) document.execCommand("defaultParagraphSeparator", false, "p");

    return () => {
      live = false;
      window.clearTimeout(pending.current);
      pending.current = 0;
      index.current = () => {};
      scroll.removeEventListener("scroll", updateHeading);
      const { [key]: _outline, ...remaining } = outlines.peek();
      const { [key]: _active, ...others } = activeHeading.peek();
      outlines.value = remaining;
      activeHeading.value = others;
      urls.forEach((url) => URL.revokeObjectURL(url));
    };
  }, [view.id, key]);

  const onKeyDown = (event: KeyboardEvent) => {
    if (event.isComposing) return;
    if (event.ctrlKey || event.metaKey) {
      // On a page, these two are what they are in every other one.
      const style = !event.shiftKey && !event.altKey && view.units ? { KeyB: "bold", KeyI: "italic" }[event.code] : undefined;
      if (style) {
        event.preventDefault();
        event.stopPropagation();
        document.execCommand(style);
      }
      // Before a shortcut is acted on, so that saving takes what is on the page.
      return sync();
    }
    const at = getSelection()?.anchorNode;
    const inside = at?.nodeType === 1 ? at as Element : at?.parentElement;
    // A new line in code is a line of that code, not another block.
    if (event.key === "Enter" && inside?.closest("pre")) {
      event.preventDefault();
      document.execCommand("insertLineBreak");
    }
  };
  // Only the words come along: what they looked like elsewhere is not Markdown.
  const onPaste = (event: ClipboardEvent) => {
    event.preventDefault();
    const words = event.clipboardData?.getData("text/plain");
    if (words) document.execCommand("insertText", false, words);
  };

  // A link must never take the app's own window somewhere else.
  const onClick = (event: MouseEvent) => {
    const link = (event.target as HTMLElement).closest("a");
    if (!link) return;
    event.preventDefault();
    const href = link.getAttribute("href") ?? "";
    if (href.startsWith("#")) {
      const slug = decoded(href.slice(1)).toLowerCase();
      const target = [...(body.current?.querySelectorAll<HTMLElement>("[data-slug]") ?? [])].find(
        (h) => h.dataset.slug === slug,
      );
      target?.scrollIntoView({ behavior: "smooth", block: "start" });
    } else if (/^(https?:|mailto:)/i.test(href)) {
      openLink(href);
    } else if (!/^[a-z][a-z0-9+.-]*:/i.test(href) && href) {
      openFile(workspace, join(dirName(path), decoded(href.split(/[?#]/)[0]!), os));
    }
  };

  return (
    <div class="md scroll" tabIndex={0}>
      <div class="md-body" key={view.id} ref={body} contentEditable={!!view.units} spellcheck={false} onClick={onClick}
        onInput={(event) => { shorthand(event.currentTarget, event as InputEvent); later(); }} onKeyDown={onKeyDown} onPaste={onPaste}
        onDrop={(event) => event.preventDefault()} onChange={sync} onBlur={sync} dangerouslySetInnerHTML={{ __html: html }} />
    </div>
  );
}
