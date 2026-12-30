// Finding the folder of a project: what the text in the line means, and what a
// device has found for it.

import { signal } from "@preact/signals";
import type { Folder, HostOS, Project } from "@worky/protocol";

import { baseName, parent, samePath, separator } from "./paths.ts";
import { absolutePath, sourceValid } from "./validation.ts";

/** What a device's search has found so far. */
export const found = signal<{ hostId: string; find: number; folders: Folder[] } | null>(null);

/** An address is cloned, a path is listed, and anything else is a name to look for. */
export function typedAs(text: string, os: HostOS): "nothing" | "address" | "path" | "name" {
  const value = text.trim().replace(/^"(.*)"$/, "$1");
  if (!value) return "nothing";
  if (absolutePath(value, os) || value === "~" || value.startsWith("~/") || os === "windows" && /^(~\\|[a-z]:$)/i.test(value)) return "path";
  if (/^[a-z][a-z0-9+.-]*:\/\//i.test(value) || sourceValid(value, os)) return "address";
  return "name";
}

/** The folder that is open in a path, and what is typed of a name in it. */
export function splitPath(path: string, os: HostOS): { dir: string; rest: string } {
  const sep = separator(os);
  if (os === "windows" && /^[a-z]:$/i.test(path)) return { dir: path + sep, rest: "" };
  const up = parent(path, os);
  if (path.endsWith(sep) || up === null) return { dir: up === null ? path : path.slice(0, -1) || sep, rest: "" };
  return { dir: up, rest: baseName(path) };
}

/** A name in pieces, with the ones that were looked for marked. */
export function marked(name: string, query: string): [text: string, on: boolean][] {
  const low = name.toLowerCase().normalize("NFC");
  // Where letters are put together differently, the places in one say nothing of the other.
  if (low.length !== name.length) return [[name, false]];
  const on = new Array<boolean>(name.length).fill(false);
  for (const word of query.toLowerCase().normalize("NFC").split(/\s+/).filter(Boolean)) {
    const at = low.indexOf(word);
    if (at >= 0) on.fill(true, at, at + word.length);
  }
  const parts: [string, boolean][] = [];
  for (let i = 0; i < name.length; i++) {
    const last = parts.at(-1);
    if (last && last[1] === on[i]) last[0] += name[i];
    else parts.push([name[i]!, on[i]!]);
  }
  return parts;
}

/** The folders that still fit once more has been typed. */
export function stillFit(folders: Folder[], query: string): Folder[] {
  const words = query.toLowerCase().normalize("NFC").split(/\s+/).filter(Boolean);
  return folders.filter((folder) => { const name = baseName(folder.path).toLowerCase().normalize("NFC"); return words.every((word) => name.includes(word)); });
}

/** Whether a folder is one of the projects, or one of their worktrees. */
export function isKnown(path: string, projects: Project[], os: HostOS): Project | undefined {
  return projects.find((p) => samePath(p.path, path, os) || p.worktrees.some((w) => samePath(w.path, path, os)));
}

/** Where a new repository goes unless it is told: to where most of the others are. */
export function usualPlace(projects: Project[], home: string, os: HostOS): string {
  const count = new Map<string, number>();
  for (const project of projects) {
    const up = parent(project.path, os);
    if (up && parent(up, os)) count.set(up, (count.get(up) ?? 0) + 1);
  }
  return [...count].sort((a, b) => b[1] - a[1])[0]?.[0] ?? home;
}
