// Files in a conversation: which one a word of the agent's is about, and which
// were sent along with a message of the user's.

import type { HostOS } from "@worky/protocol";

import { baseName, isWithin, join } from "./paths.ts";
import { viewerOf } from "./viewers.ts";

export interface Place {
  /** Absolute, on the agent's device. */
  path: string;
  /** Counted from 1. */
  line?: number;
}

/** Where the paths of a conversation begin. */
export interface Ground {
  cwd: string;
  os: HostOS;
  home: string;
}

function decoded(text: string): string {
  try { return decodeURIComponent(text); } catch { return text; }
}

/** Takes . and .. out of an absolute path. It never leads out of its drive or share. */
function straight(path: string, os: HostOS): string {
  const sep = os === "windows" ? "\\" : "/";
  const root = os === "windows" ? /^(?:[a-z]:\\|\\\\[^\\]+\\[^\\]+\\?)/i.exec(path)?.[0] ?? "" : "/";
  const parts: string[] = [];
  for (const part of path.slice(root.length).split(sep)) {
    if (part === "..") parts.pop();
    else if (part && part !== ".") parts.push(part);
  }
  return root + (parts.length && root && !root.endsWith(sep) ? sep : "") + parts.join(sep);
}

/**
 * The file that a word or a link of the agent's is about, if it can be one. It
 * need not be there. What is here is looked at without a question, so it is never
 * on a server that the text names: Windows would sign in there.
 */
export function placeOf(text: string, { cwd, os, home }: Ground, link = false): Place | undefined {
  let path = text.trim();
  if (/^file:/i.test(path)) {
    const local = /^file:\/\/(?:localhost)?(\/(?![\\/]).*)$/i.exec(path)?.[1];
    if (!local) return undefined;
    path = decoded(local);
    if (os === "windows") path = path.replace(/^\/(?=[a-z]:)/i, "");
  } else if (link) path = decoded(path);
  if (!path || path.length > 1000 || /[\0-\x1f\x7f]/.test(path)) return undefined;
  const at = /(?:#L(\d+)(?:-L?\d+)?|:(\d+)(?:[:-]\d+)?)$/.exec(path);
  const line = Number(at?.[1] ?? at?.[2]) || undefined;
  if (at) path = path.slice(0, at.index);
  if (/^~[\\/]/.test(path) && home) path = join(home, path.slice(2), os);
  if (os === "windows") {
    // As the shell that comes with Git writes it.
    path = path.replace(/^\/([a-z])(?=\/)/i, (_, drive: string) => drive.toUpperCase() + ":").replace(/\//g, "\\");
    const drive = /^[a-z]:\\/i.test(path);
    // What is left with a colon has a scheme, a stream of a file, or a drive without a place on it.
    if (path.slice(drive ? 2 : 0).includes(":")) return undefined;
    if (path.startsWith("\\\\")) {
      if (/^\\\\[?.]\\/.test(path) || !isWithin(straight(path, os), cwd, os)) return undefined;
    } else if (path.startsWith("\\")) return undefined;
    else if (!drive) path = join(cwd, path, os);
  } else {
    if (/^\/\/|^[a-z][a-z0-9+.-]*:/i.test(path)) return undefined;
    if (!path.startsWith("/")) path = join(cwd, path, os);
  }
  path = straight(path, os);
  return path ? { path, ...(line ? { line } : {}) } : undefined;
}

/** Whether a word set as code reads like the name of a file, so that it is worth a look. */
export const mayBeFile = (code: string): boolean => code.length <= 260 && !/[\n*?"<>|]|^-|^\.+$/.test(code) && /[^\\/.\s][^\\/]*\.[a-z][a-z0-9]{0,9}(?::\d+(?:[:-]\d+)?)?$|^\.[a-z][\w.-]*$/i.test(code);

const PAPERS = /\.(?:csv|tsv|xlsx?|docx?|pptx?|hwpx?|odt|ods|odp|rtf|epub|zip|7z|rar|tar|gz|tgz)$/i;
/** How a file that the agent tells of is shown under its words: a picture, one line, or not at all as with code. */
export function showsAs(path: string): "picture" | "file" | undefined {
  const viewer = viewerOf(path)?.id;
  if (viewer === "image" || viewer === "svg") return "picture";
  return viewer === "pdf" || viewer === "video" || viewer === "audio" || PAPERS.test(path) ? "file" : undefined;
}

export interface Sent {
  path: string;
  name: string;
}

const quoted = (text: string) => text.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");

/** The name a file had before it was sent. What is in front keeps two of the same name apart. */
export const sentName = (path: string): string => baseName(path).replace(/^[0-9a-z]{9,14}-(?=.)/, "");

/**
 * What the user wrote, without what stands in it for the pictures and files that
 * went along. Those are at its start and at its end, in the session's own folder.
 */
export function saidOf(text: string, sessionId: string): { text: string; files: Sent[] } {
  const files: Sent[] = [];
  let rest = text.replace(/^(?:\s*\[Image #\d+\])+\s*/, "");
  const name = `[\\\\/]${quoted(sessionId)}[\\\\/][0-9a-z]{9,14}-`;
  const ends = [new RegExp(`(?:^|\\s+)@"([^"\\n]*${name}[^"\\\\/\\n]+)"\\s*$`), new RegExp(`(?:^|\\s+)@([^\\s"]*${name}[^\\s"\\\\/]+)\\s*$`), new RegExp(`(?:^|\\n)([^"@\\n]*${name}[^"\\\\/\\n]+)\\s*$`)];
  for (;;) {
    const found = ends.map((end) => end.exec(rest)).find(Boolean);
    if (!found) return { text: rest, files };
    files.unshift({ path: found[1]!, name: sentName(found[1]!) });
    rest = rest.slice(0, found.index);
  }
}

/** The output of a tool without the words that stand for the pictures under it. */
export const withoutPictures = (text: string): string => text.split("\n").filter((line) => line.trim() !== "[image]").join("\n");
