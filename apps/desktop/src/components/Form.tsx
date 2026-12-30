// What windows are made of: the thin window itself, its last line, a line to
// type in with what it finds under it, and chips.

import type { ComponentChildren, RefObject } from "preact";
import { useId, useLayoutEffect, useRef, useState } from "preact/hooks";

import { t } from "../lib/i18n.ts";
import { dialog, OS_LABEL, type Host } from "../lib/store.ts";
import { classes } from "../lib/util.ts";
import { Icon } from "./Icons.tsx";
import { openMenu, type MenuItem } from "./Menu.tsx";

export function close() {
  const open = dialog.peek();
  dialog.value = null;
  // Closing a question any other way than by its button means no.
  if (open?.kind === "confirm" || open?.kind === "save-changes") open.resolve(false);
}

/** What Tab stops at. Rows under a line are not among it: the arrow keys lead to them. */
export function stops(root: HTMLElement): HTMLElement[] {
  return [...root.querySelectorAll<HTMLElement>("button:not(:disabled), input:not(:disabled), textarea:not(:disabled), [tabindex='0']")]
    .filter((item) => item.tabIndex >= 0 && item.getClientRects().length);
}

/** Has Tab go round inside of an element. */
export function roundTab(event: KeyboardEvent, root: HTMLElement): void {
  const items = stops(root);
  const at = items.indexOf(document.activeElement as HTMLElement);
  if (at >= 0 && (event.shiftKey ? at > 0 : at < items.length - 1)) return;
  event.preventDefault();
  (event.shiftKey ? items.at(-1) : items[0])?.focus();
}

/** Keeps the focus in a dialog, and closes it with Escape unless it is busy. */
export function useModal(busy = false) {
  const box = useRef<HTMLDivElement>(null);
  const locked = useRef(busy);
  locked.current = busy;
  useLayoutEffect(() => {
    const was = document.activeElement as HTMLElement | null;
    const root = box.current!;
    const first = root.querySelector<HTMLElement>("[data-first]") ?? stops(root)[0] ?? root;
    first.focus();
    if (first instanceof HTMLInputElement) first.select();
    // Keep the window behind out of the accessibility tree while the dialog is open.
    const behind = document.querySelector<HTMLElement>(".app > .window");
    if (behind) behind.inert = true;
    const key = (event: KeyboardEvent) => {
      if (event.isComposing || event.defaultPrevented) return;
      if (event.key === "Escape" && !locked.current) { event.preventDefault(); close(); }
      if (event.key === "Tab") roundTab(event, root);
      // The Enter that opened it, still held down, must not answer it as well.
      if (event.key === "Enter" && event.repeat) event.preventDefault();
    };
    window.addEventListener("keydown", key);
    return () => {
      window.removeEventListener("keydown", key);
      if (behind) behind.inert = false;
      if (was?.isConnected) was.focus({ preventScroll: true });
    };
  }, []);
  return box;
}

interface FrameProps {
  title: string;
  /** Without a header the title is only said to those who cannot see the window. */
  header?: boolean;
  /** Beside the title. */
  beside?: ComponentChildren;
  width: number;
  /** One that has a line at its top stays where that is while it grows. "middle"
   * leaves room above it for a list. */
  line?: boolean | "middle";
  /** Closes with a button in its header, for one that has nothing to cancel. */
  closes?: boolean;
  busy?: boolean;
  onSubmit?: () => void;
  children?: ComponentChildren;
}

export function Frame({ title, header = true, beside, width, line, closes, busy, onSubmit, children }: FrameProps) {
  const box = useModal(!!busy);
  return (
    <div class="scrim" onMouseDown={(e) => { if (!busy && e.target === e.currentTarget) close(); }}>
      <div class={classes("dialog", line && "line", line === "middle" && "middle")} style={{ width: width + "px" }} ref={box} role="dialog" aria-modal="true" aria-label={title} tabIndex={-1}>
        <form onSubmit={(e) => { e.preventDefault(); if (!busy) onSubmit?.(); }}>
          {header && <header><h1 class="cut">{title}</h1>{beside}<span class="grow" />
            {closes && <button type="button" class="ib s" aria-label={t("Close", "닫기")} title={t("Close (Esc)", "닫기 (Esc)")} onClick={close}><Icon name="x" size={15} /></button>}</header>}
          {children}
        </form>
      </div>
    </div>
  );
}

/** The last line of a window: the way back, and the button that says what it does. */
export function Foot({ action, busy, busyText, disabled, danger, first, leave, error, children }: {
  /** Without one there is only the way back. */
  action?: string; busy?: boolean; busyText?: string; disabled?: boolean; danger?: boolean;
  /** Which of the two has the focus at first, where nothing is typed. */
  first?: "cancel" | "action";
  /** Whether it can be closed while it is busy. */
  leave?: boolean; error?: string; children?: ComponentChildren;
}) {
  return <>
    {error && <p class="wrong" role="alert">{error}</p>}
    <footer>
      {children}<span class="grow" />
      <button type="button" class="btn quiet" data-first={first === "cancel" || undefined} disabled={busy && !leave} onClick={close}>{t("Cancel", "취소")}</button>
      {action && <button type="submit" class={danger ? "btn del" : "btn main"} data-first={first === "action" || undefined} disabled={busy || disabled}>{busy ? busyText ?? t("Working…", "처리 중…") : action}</button>}
    </footer>
  </>;
}

/** A field with its name before it. What is wrong with it stands under it. */
export function Field({ label, wrong, children }: { label: string; wrong?: string; children: ComponentChildren }) {
  return <div class="field"><span class="label">{label}</span>{children}{wrong && <span class="wrong" role="alert">{wrong}</span>}</div>;
}

export function Chip({ icon, text, label, open, menu = true, disabled, onClick }: {
  icon?: ComponentChildren; text: ComponentChildren;
  /** What it is about, where the text only has the value. */
  label?: string; open?: boolean; menu?: boolean; disabled?: boolean; onClick: (event: MouseEvent & { currentTarget: HTMLButtonElement }) => void;
}) {
  return <button type="button" class={classes("chip", open && "on")} aria-label={label && typeof text === "string" ? label + ": " + text : label} title={label} aria-haspopup={menu ? "menu" : undefined}
    aria-expanded={open} disabled={disabled} onClick={onClick}>{icon}<span class="cut">{text}</span>{menu && <Icon name="chevron-down" size={12} color="var(--dim)" />}</button>;
}

/** One thing that a line has found, or can do with what is typed. */
export interface LineRow {
  key: string;
  icon?: ComponentChildren;
  text: ComponentChildren;
  /** Said more quietly after the text, such as where a folder is. */
  where?: string;
  aside?: ComponentChildren;
  /** "had" has been taken already, and "problem" says what is in the way. */
  tone?: "had" | "problem";
  /** Without it there is nothing to pick. */
  onPick?: () => void;
  /** Only picked when it was gone to, and never just because nothing else is there. */
  aloof?: boolean;
}
export type LineItem = LineRow | { key: string; under: string } | { key: string; rule: true };

/** One line to type in. The rows under it say what Enter does, and the arrow keys choose between them. */
export function Line({ label, value, change, icon, placeholder, mono, busy, bad, items = [], after, onEnter, onEmptyBack, field }: {
  label: string; value: string; change: (value: string) => void; icon?: ComponentChildren; placeholder?: string; mono?: boolean; busy?: boolean; bad?: boolean;
  items?: LineItem[]; after?: ComponentChildren;
  /** For when no row is there to be picked. */
  onEnter?: () => void;
  /** Backspace with nothing typed goes back to where the line came from. */
  onEmptyBack?: () => void;
  field?: RefObject<HTMLInputElement | null>;
}) {
  const id = useId();
  const list = useRef<HTMLDivElement>(null);
  const [at, setAt] = useState<string>();
  const rows = items.filter((item): item is LineRow => "text" in item && !!item.onPick);
  // The first one, until another is chosen.
  const active = rows.find((row) => row.key === at) ?? rows.find((row) => !row.aloof);
  const place = (row: LineRow) => id + "-" + items.indexOf(row);
  const move = (step: number) => {
    if (!rows.length) return;
    const next = rows[active ? (rows.indexOf(active) + step + rows.length) % rows.length : step > 0 ? 0 : rows.length - 1]!;
    setAt(next.key);
    list.current?.children[items.indexOf(next)]?.scrollIntoView({ block: "nearest" });
  };
  return <>
    <label class={classes("line-in", !!icon && "marked")}>{icon}
      <input data-first ref={field} type="text" class={mono ? "mono" : undefined} role="combobox" aria-label={label} aria-autocomplete="list" aria-expanded={!!items.length} aria-controls={id}
        aria-activedescendant={active && place(active)} aria-invalid={bad || undefined} placeholder={placeholder} value={value} readOnly={busy} autoComplete="off" spellcheck={false}
        onInput={(e) => { setAt(undefined); change(e.currentTarget.value); }}
        onKeyDown={(e) => {
          if (e.isComposing || e.keyCode === 229) return;
          if (e.key === "ArrowDown" || e.key === "ArrowUp") { e.preventDefault(); move(e.key === "ArrowDown" ? 1 : -1); }
          else if (e.key === "Enter") {
            e.preventDefault();
            if (!busy && !e.repeat) (active?.onPick ?? onEnter)?.();
          } else if (e.key === "Backspace" && !value && onEmptyBack && !e.repeat) { e.preventDefault(); onEmptyBack(); }
        }} />
      {after}</label>
    {!!items.length && <div class="line-rows scroll" role="listbox" aria-label={label} id={id} ref={list}>{items.map((item) => {
      if ("rule" in item) return <div key={item.key} class="rule" role="presentation" />;
      if ("under" in item) return <div key={item.key} class="under" role="presentation">{item.under}</div>;
      const inner = <>{item.icon}<span class="cut grow">{item.text}{item.where && <span class="where">{item.where}</span>}</span>{item.aside && <span class="aside">{item.aside}</span>}</>;
      if (!item.onPick) return <div key={item.key} class={classes("row", item.tone)} role={item.tone === "problem" ? "alert" : "presentation"}>{inner}</div>;
      return <button key={item.key} type="button" tabIndex={-1} role="option" id={place(item)} aria-selected={item === active} class={classes("row", item.tone, item === active && "on")} disabled={busy}
        // The focus stays where the text is.
        onMouseDown={(e) => e.preventDefault()} onMouseMove={() => { if (at !== item.key) setAt(item.key); }} onClick={item.onPick}>{inner}</button>;
    })}</div>}
  </>;
}

export function hostName(host: Host): string {
  return host.config.local ? t("This computer", "이 컴퓨터") : host.config.label;
}

/** A device and its system, once it has said what that is. */
export function hostDetail(host: Host): string {
  return host.ready ? hostName(host) + " · " + OS_LABEL[host.os] : hostName(host);
}

/** A value picked from a menu that opens over it. */
export function Select({ label, value, icon, aside, items, disabled, small }: {
  label: string; value: string; icon?: ComponentChildren; aside?: string; items: (MenuItem | null)[]; disabled?: boolean; small?: boolean;
}) {
  return (
    <button type="button" class={classes("box", small && "s")} aria-label={label + ": " + value} aria-haspopup="menu" disabled={disabled}
      onClick={(e) => openMenu(e.currentTarget, items, true)}>
      {icon}<span class="cut">{value}</span>{aside && <span class="aside cut">{aside}</span>}<Icon name="chevrons-up-down" size={14} color="var(--dim)" />
    </button>
  );
}

const deviceIcon = (host: Host, size: number) => <Icon name={host.config.local ? "laptop" : "server"} size={size} color="var(--lilac)" />;
const deviceItems = (available: Host[], host: Host, change: (id: string) => void): MenuItem[] =>
  available.map((h) => ({ label: hostDetail(h), checked: h === host, onPick: () => change(h.config.id) }));

export function HostSelect({ available, host, change }: { available: Host[]; host?: Host; change: (id: string) => void }) {
  if (!host) return null;
  return <Select small label={t("Device", "기기")} value={hostName(host)} icon={deviceIcon(host, 15)} items={deviceItems(available, host, change)} />;
}

/** The same in a line, where there is a choice. */
export function HostChip({ available, host, change, disabled }: { available: Host[]; host: Host; change: (id: string) => void; disabled?: boolean }) {
  if (available.length < 2 && host.config.local) return null;
  return <Chip label={t("Device", "기기")} text={hostName(host)} icon={deviceIcon(host, 14)} disabled={disabled} onClick={(e) => openMenu(e.currentTarget, deviceItems(available, host, change))} />;
}
