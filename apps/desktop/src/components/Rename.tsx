// Giving something another name, right where its name stands.

import { signal } from "@preact/signals";
import { useLayoutEffect, useRef, useState } from "preact/hooks";

import { t } from "../lib/i18n.ts";
import { report } from "../lib/store.ts";
import { classes } from "../lib/util.ts";

/** What is being named, by an id of the place that shows it, or "". */
export const renaming = signal("");

/** The one to have the focus again once the name is settled. */
export const named = (id: string) => ({ "data-named": id });

export function NameField({ id, value, placeholder, maxLength = 200, stem, empty, class: name, save }: {
  id: string; value: string; placeholder?: string; maxLength?: number;
  /** For a file: what comes before its ending is what changes. */
  stem?: boolean;
  /** Without a name it goes by another one, which the placeholder says. */
  empty?: boolean;
  class?: string;
  save: (name: string) => Promise<unknown>;
}) {
  const field = useRef<HTMLInputElement>(null);
  const [text, setText] = useState(value);
  const [busy, setBusy] = useState(false);
  const over = useRef(false);
  useLayoutEffect(() => {
    const dot = stem ? value.lastIndexOf(".") : -1;
    field.current!.focus();
    field.current!.setSelectionRange(0, dot > 0 ? dot : value.length);
    field.current!.scrollIntoView({ block: "nearest" });
  }, []);
  const end = (focus: boolean) => {
    over.current = true;
    if (renaming.peek() === id) renaming.value = "";
    if (focus) requestAnimationFrame(() => [...document.querySelectorAll<HTMLElement>("[data-named]")].find((el) => el.dataset.named === id)?.focus({ preventScroll: true }));
  };
  const submit = async (left: boolean) => {
    const next = text.trim();
    if (over.current || busy) return;
    if (next === value.trim() || (!next && !empty)) return end(!left);
    setBusy(true);
    try {
      await save(next);
      end(!left);
    } catch (error) {
      report(error);
      setBusy(false);
      if (left) end(false);
      else field.current?.focus();
    }
  };
  return <input ref={field} type="text" class={classes("name-field", name)} aria-label={t("Name", "이름")} value={text} placeholder={placeholder} maxLength={maxLength} readOnly={busy} spellcheck={false} autoComplete="off"
    onInput={(e) => setText(e.currentTarget.value)}
    // Going to another window is not leaving the field.
    onBlur={() => { if (document.hasFocus()) void submit(true); }}
    onKeyDown={(e) => {
      e.stopPropagation();
      if (e.isComposing || e.keyCode === 229) return;
      if (e.key === "Enter") { e.preventDefault(); void submit(false); }
      if (e.key === "Escape") { e.preventDefault(); end(true); }
    }} />;
}
