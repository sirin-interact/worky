// A tab or a file on its way to another place in the window.

import { signal } from "@preact/signals";

export interface Dragged {
  /** The task it belongs to, by its key. */
  key: string;
  tab?: string;
  /** A file that may not have a tab yet. */
  path?: string;
}

export const dragged = signal<Dragged | null>(null);

export function startDrag(event: DragEvent, what: Dragged): void {
  event.dataTransfer!.effectAllowed = "move";
  // Without data some systems do not begin at all.
  event.dataTransfer!.setData("application/x-worky", what.tab ?? what.path!);
  // Only then, for the page must not change while the drag begins.
  const begin = setTimeout(() => { dragged.value = what; });
  const events = ["dragend", "pointermove", "pointerdown"] as const;
  const end = (e: Event) => {
    // What is dragged can go away meanwhile, and then nothing says that it ended.
    if (e.type === "pointermove" && (e as PointerEvent).buttons) return;
    clearTimeout(begin);
    dragged.value = null;
    for (const name of events) window.removeEventListener(name, end, true);
  };
  for (const name of events) window.addEventListener(name, end, true);
}
