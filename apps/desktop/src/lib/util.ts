// Small helpers with no state of their own.

import { lang, t } from "./i18n.ts";

export function toBase64(bytes: Uint8Array): string {
  let binary = "";
  const step = 0x8000;
  for (let at = 0; at < bytes.length; at += step) {
    binary += String.fromCharCode(...bytes.subarray(at, at + step));
  }
  return btoa(binary);
}

export function fromBase64(text: string): Uint8Array {
  const binary = atob(text);
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) bytes[i] = binary.charCodeAt(i);
  return bytes;
}

/** Reads a value kept in localStorage, or returns the fallback. */
export function load<T>(key: string, fallback: T): T {
  try {
    const raw = localStorage.getItem("worky." + key);
    return raw === null ? fallback : (JSON.parse(raw) as T);
  } catch {
    return fallback;
  }
}

export function save(key: string, value: unknown): void {
  try {
    localStorage.setItem("worky." + key, JSON.stringify(value));
  } catch {
    // A full or disabled store only costs the user a remembered setting.
  }
}

/**
 * Earlier versions kept every setting, also those the user never touched. The
 * ones that are still as they were at first are dropped once, so that they
 * follow the defaults of today.
 */
export function dropOldDefaults(): void {
  if (load("defaults", 1) >= 2) return;
  const sizes = { leftWidth: 268, rightWidth: 264, terminalHeight: 257 };
  for (const [key, was] of Object.entries(sizes)) {
    if (load(key, 0) === was) localStorage.removeItem("worky." + key);
  }
  const kept = load<Record<string, unknown>>("preferences", {});
  for (const [key, was] of Object.entries({ editorSize: 13.5, terminalSize: 12.5, launcher: "" })) {
    if (kept[key] === was) delete kept[key];
  }
  save("preferences", kept);
  save("defaults", 2);
}
if (typeof localStorage !== "undefined") dropOldDefaults();

export function classes(...names: (string | false | null | undefined)[]): string {
  return names.filter(Boolean).join(" ");
}

export function debounce<A extends unknown[]>(fn: (...args: A) => void, ms: number) {
  let timer: number | undefined;
  const run = (...args: A) => {
    window.clearTimeout(timer);
    timer = window.setTimeout(() => fn(...args), ms);
  };
  run.cancel = () => window.clearTimeout(timer);
  return run;
}

/** How long ago a time was, in the short form the sidebar uses. */
export function ago(iso: string, now: number): string {
  const then = Date.parse(iso);
  if (Number.isNaN(then)) return "";
  const minutes = Math.floor((now - then) / 60000);
  if (minutes < 1) return t("Now", "방금");
  if (minutes < 60) return t(`${minutes}m`, `${minutes}분 전`);
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return t(`${hours}h`, `${hours}시간 전`);
  const days = Math.floor(hours / 24);
  if (days === 1) return t("Yesterday", "어제");
  if (days < 7) return t(`${days}d`, `${days}일 전`);
  return t(`${Math.floor(days / 7)}w`, `${Math.floor(days / 7)}주 전`);
}

/** The same for longer ago: after a week the day it was says more. */
export function day(iso: string, now: number): string {
  const then = new Date(iso);
  if (!(now - then.getTime() >= 7 * 24 * 3600000)) return ago(iso, now);
  const year = then.getFullYear() === new Date(now).getFullYear() ? undefined : "numeric";
  return then.toLocaleDateString(lang.value === "ko" ? "ko-KR" : "en-US", { month: lang.value === "ko" ? "long" : "short", day: "numeric", year });
}

/** How long something has lasted, for one that goes on. */
export function lasting(iso: string, now: number): string {
  const minutes = Math.floor((now - Date.parse(iso)) / 60000);
  if (!(minutes >= 1)) return "";
  if (minutes < 60) return t(`${minutes} min`, `${minutes}분`);
  const hours = Math.floor(minutes / 60);
  return hours < 24 ? t(`${hours} h`, `${hours}시간`) : t(`${Math.floor(hours / 24)} d`, `${Math.floor(hours / 24)}일`);
}

/** Writes arguments as a line that splitCommand reads back as they were. */
export function joinCommand(args: string[]): string {
  return args.map((arg) => {
    if (arg !== "" && !/[\s"']/.test(arg)) return arg;
    if (!arg.includes('"')) return `"${arg}"`;
    if (!arg.includes("'")) return `'${arg}'`;
    // Both kinds of quote: each piece is put in the one it does not hold.
    return arg.split(/("+)/).filter(Boolean).map((part) => (part[0] === '"' ? `'${part}'` : `"${part}"`)).join("");
  }).join(" ");
}

/** Splits a command line into arguments, honouring quotes. */
export function splitCommand(line: string): string[] {
  const args: string[] = [];
  let current = "";
  let quote = "";
  let started = false;
  for (const ch of line.trim()) {
    if (quote) {
      if (ch === quote) quote = "";
      else current += ch;
    } else if (ch === '"' || ch === "'") {
      quote = ch;
      started = true;
    } else if (/\s/.test(ch)) {
      if (started || current) args.push(current);
      current = "";
      started = false;
    } else {
      current += ch;
    }
  }
  if (started || current) args.push(current);
  return args;
}

/** Whether one release is older than another. Of a build that is no release nobody knows. */
export function older(version: string, than: string): boolean {
  const [a, b] = [version, than].map((v) => /^(\d+)\.(\d+)\.(\d+)$/.exec(v)?.slice(1).map(Number));
  const at = a && b ? a.findIndex((part, i) => part !== b[i]) : -1;
  return at >= 0 && a![at] < b![at];
}
