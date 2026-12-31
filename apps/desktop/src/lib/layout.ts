// The daemon owns sessions. A pane only remembers where to display a tab.

/** Where a tab can be: in one of two columns, and there above or below. */
export type Pane = "main" | "side" | "mainLow" | "sideLow";
export const PANES: readonly Pane[] = ["main", "side", "mainLow", "sideLow"];

export interface PaneLayout {
  /** The tabs of the column on the right, and those that are below in their column. */
  right?: string[];
  low?: string[];
  /** The one in front of each group. */
  mainTab?: string;
  sideTab?: string;
  mainLowTab?: string;
  sideLowTab?: string;
  /** The terminals below the tabs, and the one of them in front. */
  docks?: string[];
  dock?: string;
  /** Those that were there when the user last hid them. */
  parked?: string[];
  order?: string[];
  recent?: string[];
}

type Groups<T> = Record<Pane, T[]>;
export interface View<T> {
  /** With any tabs there is always a main one. */
  groups: Groups<T>;
  fronts: Partial<Record<Pane, T>>;
  docks: T[];
  dock?: T;
  /** The one that the user is at. */
  front?: T;
}

export const frontKey = (pane: Pane) => `${pane}Tab` as const;
export const lowOf = (pane: Pane): Pane => (pane === "main" || pane === "mainLow" ? "mainLow" : "sideLow");
export const isLow = (pane: Pane): boolean => pane === "mainLow" || pane === "sideLow";
export const isRight = (pane: Pane): boolean => pane === "side" || pane === "sideLow";
const docked = (layout: PaneLayout) => layout.docks ?? (layout.dock ? [layout.dock] : []);

/** Into a place without tabs comes the group below it, and into an empty left column the right one. */
function closeUp<T>({ main, side, mainLow, sideLow }: Groups<T>): Groups<T> {
  if (!main.length) [main, mainLow] = [mainLow, []];
  if (!side.length) [side, sideLow] = [sideLow, []];
  if (!main.length) [main, mainLow, side, sideLow] = [side, sideLow, [], []];
  return { main, side, mainLow, sideLow };
}

export const paneOf = (groups: Groups<{ id: string }>, id: string): Pane | undefined => PANES.find((pane) => groups[pane].some((tab) => tab.id === id));

export function arrange<T extends { id: string }>(tabs: T[], layout: PaneLayout, active?: string): View<T> {
  const order = new Map(layout.order?.map((id, i) => [id, i]));
  const ordered = order.size
    ? [...tabs].sort((a, b) => (order.get(a.id) ?? Infinity) - (order.get(b.id) ?? Infinity))
    : tabs;
  const ids = docked(layout);
  const docks = ordered.filter((t) => ids.includes(t.id) && t.id.startsWith("s:")).sort((a, b) => ids.indexOf(a.id) - ids.indexOf(b.id));
  const dock = docks.find((t) => t.id === layout.dock) ?? docks[0];
  const top = ordered.filter((t) => !docks.includes(t));
  const right = new Set(layout.right);
  const low = new Set(layout.low);
  const at = (pane: Pane) => top.filter((t) => right.has(t.id) === isRight(pane) && low.has(t.id) === isLow(pane));
  const groups = closeUp({ main: at("main"), side: at("side"), mainLow: at("mainLow"), sideLow: at("sideLow") });
  const fronts: View<T>["fronts"] = {};
  for (const pane of PANES) {
    const byId = new Map(groups[pane].map((tab) => [tab.id, tab]));
    // What a group had in front that is no more can be long ago, so that comes last.
    const known = [active, layout[frontKey(pane)], ...(layout.recent ?? []), ...PANES.map((other) => layout[frontKey(other)])];
    fronts[pane] = byId.get(known.find((id) => id && byId.has(id)) ?? "") ?? groups[pane][0];
  }
  return { groups, fronts, docks, dock, front: PANES.map((pane) => fronts[pane]).find((tab) => tab && tab.id === active) ?? fronts.main };
}

/** The groups that are shown where there may be no room for two columns, or for two of them in one. */
export function inRoom<T extends { id: string }>({ groups, fronts, front }: View<T>, wide: boolean, tall: boolean): { pane: Pane; tabs: T[]; front?: T }[] {
  const place = (pane: Pane): Pane => {
    const right = wide && isRight(pane);
    return tall && isLow(pane) ? (right ? "sideLow" : "mainLow") : right ? "side" : "main";
  };
  return PANES.flatMap((pane) => {
    const from = PANES.filter((other) => place(other) === pane);
    const tabs = from.flatMap((other) => groups[other]);
    if (!tabs.length && pane !== "main") return [];
    return [{ pane, tabs, front: [front, ...from.map((other) => fronts[other])].find((tab) => tab && tabs.includes(tab)) }];
  });
}

/** The layout with these groups, in which a tab was put to the front of its own. */
function kept(layout: PaneLayout, given: Groups<string>, id?: string): PaneLayout {
  const groups = closeUp(given);
  const pane = PANES.find((pane) => id !== undefined && groups[pane].includes(id));
  return {
    ...layout, order: PANES.flatMap((pane) => groups[pane]), right: [...groups.side, ...groups.sideLow], low: [...groups.mainLow, ...groups.sideLow],
    ...(pane ? { [frontKey(pane)]: id } : {}),
  };
}

function without(groups: Groups<{ id: string }>, id: string): Groups<string> {
  const others = (pane: Pane) => groups[pane].map((tab) => tab.id).filter((key) => key !== id);
  return { main: others("main"), side: others("side"), mainLow: others("mainLow"), sideLow: others("sideLow") };
}

/** Move one tab, leaving other selections intact. No tab may appear twice. */
export function placeTab(
  tabs: { id: string }[], layout: PaneLayout, id: string, target: Pane | "dock", before?: string,
): PaneLayout {
  if (id === before || (target === "dock" && !id.startsWith("s:"))) return layout;
  const { groups, dock, docks } = arrange(tabs, layout);
  const next = without(groups, id);
  if (target !== "dock") {
    const index = before ? next[target].indexOf(before) : -1;
    next[target].splice(index < 0 ? next[target].length : index, 0, id);
  }
  const below = docks.map((t) => t.id);
  const nextDocks = target !== "dock" ? below.filter((key) => key !== id) : below.includes(id) ? below : [...below, id];
  const dockId = target === "dock" ? id : dock?.id === id ? neighbor(docks, id) : dock?.id;
  return { ...kept(layout, next, target === "dock" ? undefined : id), docks: nextDocks, dock: dockId };
}

/** The layout without a tab that is about to go. A group that it leaves empty is over. */
export function dropTab(tabs: { id: string }[], layout: PaneLayout, id: string): PaneLayout {
  return { ...kept(layout, without(arrange(tabs, layout).groups, id)), recent: layout.recent?.filter((key) => key !== id) };
}

/** The part of a group that a tab gets for itself. Without one it joins the group. */
export type Edge = "left" | "right" | "top" | "bottom";

/** Where in a group a tab is dropped, from 0 to 1 each way. `ratio` is how much of the width the left column gets. */
export function edgeAt(x: number, y: number, can: { beside: boolean; below: boolean }, ratio: number): Edge | undefined {
  const across = Math.min(x, 1 - x);
  const along = Math.min(y, 1 - y);
  if (can.below && along < 0.3 && (!can.beside || along <= across)) return y < 0.5 ? "top" : "bottom";
  return can.beside ? (x < ratio ? "left" : "right") : undefined;
}

/** Gives one tab a part of a group for itself. There are two columns at most, and two groups in each. */
export function splitTab(tabs: { id: string }[], layout: PaneLayout, id: string, pane: Pane, edge?: Edge): PaneLayout {
  const { groups } = arrange(tabs, layout);
  const lower = lowOf(pane);
  const upper: Pane = isRight(pane) ? "side" : "main";
  const beside = (edge === "left" || edge === "right") && !groups.side.length;
  if (!beside && !((edge === "top" || edge === "bottom") && !groups[lower].length)) return placeTab(tabs, layout, id, pane);
  const next = without(groups, id);
  if (edge === "left") [next.side, next.sideLow, next.main, next.mainLow] = [next.main, next.mainLow, [id], []];
  else if (edge === "right") next.side = [id];
  else if (edge === "bottom") next[lower] = [id];
  else [next[lower], next[upper]] = [next[upper], [id]];
  // It can have been below until now.
  const docks = docked(layout).filter((key) => key !== id);
  // The groups are others now. In each the one that was used last is in front.
  const fresh = { ...layout, mainTab: undefined, sideTab: undefined, mainLowTab: undefined, sideLowTab: undefined };
  return { ...kept(fresh, next, id), docks, dock: layout.dock === id ? docks[0] : layout.dock };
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
