// The app speaks English and Korean. Both are written where they are used, so
// that neither can be forgotten when the other changes.

import { signal } from "@preact/signals";

export type Lang = "en" | "ko";

/** Each language in its own name, for the setting. */
export const LANGS: { id: Lang; name: string }[] = [
  { id: "ko", name: "한국어" },
  { id: "en", name: "English" },
];

const KEY = "worky.language";

function first(): Lang {
  try {
    const kept = localStorage.getItem(KEY);
    if (kept === "en" || kept === "ko") return kept;
  } catch {
    // Without a store the system's language is asked every time.
  }
  return typeof navigator !== "undefined" && /^ko\b/i.test(navigator.language) ? "ko" : "en";
}

export const lang = signal<Lang>(first());

export function setLang(next: Lang): void {
  lang.value = next;
  try {
    localStorage.setItem(KEY, next);
  } catch {
    // The choice then lasts as long as the window.
  }
}

/** One text in the language the user picked. */
export function t(en: string, ko: string): string {
  return lang.value === "ko" ? ko : en;
}

/** A number of things, where English tells one from many. */
export function many(n: number, one: string, more: string, ko: string): string {
  return t(`${n} ${n === 1 ? one : more}`, ko.replace("#", String(n)));
}

/**
 * A word with the Korean particle that fits how it ends: josa("파일", "을", "를")
 * is "파일을". Latin words are taken the way they are read aloud, so
 * "data.json" ends like 제이슨 and "main.ts" like 에스.
 */
export function josa(word: string, closed: string, open: string): string {
  const last = word.trim().at(-1)?.toLowerCase() ?? "";
  const code = last.charCodeAt(0);
  const final = code >= 0xac00 && code <= 0xd7a3 ? (code - 0xac00) % 28 : /[lmn0136-8]/.test(last) ? (/[l178]/.test(last) ? 8 : 1) : 0;
  // 로 also follows ㄹ.
  return word + (final && !(final === 8 && open === "로") ? closed : open);
}
