// What the settings pages are made of.

import type { ComponentChildren } from "preact";
import { useEffect, useState } from "preact/hooks";

import { t } from "../lib/i18n.ts";
import { prefs, setPref, type Preferences } from "../lib/preferences.ts";
import { current, hosts, report, type Host } from "../lib/store.ts";
import { classes } from "../lib/util.ts";
import { HostSelect, Select } from "./Form.tsx";
import { Icon } from "./Icons.tsx";

export function Section({ title, action, note, children, bare }: {
  title: string; action?: ComponentChildren; note?: ComponentChildren; children: ComponentChildren; bare?: boolean;
}) {
  return <section class="setting">
    <header><h2>{title}</h2>{action}</header>
    {bare ? children : <div class="card">{children}</div>}
    {note && <p class="setting-note">{note}</p>}
  </section>;
}

/** One line of a card. What is under the title is a fact about it, not advice. */
export function Row({ title, icon, detail, children }: { title: ComponentChildren; icon?: ComponentChildren; detail?: ComponentChildren; children?: ComponentChildren }) {
  return <div class={classes("setting-row", icon !== undefined && "entry")}>
    {icon !== undefined && <span class="setting-icon">{icon}</span>}
    <div class="setting-name"><span class="cut">{title}</span>{detail && <small class="cut">{detail}</small>}</div>
    {children}
  </div>;
}

type Key<T> = { [K in keyof Preferences]: Preferences[K] extends T ? K : never }[keyof Preferences];

export function Switch({ label, value, onChange, disabled = false, title }: {
  label: string; value: boolean; onChange: (value: boolean) => void; disabled?: boolean; title?: string;
}) {
  return <button type="button" role="switch" aria-checked={value} aria-label={label} title={title}
    class="switch" disabled={disabled} onClick={() => onChange(!value)}><span /></button>;
}

export function Toggle({ field, title }: { field: Key<boolean>; title: string }) {
  return <Row title={title}><Switch label={title} value={prefs.value[field]} onChange={(value) => setPref(field, value)} /></Row>;
}

/** All choices in sight while they are few, a list when they are many. */
export function Pick<T extends string | number>({ label, value, choices, change }: { label: string; value: T; choices: readonly (readonly [T, string])[]; change: (value: T) => void }) {
  if (choices.length <= 3) return <div class="pick s" role="group" aria-label={label}>
    {choices.map(([id, text]) => <button key={id} type="button" aria-pressed={id === value} onClick={() => change(id)}>{text}</button>)}</div>;
  return <div class="setting-select"><Select small label={label} value={choices.find(([id]) => id === value)?.[1] ?? String(value)}
    items={choices.map(([id, text]) => ({ label: text, checked: id === value, onPick: () => change(id) }))} /></div>;
}

export function Choice<K extends Key<string | number>>({ field, title, choices }: { field: K; title: string; choices: readonly (readonly [Preferences[K] & (string | number), string])[] }) {
  return <Row title={title}><Pick label={title} value={prefs.value[field] as Preferences[K] & (string | number)} choices={choices} change={(value) => setPref(field, value)} /></Row>;
}

export function Step({ field, title, min = 10, max = 24 }: { field: Key<number>; title: string; min?: number; max?: number }) {
  const size = prefs.value[field];
  return <Row title={title}>
    <div class="stepper">
      <button type="button" class="ib s" disabled={size <= min} aria-label={t(`Smaller ${title}`, `${title} 줄이기`)} onClick={() => setPref(field, size - 0.5)}><Icon name="minus" size={14} /></button>
      <output class="num">{size}</output>
      <button type="button" class="ib s" disabled={size >= max} aria-label={t(`Larger ${title}`, `${title} 늘리기`)} onClick={() => setPref(field, size + 0.5)}><Icon name="plus" size={14} /></button>
    </div>
  </Row>;
}

export function useSettingsHost(target?: { hostId: string } | null): [Host | undefined, ComponentChildren] {
  const available = hosts.value.filter((h) => h.ready);
  const [id, set] = useState(target?.hostId ?? current.peek()?.hostId ?? "local");
  useEffect(() => { if (target) set(target.hostId); }, [target]);
  const host = available.find((h) => h.config.id === id) ?? available[0];
  return [host, available.length > 1 && <div class="setting-select"><HostSelect host={host} available={available} change={set} /></div>];
}

export function Copy({ text, label, icon = "copy" }: { text: string; label: string; icon?: "copy" | "key-round" }) {
  const [copied, set] = useState(false);
  return <button type="button" class="btn line s" disabled={!text} onClick={async () => {
    try { await navigator.clipboard.writeText(text); set(true); window.setTimeout(() => set(false), 1800); }
    catch (e) { report(e); }
  }}><Icon name={copied ? "check" : icon} size={14} />{copied ? t("Copied", "복사됨") : label}</button>;
}
