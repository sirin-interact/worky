// Text that was written and not sent yet. It is only kept in the window, so
// whatever is about to end that asks first.

import { useEffect, useState } from "preact/hooks";

const holders = new Set<() => boolean>();

/** Names a place that may have such text, and how to find out. */
export function holdsUnsent(holder: () => boolean): () => void {
  holders.add(holder);
  return () => { holders.delete(holder); };
}

/** The same for text that only a component has. */
export function useUnsent(text: string): void {
  const unsent = !!text.trim();
  useEffect(() => unsent ? holdsUnsent(() => true) : undefined, [unsent]);
}

const drafts = new Set<Map<string, string>>();

/**
 * A place for texts whose field can go away while they are written: another tab is
 * shown, or a window is closed by accident. Each has a key. `counts` says whether
 * one can still be sent, for only then is it a loss.
 */
export function draftsOf(counts: (key: string) => boolean): Map<string, string> {
  const kept = new Map<string, string>();
  drafts.add(kept);
  holdsUnsent(() => [...kept].some(([key, text]) => !!text.trim() && counts(key)));
  return kept;
}

/** The text of a field, which is there again when the field is. */
export function useDraft(kept: Map<string, string>, key: string, first = ""): [text: string, write: (text: string) => void] {
  const [text, setText] = useState(kept.get(key) ?? first);
  return [text, (next) => {
    if (next === first) kept.delete(key);
    else kept.set(key, next);
    setText(next);
  }];
}

/** Drops what was written for something that is gone, as another one can come to have its key. */
export function dropDrafts(key: string): void {
  for (const kept of drafts) kept.delete(key);
}

export const anyUnsent = (): boolean => [...holders].some((holder) => holder());
