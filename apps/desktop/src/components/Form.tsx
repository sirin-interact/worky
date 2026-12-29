// What dialogs are made of.

import type { ComponentChildren } from "preact";
import { useLayoutEffect, useRef, useState } from "preact/hooks";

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

/** Keeps the focus in a dialog, and closes it with Escape unless it is busy. */
export function useModal(busy = false) {
  const box = useRef<HTMLDivElement>(null);
  const locked = useRef(busy);
  locked.current = busy;
  useLayoutEffect(() => {
    const was = document.activeElement as HTMLElement | null;
    const root = box.current!;
    const focusable = () => [...root.querySelectorAll<HTMLElement>(
      "button:not(:disabled), input:not(:disabled), textarea:not(:disabled), [tabindex='0']",
    )].filter((item) => item.getClientRects().length);
    const first = root.querySelector<HTMLElement>("[data-first]") ?? focusable()[0] ?? root;
    first.focus();
    if (first instanceof HTMLInputElement) first.select();
    // Keep the window behind out of the accessibility tree while the dialog is open.
    const behind = document.querySelector<HTMLElement>(".app > .window");
    if (behind) behind.inert = true;
    const key = (event: KeyboardEvent) => {
      if (event.isComposing || event.defaultPrevented) return;
      if (event.key === "Escape" && !locked.current) { event.preventDefault(); close(); }
      if (event.key === "Tab") {
        const items = focusable();
        const pos = items.indexOf(document.activeElement as HTMLElement);
        if (pos < 0 || (event.shiftKey ? pos === 0 : pos === items.length - 1)) {
          event.preventDefault();
          (event.shiftKey ? items.at(-1) : items[0])?.focus();
        }
      }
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
  /** What the main button says. Without one there is nothing to do but close. */
  action?: string;
  danger?: boolean;
  busy?: boolean;
  busyText?: string;
  error?: string;
  disabled?: boolean;
  onSubmit?: () => void;
  /** How large it is, for one that must not follow its contents. */
  size?: "task" | "project" | "sync" | "sign-in";
  /** Beside the buttons. */
  footer?: ComponentChildren;
  children?: ComponentChildren;
}

export function Frame({ title, action, danger, busy, busyText, error, disabled, onSubmit, size, footer, children }: FrameProps) {
  const box = useModal(!!busy);
  return (
    <div class="scrim" onMouseDown={(e) => { if (!busy && e.target === e.currentTarget) close(); }}>
      <div class={classes("dialog", size && "for-" + size)} ref={box} role="dialog" aria-modal="true" aria-label={title} tabIndex={-1}>
        <form onSubmit={(e) => {
          e.preventDefault();
          if (!busy && !disabled) onSubmit?.();
        }}>
          <header><h1>{title}</h1>
            <button type="button" class="ib" aria-label={t("Close", "닫기")} disabled={busy} onClick={close}><Icon name="x" size={17} /></button></header>
          <fieldset class="dialog-body" disabled={busy}>{children}</fieldset>
          {error && <div class="strip bad" role="alert"><Icon name="triangle-alert" size={17} /><span class="grow">{error}</span></div>}
          <footer>
            <fieldset class="grow dialog-aside" disabled={busy}>{footer}</fieldset>
            <button type="button" class="btn quiet" disabled={busy} onClick={close}>{action ? t("Cancel", "취소") : t("Close", "닫기")}</button>
            {action && <button type="submit" class={danger ? "btn del" : "btn main"} disabled={busy || disabled}>{busy ? busyText ?? t("Working…", "처리 중…") : action}</button>}
          </footer>
        </form>
      </div>
    </div>
  );
}

export function Field({ label, aside, children }: { label: string; aside?: ComponentChildren; children: ComponentChildren }) {
  return <div class="field"><span class="label">{label}{aside}</span>{children}</div>;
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

export function HostSelect({ available, host, change }: { available: Host[]; host?: Host; change: (id: string) => void }) {
  if (!host) return null;
  return <Select small label={t("Device", "기기")} value={hostName(host)} icon={<Icon name={host.config.local ? "laptop" : "server"} size={15} color="var(--lilac)" />}
    items={available.map((h) => ({ label: hostDetail(h), checked: h === host, onPick: () => change(h.config.id) }))} />;
}

export interface Suggestion {
  value: string;
  hint?: string;
  icon?: ComponentChildren;
  /** What else picking it settles, besides the text. */
  onPick?: () => void;
}

/** A text field that offers what it knows, and takes anything else as well. */
export function Suggest({ label, value, change, options, icon, placeholder, aside, bad, first, fresh }: {
  label: string; value: string; change: (value: string) => void; options: Suggestion[]; icon?: ComponentChildren;
  placeholder?: string; aside?: ComponentChildren; bad?: boolean; first?: boolean; fresh?: Omit<Suggestion, "value">;
}) {
  const [open, setOpen] = useState(false);
  const [at, setAt] = useState(-1);
  const text = value.trim().toLowerCase();
  const matches = options.filter((o) => o.value.toLowerCase().includes(text) && o.value !== value.trim()).slice(0, 6);
  // What was typed comes first, as the one that will be used as it is.
  const typed = fresh && text && !options.some((o) => o.value === value.trim());
  const found: Suggestion[] = matches.length && typed ? [{ value: value.trim(), ...fresh }, ...matches] : matches;
  const shown = open && found.length > 0;
  const pick = (option: Suggestion) => { change(option.value); option.onPick?.(); setOpen(false); setAt(-1); };
  return (
    <div class="suggest">
      <label class={classes("box", bad && "bad")}>{icon}
        <input type="text" data-first={first || undefined} aria-label={label} role="combobox" aria-expanded={shown} aria-autocomplete="list" value={value} placeholder={placeholder}
          autoComplete="off" spellcheck={false}
          onInput={(e) => { change(e.currentTarget.value); setOpen(true); setAt(-1); }}
          onBlur={() => setOpen(false)}
          onKeyDown={(e) => {
            if (e.isComposing) return;
            if (e.key === "ArrowDown" || e.key === "ArrowUp") {
              e.preventDefault();
              if (!shown) return setOpen(true);
              // One place more than there are rows: none of them.
              const places = found.length + 1;
              setAt((at + 1 + (e.key === "ArrowDown" ? 1 : -1) + places) % places - 1);
            } else if (e.key === "Enter" && shown && found[at]) { e.preventDefault(); pick(found[at]); }
            else if (e.key === "Escape" && shown) { e.preventDefault(); setOpen(false); }
          }} />
        {aside}
      </label>
      {shown && <div class="suggest-list" role="listbox">
        {found.map((option, i) => <button key={i + option.value} type="button" tabIndex={-1} role="option" aria-selected={i === at} class="row"
          onMouseDown={(e) => { e.preventDefault(); pick(option); }}>
          {option.icon}<span class="cut grow">{option.value}</span>{option.hint && <span class="aside">{option.hint}</span>}
        </button>)}
      </div>}
    </div>
  );
}
