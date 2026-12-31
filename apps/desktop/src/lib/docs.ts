// The files that are open in tabs: what was read from the daemon, what the
// editor holds now, and whether the two differ.

import type { EditorState } from "@codemirror/state";
import { signal } from "@preact/signals";
import { MAX_FILE_CHUNK } from "@worky/protocol";

import { RequestError } from "./daemon.ts";
import { many, t } from "./i18n.ts";
import { carryEnds, readEnds, writeEnds, type LineEnds } from "./lineEnds.ts";
import { prefs } from "./preferences.ts";
import { clientOf, dialog, report, say } from "./store.ts";
import { fromBase64, toBase64 } from "./util.ts";
import { messageFor } from "./validation.ts";

/** A larger file is not opened: it would not be pleasant to edit here. */
const MAX_OPEN = 4 * 1024 * 1024;

export interface Doc {
  key: string;
  hostId: string;
  path: string;
  status: "loading" | "ready" | "error";
  error: string;
  /** Why the file is shown as a note instead of its contents. */
  unreadable: "" | "binary" | "large";
  size: number;
  /** The daemon's name for the contents that were read or written last. */
  version: string;
  dirty: boolean;
  /** The file changed on disk while there were unsaved edits. */
  conflict: boolean;
  missing?: boolean;
  /** Goes up whenever the text read from disk is replaced. */
  revision: number;
}

interface Contents {
  saved: string;
  /** The editor's state, kept while the file's tab is not in front. */
  state: EditorState | null;
  /** The text as it was changed before the file had an editor. */
  draft?: string;
  /** What `saved` has after each of its lines on the disk. */
  ends: LineEnds;
  bom: boolean;
  scroll?: { top: number; left: number };
  previewTop?: number;
}

export const docs = signal<Record<string, Doc>>({});
const contents = new Map<string, Contents>();
const autosaves = new Map<string, number>();
const saving = new Map<string, Promise<void>>();
const recheck = new Set<string>();

function cancelAutoSave(key: string) {
  window.clearTimeout(autosaves.get(key));
  autosaves.delete(key);
}

function scheduleSave(key: string) {
  cancelAutoSave(key);
  if (!prefs.peek().autoSave) return;
  autosaves.set(key, window.setTimeout(() => {
    autosaves.delete(key);
    const doc = docs.peek()[key];
    if (prefs.peek().autoSave && doc?.dirty && !doc.conflict) void saveDoc(key);
  }, 1000));
}
/** Lines to show once a file has been opened, counted from 1. */
const reveals = new Map<string, number>();

export function docKey(hostId: string, path: string): string {
  return hostId + "\n" + path;
}

function patch(key: string, change: Partial<Doc>): void {
  const doc = docs.value[key];
  if (doc) docs.value = { ...docs.value, [key]: { ...doc, ...change } };
}

interface Whole {
  bytes: Uint8Array;
  version: string;
  size: number;
}

/** Reads a whole file, piece by piece, as it was at one moment. */
export async function readFile(hostId: string, path: string, most = MAX_OPEN, progress?: (part: number) => void): Promise<Whole | "large"> {
  const client = clientOf(hostId);
  for (let attempt = 0; ; attempt++) {
    const parts: Uint8Array[] = [];
    let offset = 0;
    let version = "";
    let size = 0;
    let moved = false;
    for (;;) {
      const piece = await client.request("fs.read", { path, offset, length: MAX_FILE_CHUNK });
      if (piece.size > most) return "large";
      // Another version means the file changed between two pieces, and
      // what was read so far belongs to a file that no longer exists.
      if (parts.length > 0 && piece.version !== version) {
        moved = true;
        break;
      }
      version = piece.version;
      size = piece.size;
      const bytes = fromBase64(piece.data);
      parts.push(bytes);
      offset += bytes.length;
      if (size) progress?.(offset / size);
      if (offset >= size || bytes.length === 0) break;
    }
    if (moved && attempt < 4) continue;
    const all = new Uint8Array(offset);
    let at = 0;
    for (const part of parts) {
      all.set(part, at);
      at += part.length;
    }
    return { bytes: all, version, size };
  }
}

async function loadInto(key: string, hostId: string, path: string): Promise<void> {
  const before = docs.peek()[key];
  const previousText = before?.dirty ? currentText(key) : undefined;
  try {
    const file = await readFile(hostId, path);
    const latest = docs.peek()[key];
    if (!latest || latest.revision !== before?.revision) return;
    if (latest.dirty && (latest !== before || currentText(key) !== previousText)) {
      patch(key, { conflict: true });
      return;
    }
    if (file === "large") {
      if (latest.dirty) return report(t("The file on disk is now too large to open. Your edits are kept.", "디스크의 파일이 너무 커져서 열 수 없습니다. 편집 내용은 유지됩니다."));
      patch(key, { status: "ready", unreadable: "large" });
      return;
    }
    let text: string;
    try {
      if (file.bytes.subarray(0, 8000).includes(0)) throw new Error("binary");
      text = new TextDecoder("utf-8", { fatal: true }).decode(file.bytes);
    } catch {
      if (latest.dirty) return report(t("The file on disk is no longer text. Your edits are kept.", "디스크의 파일이 더 이상 텍스트가 아닙니다. 편집 내용은 유지됩니다."));
      patch(key, { status: "ready", unreadable: "binary", size: file.size, version: file.version });
      return;
    }
    const bom = file.bytes[0] === 0xef && file.bytes[1] === 0xbb && file.bytes[2] === 0xbf;
    const read = readEnds(text);
    contents.set(key, { saved: read.text, state: null, ends: read.ends, bom });
    patch(key, {
      status: "ready",
      unreadable: "",
      error: "",
      size: file.size,
      version: file.version,
      dirty: false,
      conflict: false,
      missing: false,
      revision: (docs.value[key]?.revision ?? 0) + 1,
    });
  } catch (error) {
    if (docs.peek()[key]?.status === "ready") { report(error); return; }
    patch(key, { status: "error", error: messageFor(error) });
  }
}

/** Starts reading a file unless it is open already. */
export function openDoc(hostId: string, path: string): string {
  const key = docKey(hostId, path);
  if (!docs.value[key]) {
    docs.value = {
      ...docs.value,
      [key]: {
        key, hostId, path,
        status: "loading", error: "", unreadable: "",
        size: 0, version: "", dirty: false, conflict: false, revision: 0,
      },
    };
    void loadInto(key, hostId, path);
  }
  return key;
}

export function closeDoc(key: string): void {
  cancelAutoSave(key);
  if (!docs.value[key]) return;
  const { [key]: _, ...rest } = docs.value;
  docs.value = rest;
  contents.delete(key);
  reveals.delete(key);
}

/** The text as it was last read from or written to disk. */
export function savedText(key: string): string {
  return contents.get(key)?.saved ?? "";
}

/** The text as it is in the editor now. */
export function currentText(key: string): string {
  const c = contents.get(key);
  return c ? (c.state ? c.state.sliceDoc() : c.draft ?? c.saved) : "";
}

/** The one place where two texts differ: where it begins, where it ends in the first, and what the second has there. */
export function difference(old: string, text: string): { from: number; to: number; insert: string } {
  const most = Math.min(old.length, text.length);
  let from = 0;
  while (from < most && old.charCodeAt(from) === text.charCodeAt(from)) from++;
  let to = old.length;
  let end = text.length;
  while (to > from && end > from && old.charCodeAt(to - 1) === text.charCodeAt(end - 1)) { to--; end--; }
  return { from, to, insert: text.slice(from, end) };
}

/** The editors on screen take a new text themselves, by document key. */
export const writers = new Map<string, (text: string) => boolean>();

/** Changes the text from outside its editor, as writing in the document view does. */
export function editText(key: string, text: string): void {
  const c = contents.get(key);
  if (!c || text === currentText(key)) return;
  if (writers.get(key)?.(text)) return;
  if (c.state) return keepState(key, c.state.update({ changes: difference(c.state.sliceDoc(), text) }).state);
  c.draft = text;
  const dirty = text !== c.saved;
  if (docs.value[key] && docs.value[key]!.dirty !== dirty) patch(key, { dirty });
  if (dirty) scheduleSave(key);
}

export function rememberScroll(key: string, element: HTMLElement, preview = false): void {
  const c = contents.get(key);
  if (!c) return;
  if (preview) c.previewTop = element.scrollTop;
  else c.scroll = { top: element.scrollTop, left: element.scrollLeft };
}

export function restoreScroll(key: string, element: HTMLElement, preview = false): void {
  const c = contents.get(key);
  if (preview) element.scrollTop = c?.previewTop ?? 0;
  else if (c?.scroll) element.scrollTo(c.scroll.left, c.scroll.top);
}

export function keptState(key: string): EditorState | null {
  return contents.get(key)?.state ?? null;
}

export function keepState(key: string, state: EditorState): void {
  const c = contents.get(key);
  if (!c) return;
  const edited = c.state?.doc !== state.doc;
  c.state = state;
  c.draft = undefined;
  const dirty = state.sliceDoc() !== c.saved;
  if (docs.value[key] && docs.value[key]!.dirty !== dirty) patch(key, { dirty });
  if (edited && dirty) scheduleSave(key);
}

export function reveal(key: string, line: number): void {
  reveals.set(key, line);
  revealed.value++;
}

export function takeReveal(key: string): number | undefined {
  const line = reveals.get(key);
  reveals.delete(key);
  return line;
}

/** Changes when a line is waiting to be shown. */
export const revealed = signal(0);

/** Goes up after every save, for views that show what is on disk. */
export const saved = signal(0);

export function unsavedKeys() {
  return Object.values(docs.peek()).filter((doc) => doc.dirty).map((doc) => doc.key);
}

export function confirmSave(keys: string[], quit = false): Promise<boolean> {
  if (!keys.length) return Promise.resolve(true);
  if (dialog.peek()) return Promise.resolve(false);
  return new Promise((resolve) => { dialog.value = { kind: "save-changes", keys, quit, resolve }; });
}

// Let a single connection finish each write. A conflict or lost connection
// keeps that tab dirty and must never count as a successful save on close.
export async function saveAll(keys = unsavedKeys(), announce = true): Promise<string[]> {
  for (const key of keys) {
    const doc = docs.peek()[key];
    if (doc?.dirty && !doc.conflict) await saveDoc(key);
  }
  const pending = keys.filter((key) => docs.peek()[key]?.dirty);
  if (announce && pending.length) {
    report(many(pending.length, "file couldn't be saved.", "files couldn't be saved.", "파일 #개를 저장하지 못했습니다."));
  } else if (announce && keys.length) say(many(keys.length, "file saved", "files saved", "파일 #개를 저장했습니다"));
  return pending;
}

export async function saveDoc(key: string, overwrite = false): Promise<void> {
  cancelAutoSave(key);
  const previous = saving.get(key);
  if (previous) {
    await previous;
    if (docs.peek()[key]?.dirty && !docs.peek()[key]?.conflict) return saveDoc(key, overwrite);
    return;
  }
  const work = persistDoc(key, overwrite).finally(() => {
    saving.delete(key);
    if (recheck.delete(key)) void checkDoc(key);
  });
  saving.set(key, work);
  await work;
}

async function persistDoc(key: string, overwrite: boolean): Promise<void> {
  const doc = docs.value[key];
  const c = contents.get(key);
  if (!doc || !c || doc.status !== "ready" || doc.unreadable || (!doc.dirty && !(doc.missing && overwrite))) return;
  if (doc.conflict && !overwrite) {
    report(new Error(t("The file changed on disk. Choose which version to keep above the editor.", "디스크의 파일이 변경되었습니다. 편집기 위에서 남길 버전을 고르세요.")));
    return;
  }
  const text = currentText(key);
  const ends = carryEnds(text, c.saved, c.ends);
  const bytes = new TextEncoder().encode((c.bom ? "﻿" : "") + writeEnds(text, ends));
  try {
    const client = clientOf(doc.hostId);
    if (bytes.length > MAX_OPEN) throw Error(t("The file is over the 4 MB limit for editing.", "편집할 수 있는 크기(4MB)를 넘었습니다."));
    const expect = doc.conflict || doc.version === "" ? undefined : doc.version;
    let result = { size: 0, version: "" };
    if (bytes.length > MAX_FILE_CHUNK) {
      if (!client.hello?.capabilities?.includes("fs.save")) {
        throw Error(t("Update workyd on this device to save large files.", "큰 파일을 저장하려면 이 기기의 workyd를 업데이트하세요."));
      }
      const upload = crypto.randomUUID();
      for (let offset = 0; offset < bytes.length; offset += MAX_FILE_CHUNK) {
        const data = toBase64(bytes.subarray(offset, offset + MAX_FILE_CHUNK));
        result = await client.request("fs.save", { path: doc.path, upload, data, offset, size: bytes.length, expect,
          ...(doc.missing ? { exclusive: true } : {}) });
      }
    } else {
      result = await client.request("fs.write", { path: doc.path, data: toBase64(bytes), expect,
        ...(doc.missing ? { exclusive: true } : {}) });
    }
    if (!result.version || result.size !== bytes.length) throw Error(t("The save couldn't be confirmed.", "파일이 저장되었는지 확인하지 못했습니다."));
    if (contents.get(key) !== c) return;
    c.saved = text;
    c.ends = ends;
    patch(key, {
      version: result.version,
      size: result.size,
      missing: false,
      conflict: false,
      dirty: currentText(key) !== text,
    });
    saved.value++;
  } catch (error) {
    if (error instanceof RequestError && ["conflict", "not_found", "already_exists"].includes(error.code)) {
      patch(key, { conflict: true, missing: error.code === "not_found" });
      return;
    }
    report(error);
  }
}

/** Reads the file again, dropping any unsaved edits. */
export async function reloadDoc(key: string): Promise<void> {
  const doc = docs.value[key];
  if (!doc) return;
  await loadInto(key, doc.hostId, doc.path);
}

/**
 * Looks whether a file changed on disk. An agent may be editing the same file,
 * so a file with no unsaved edits simply follows the disk.
 */
export async function checkDoc(key: string): Promise<void> {
  if (saving.has(key)) { recheck.add(key); return; }
  const doc = docs.value[key];
  if (!doc || doc.status !== "ready" || doc.unreadable === "large") return;
  try {
    const stat = await clientOf(doc.hostId).request("fs.stat", { path: doc.path });
    const now = docs.value[key];
    if (saving.has(key)) { recheck.add(key); return; }
    if (!now) return;
    if (now.missing) patch(key, { missing: false, conflict: stat.version !== now.version });
    if (stat.version === now.version) return;
    if (now.dirty) patch(key, { conflict: true });
    else await loadInto(key, doc.hostId, doc.path);
  } catch (error) {
    // Keep the buffer when a file disappears. Never recreate it implicitly.
    if (error instanceof RequestError && error.code === "not_found" && docs.peek()[key]) patch(key, { conflict: true, missing: true });
  }
}
