// What opens under a button and is more than a menu: a list with a button of
// its own, or the choices an agent is started with. It is no window: the rest
// stays in sight, and a click anywhere else closes it.

import { signal } from "@preact/signals";
import type { ComponentChildren } from "preact";
import { useLayoutEffect, useRef } from "preact/hooks";

import { classes } from "../lib/util.ts";
import { roundTab, stops } from "./Form.tsx";
import { menuOpen } from "./Menu.tsx";

interface Open {
  /** Says what it is to those who cannot see it. */
  label: string;
  content: () => ComponentChildren;
  /** What opened it, which gets the focus back. */
  trigger: HTMLElement;
  /** What it stands under, and beside whose edge. The trigger, unless said otherwise. */
  at: HTMLElement;
  /** Above, with the right edges in one line. */
  above?: boolean;
  /** As wide as what it stands under. */
  fill?: boolean;
  gap?: number;
  /** Tells it from others, for what looks after it and for how it is drawn. */
  kind?: string;
}

export const popover = signal<Open | null>(null);

/** Opens it, or closes it when it is there already. */
export function openPopover(trigger: HTMLElement, label: string, content: () => ComponentChildren, options: Partial<Pick<Open, "at" | "above" | "fill" | "gap" | "kind">> = {}): void {
  if (popover.peek()?.trigger === trigger) return closePopover();
  popover.value = { trigger, label, content, at: trigger, ...options };
}

export function closePopover(focus = true): void {
  const open = popover.peek();
  popover.value = null;
  if (focus && open?.trigger.isConnected) open.trigger.focus({ preventScroll: true });
}

export function PopoverLayer() {
  const open = popover.value;
  const box = useRef<HTMLDivElement>(null);

  useLayoutEffect(() => {
    const root = box.current;
    if (!open || !root) return;
    const place = () => {
      if (!open.at.isConnected) return closePopover(false);
      const at = open.at.getBoundingClientRect();
      if (open.fill) root.style.width = at.width + "px";
      const margin = 6;
      const gap = open.gap ?? margin;
      const { offsetWidth: width, offsetHeight: height } = root;
      const left = open.above ? at.right - width : at.left;
      const below = at.bottom + gap;
      const fits = { above: at.top - gap - height >= margin, below: below + height <= window.innerHeight - margin };
      const up = open.above ? fits.above || !fits.below : !fits.below && fits.above;
      root.style.left = Math.max(margin, Math.min(left, window.innerWidth - width - margin)) + "px";
      root.style.top = Math.max(margin, Math.min(up ? at.top - gap - height : below, window.innerHeight - height - margin)) + "px";
    };
    place();
    const observer = new ResizeObserver(place);
    observer.observe(root);
    window.addEventListener("resize", place);
    (root.querySelector<HTMLElement>("[data-first]") ?? stops(root)[0] ?? root).focus({ preventScroll: true });
    // Before a dialog hears of it, so that Escape closes this alone.
    const key = (event: KeyboardEvent) => {
      // What has something of its own to take back does so first.
      if (menuOpen() || event.isComposing || event.key === "Escape" && (event.target as HTMLElement).dataset?.escape !== undefined) return;
      if (event.key === "Escape") { event.preventDefault(); event.stopPropagation(); closePopover(); }
      else if (event.key === "Tab") { event.stopPropagation(); roundTab(event, root); }
    };
    const inside = (target: EventTarget | null) => target instanceof Element && (root.contains(target) || open.trigger.contains(target) || !!target.closest(".menu"));
    const down = (event: MouseEvent) => { if (!inside(event.target)) closePopover(false); };
    // As with a key that leads to another part of the window.
    const focus = (event: FocusEvent) => { if (!inside(event.target)) closePopover(false); };
    window.addEventListener("keydown", key, true);
    window.addEventListener("mousedown", down, true);
    window.addEventListener("focusin", focus);
    return () => {
      observer.disconnect();
      window.removeEventListener("resize", place);
      window.removeEventListener("keydown", key, true);
      window.removeEventListener("mousedown", down, true);
      window.removeEventListener("focusin", focus);
    };
  }, [open]);

  if (!open) return null;
  return <div class={classes("popover", open.kind && "for-" + open.kind)} role="dialog" aria-label={open.label} tabIndex={-1} ref={box}>{open.content()}</div>;
}
