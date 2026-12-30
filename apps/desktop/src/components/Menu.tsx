// A small pop-up menu, shown next to whatever opened it.

import { signal } from "@preact/signals";
import type { ComponentChildren } from "preact";
import { useLayoutEffect, useRef } from "preact/hooks";

import { Icon } from "./Icons.tsx";

export interface MenuItem {
  label: string;
  icon?: ComponentChildren;
  hint?: string;
  danger?: boolean;
  checked?: boolean;
  disabled?: boolean;
  onPick: () => void;
}

interface OpenMenu {
  /** The corner the menu grows from. */
  x: number;
  y: number;
  /** Grow upwards and to the left instead, to stay inside the window. */
  up: boolean;
  left: boolean;
  /** As wide as what opened it, for one that stands in for a list. */
  width?: number;
  items: (MenuItem | null)[];
  trigger?: HTMLElement;
}

const open = signal<OpenMenu | null>(null);

/** Opens a menu under an element, or at the pointer for a context menu. */
export function openMenu(at: Element | MouseEvent, items: (MenuItem | null)[], wide = false): void {
  if (at instanceof MouseEvent) {
    at.preventDefault();
    open.value = {
      trigger: at.target instanceof Element ? at.target.closest<HTMLElement>("button") ?? undefined : undefined,
      x: at.clientX,
      y: at.clientY,
      up: at.clientY > window.innerHeight * 0.6,
      left: at.clientX > window.innerWidth - 240,
      items,
    };
    return;
  }
  const box = at.getBoundingClientRect();
  const up = box.top > window.innerHeight * 0.6;
  const left = !wide && box.left > window.innerWidth - 240;
  open.value = {
    trigger: at instanceof HTMLElement ? at : undefined,
    x: left ? box.right : box.left,
    y: up ? box.top - 5 : box.bottom + 5,
    up,
    left,
    width: wide ? box.width : undefined,
    items,
  };
}

export function closeMenu(): void {
  open.value = null;
}

export const menuOpen = (): boolean => !!open.peek();

export function MenuLayer() {
  const menu = open.value;
  const box = useRef<HTMLDivElement>(null);

  // Together with what is seen: a key pressed right after the menu is there
  // is for the menu, and one pressed right after it is gone is not.
  useLayoutEffect(() => {
    if (!menu) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape" || event.key === "Tab") {
        event.preventDefault();
        event.stopPropagation();
        closeMenu();
        menu.trigger?.focus();
        return;
      }
      if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)) return;
      const buttons = [...(box.current?.querySelectorAll<HTMLButtonElement>("button:not(:disabled)") ?? [])];
      if (!buttons.length) return;
      event.preventDefault();
      const i = buttons.indexOf(document.activeElement as HTMLButtonElement);
      const next = event.key === "Home" ? 0 : event.key === "End" ? buttons.length - 1 :
        (i + (event.key === "ArrowDown" ? 1 : -1) + buttons.length) % buttons.length;
      buttons[next].focus();
    };
    const onDown = (event: MouseEvent) => {
      if (!box.current?.contains(event.target as Node)) closeMenu();
    };
    // Before a dialog hears of it, so that Escape closes the menu alone.
    window.addEventListener("keydown", onKey, true);
    window.addEventListener("mousedown", onDown, true);
    window.addEventListener("blur", closeMenu);
    window.addEventListener("resize", closeMenu);
    return () => {
      window.removeEventListener("keydown", onKey, true);
      window.removeEventListener("mousedown", onDown, true);
      window.removeEventListener("blur", closeMenu);
      window.removeEventListener("resize", closeMenu);
    };
  }, [menu]);

  useLayoutEffect(() => {
    const root = box.current;
    if (!root || !menu) return;
    const margin = 6;
    const x = menu.left ? menu.x - root.offsetWidth : menu.x;
    const y = menu.up ? menu.y - root.offsetHeight : menu.y;
    root.style.left = Math.max(margin, Math.min(x, window.innerWidth - root.offsetWidth - margin)) + "px";
    root.style.top = Math.max(margin, Math.min(y, window.innerHeight - root.offsetHeight - margin)) + "px";
    const first = root.querySelector<HTMLElement>("[aria-checked=true]") ?? root.querySelector<HTMLElement>("button:not(:disabled)");
    first?.focus({ preventScroll: true });
    first?.scrollIntoView({ block: "nearest" });
  }, [menu]);

  if (!menu) return null;
  // Labels line up, whether or not each item has an icon of its own.
  const icons = menu.items.some((item) => item?.icon !== undefined);
  const checks = menu.items.some((item) => item?.checked !== undefined);
  return (
    <div class="menu" role="menu" ref={box} style={menu.width ? { width: menu.width + "px", minWidth: 0 } : undefined}>
      {menu.items.map((item, i) => item === null ? <div key={i} class="rule" /> : (
        <button key={i} type="button" role={item.checked === undefined ? "menuitem" : "menuitemradio"} aria-checked={item.checked}
          class={item.danger ? "row del" : "row"} disabled={item.disabled} 
          // What opened the menu has the focus again, so that a window opened from it can give it back.
          onClick={() => { closeMenu(); menu.trigger?.focus({ preventScroll: true }); item.onPick(); }}>
          {icons && <span class="slot">{item.icon}</span>}
          <span class="grow cut">{item.label}</span>
          {item.hint && <span class="aside cut">{item.hint}</span>}
          {checks && <span class="slot">{item.checked && <Icon name="check" size={15} />}</span>}
        </button>
      ))}
    </div>
  );
}
