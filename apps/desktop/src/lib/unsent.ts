// Text that was written and not sent yet. It is only kept in the window, so
// whatever is about to end that asks first.

import { useEffect } from "preact/hooks";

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

export const anyUnsent = (): boolean => [...holders].some((holder) => holder());
