// Small pieces of state shared with the tab strip and inspector. The editor
// and Markdown renderer can load on demand, independently of the shell.
import { signal } from "@preact/signals";

import type { EditedLines } from "./patch.ts";

export interface Heading {
  id: string;
  text: string;
  level: number;
  element: HTMLElement;
}

export const outlines = signal<Record<string, Heading[]>>({});
export const activeHeading = signal<Record<string, string>>({});
/** Which lines git says are different, by document key. */
export const lineEdits = signal<Record<string, EditedLines>>({});
export const cursorInfo = signal({ key: "", line: 1, column: 1, language: "" });
/** The terminals on screen, by session id. */
export const terminals = new Map<string, { prepare: () => void; focus: () => void }>();
export const editorSearch = new Map<string, () => void>();
