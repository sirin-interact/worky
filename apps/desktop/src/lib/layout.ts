// The daemon owns sessions. A pane only remembers where to display a tab.
export interface PaneLayout {
  right?: string[];
  mainTab?: string;
  sideTab?: string;
  /** The terminals below the tabs, and the one of them in front. */
  docks?: string[];
  dock?: string;
  /** Those that were there when the user last hid them. */
  parked?: string[];
  order?: string[];
  recent?: string[];
}

export type Pane = "main" | "side";

const docked = (layout: PaneLayout) => layout.docks ?? (layout.dock ? [layout.dock] : []);

export function arrange<T extends { id: string }>(tabs: T[], layout: PaneLayout, active?: string) {
  const order = new Map(layout.order?.map((id, i) => [id, i]));
  const ordered = order.size
    ? [...tabs].sort((a, b) => (order.get(a.id) ?? Infinity) - (order.get(b.id) ?? Infinity))
    : tabs;
  const ids = docked(layout);
  const docks = ordered.filter((t) => ids.includes(t.id) && t.id.startsWith("s:")).sort((a, b) => ids.indexOf(a.id) - ids.indexOf(b.id));
  const dock = docks.find((t) => t.id === layout.dock) ?? docks[0];
  const top = ordered.filter((t) => !docks.includes(t));
  const right = new Set(layout.right);
  // If the last main tab closes, promote the remaining group.
  const split = top.some((t) => !right.has(t.id)) && top.some((t) => right.has(t.id));
  const main = split ? top.filter((t) => !right.has(t.id)) : top;
  const side = split ? top.filter((t) => right.has(t.id)) : [];
  const pick = (group: T[], previous?: string) => {
    const byId = new Map(group.map((tab) => [tab.id, tab]));
    for (const id of [active, previous, ...(layout.recent ?? [])]) {
      if (id && byId.has(id)) return byId.get(id);
    }
    return group[0];
  };
  const mainTab = pick(main, layout.mainTab);
  const sideTab = pick(side, layout.sideTab);
  return { main, side, mainTab, sideTab, docks, dock, front: sideTab && sideTab.id === active ? sideTab : mainTab };
}

/** Move one tab, leaving other selections intact. No tab may appear twice. */
export function placeTab(
  tabs: { id: string }[], layout: PaneLayout, id: string, target: Pane | "dock", before?: string,
): PaneLayout {
  if (id === before || (target === "dock" && !id.startsWith("s:"))) return layout;
  const { main, side, dock, docks } = arrange(tabs, layout);
  const others = (group: { id: string }[]) => group.map((t) => t.id).filter((key) => key !== id);
  const left = others(main);
  const right = others(side);
  if (target !== "dock") {
    const group = target === "side" ? right : left;
    const index = before ? group.indexOf(before) : -1;
    group.splice(index < 0 ? group.length : index, 0, id);
  }
  const below = docks.map((t) => t.id);
  const nextDocks = target !== "dock" ? below.filter((key) => key !== id) : below.includes(id) ? below : [...below, id];
  const dockId = target === "dock" ? id : dock?.id === id ? neighbor(docks, id) : dock?.id;
  const next = {
    ...layout, docks: nextDocks, dock: dockId, order: [...left, ...right], right: left.length ? right : [],
    mainTab: target === "main" ? id : layout.mainTab,
    sideTab: target === "side" ? id : layout.sideTab,
  };
  if (!left.length) next.mainTab = next.sideTab;
  return next;
}

/** Puts one tab on a side of its own. Where there was one group, the others get the other side. */
export function splitTab(tabs: { id: string }[], layout: PaneLayout, id: string, target: Pane): PaneLayout {
  const { main, side } = arrange(tabs, layout);
  if (target === "side" || side.length) return placeTab(tabs, layout, id, target);
  const others = main.map((tab) => tab.id).filter((key) => key !== id);
  const first = main[0]?.id === id ? layout : placeTab(tabs, layout, id, "main", main[0]?.id);
  return { ...first, right: others, mainTab: id, sideTab: undefined };
}

export function neighbor(tabs: { id: string }[], id: string): string | undefined {
  const at = tabs.findIndex((tab) => tab.id === id);
  if (at < 0) return;
  return (tabs[at + 1] ?? tabs[at - 1])?.id;
}

/** Preserve a usable editor at the minimum supported window width. */
export function fitPanels(width: number, left: number, right: number, priority: "left" | "right") {
  const minCenter = 440;
  if (width - left - right < minCenter && left && right) {
    if (priority === "right") left = 0;
    else right = 0;
  }
  return {
    left: Math.max(0, Math.min(left, width - 390)),
    right: Math.max(0, Math.min(right, width - 390)),
  };
}
