import assert from "node:assert/strict";
import test from "node:test";

import { arrange, edgeAt, fitPanels, inRoom, neighbor, paneOf, placeTab, splitTab, type PaneLayout } from "./layout.ts";

const tabs = ["s:agent", "f:lib.ts", "f:readme.md", "s:shell"].map((id) => ({ id }));
const ids = (group: { id: string }[]) => group.map((item) => item.id);

test("the first tab is visible without a saved active tab", () => {
  assert.equal(arrange(tabs, {}).front, tabs[0]);
  assert.equal(arrange(tabs, {}, "missing").front, tabs[0]);
  assert.equal(arrange([], {}).front, undefined);
});

test("splitting keeps the main selection, a dock is never duplicated", () => {
  const split = placeTab(tabs, { mainTab: "f:lib.ts" }, "f:readme.md", "side");
  const layout = placeTab(tabs, split, "s:shell", "dock");
  const result = arrange(tabs, layout, "f:readme.md");
  assert.deepEqual(ids(result.groups.main), ["s:agent", "f:lib.ts"]);
  assert.deepEqual(ids(result.groups.side), ["f:readme.md"]);
  assert.equal(result.fronts.main, tabs[1]);
  assert.equal(result.fronts.side, result.front);
  assert.equal(result.dock, tabs[3]);
  assert.equal(placeTab(tabs, layout, "f:lib.ts", "dock"), layout);
});

test("dropping onto an earlier tab reorders and merging removes the empty group", () => {
  const split = placeTab(tabs, {}, "f:readme.md", "side");
  const merged = placeTab(tabs, split, "f:readme.md", "main", "s:agent");
  assert.deepEqual(ids(arrange(tabs, merged).groups.main), ["f:readme.md", "s:agent", "f:lib.ts", "s:shell"]);
  assert.deepEqual(merged.right, []);
  assert.equal(placeTab(tabs, merged, "s:agent", "main", "s:agent"), merged);
});

test("a tab that is dropped at an edge gets that part for itself", () => {
  const recent = ["f:lib.ts", "s:agent"];
  const left = arrange(tabs, splitTab(tabs, { recent, dock: "s:shell" }, "f:readme.md", "main", "left"), "f:readme.md");
  assert.deepEqual([ids(left.groups.main), ids(left.groups.side), ids(left.docks)], [["f:readme.md"], ["s:agent", "f:lib.ts"], ["s:shell"]]);
  assert.deepEqual([left.front, left.fronts.side], [tabs[2], tabs[1]]);
  const first = arrange(tabs, splitTab(tabs, { recent }, "s:agent", "main", "left"), "s:agent");
  assert.deepEqual([ids(first.groups.main), ids(first.groups.side)], [["s:agent"], ["f:lib.ts", "f:readme.md", "s:shell"]]);
  // With two columns it joins the one it is dropped on.
  const split = splitTab(tabs, { recent }, "f:readme.md", "main", "right");
  const joined = arrange(tabs, splitTab(tabs, split, "f:readme.md", "main"), "f:readme.md");
  assert.deepEqual([ids(joined.groups.main).at(-1), ids(joined.groups.side)], ["f:readme.md", []]);
  assert.deepEqual(ids(arrange(tabs, splitTab(tabs, split, "s:shell", "side", "left"), "s:shell").groups.side), ["f:readme.md", "s:shell"]);
});

/** The groups in the order of the panes, such as "agent lib | readme | shell |". */
const say = (layout: PaneLayout, active?: string) => {
  const { groups } = arrange(tabs, layout, active);
  return [groups.main, groups.side, groups.mainLow, groups.sideLow].map((group) => ids(group).map((id) => id.replace(/^.:|\..*$/g, "")).join(" ")).join(" | ");
};

test("there are up to four groups", () => {
  let layout = splitTab(tabs, {}, "f:readme.md", "main", "bottom");
  assert.equal(say(layout), "agent lib shell |  | readme | ");
  assert.equal(arrange(tabs, layout, "f:readme.md").fronts.mainLow, tabs[2]);
  // Two that stand over each other stay so on their side.
  layout = splitTab(tabs, layout, "s:shell", "main", "right");
  assert.equal(say(layout), "agent lib | shell | readme | ");
  layout = splitTab(tabs, layout, "f:lib.ts", "side", "top");
  assert.equal(say(layout), "agent | lib | readme | shell");
  // There is no fifth.
  assert.equal(say(splitTab(tabs, layout, "s:shell", "main", "left")), "agent shell | lib | readme | ");
  assert.equal(say(splitTab(tabs, layout, "s:shell", "main", "bottom")), "agent shell | lib | readme | ");
  // One that leaves its group makes room for the one below, and a column for the other.
  assert.equal(say(placeTab(tabs, layout, "f:lib.ts", "main")), "agent lib | shell | readme | ");
  assert.equal(say(placeTab(tabs, layout, "s:agent", "side")), "readme | lib agent |  | shell");
  let one = placeTab(tabs, layout, "s:agent", "side");
  one = placeTab(tabs, one, "f:readme.md", "side");
  assert.equal(say(one), "lib agent readme |  | shell | ");
  assert.deepEqual([one.right, one.low], [[], ["s:shell"]]);
  assert.equal(paneOf(arrange(tabs, one).groups, "s:shell"), "mainLow");
  // The same when a tab is gone that the layout still knows.
  const { groups, front } = arrange(tabs.slice(1), layout, "f:readme.md");
  assert.deepEqual([ids(groups.main), ids(groups.side), ids(groups.sideLow)], [["f:readme.md"], ["f:lib.ts"], ["s:shell"]]);
  assert.equal(front, tabs[2]);
});

test("where there is no room, groups are shown as one", () => {
  const layout = { right: ["f:lib.ts", "s:shell"], low: ["f:readme.md", "s:shell"] };
  const view = arrange(tabs, layout, "s:shell");
  const shown = (wide: boolean, tall: boolean) => inRoom(view, wide, tall).map(({ pane, tabs, front }) => `${pane}: ${ids(tabs).join(" ")} (${front?.id})`);
  assert.equal(shown(true, true).length, 4);
  assert.deepEqual(shown(false, true), ["main: s:agent f:lib.ts (s:agent)", "mainLow: f:readme.md s:shell (s:shell)"]);
  assert.deepEqual(shown(true, false), ["main: s:agent f:readme.md (s:agent)", "side: f:lib.ts s:shell (s:shell)"]);
  assert.deepEqual(shown(false, false), ["main: s:agent f:lib.ts f:readme.md s:shell (s:shell)"]);
  assert.deepEqual(inRoom(arrange([], {}), true, true).map(({ pane }) => pane), ["main"]);
});

test("the nearest edge says which part a tab gets", () => {
  const both = { beside: true, below: true };
  assert.deepEqual([edgeAt(0.9, 0.5, both, 0.6), edgeAt(0.3, 0.5, both, 0.6), edgeAt(0.5, 0.9, both, 0.6), edgeAt(0.5, 0.05, both, 0.6), edgeAt(0.97, 0.9, both, 0.6)], ["right", "left", "bottom", "top", "right"]);
  const below = { beside: false, below: true };
  assert.deepEqual([edgeAt(0.05, 0.5, below, 0.6), edgeAt(0.05, 0.8, below, 0.6)], [undefined, "bottom"]);
  assert.equal(edgeAt(0.5, 0.95, { beside: false, below: false }, 0.6), undefined);
});

test("a disappearing session or last main tab cannot leave a blank pane", () => {
  const layout = { right: ["f:readme.md", "f:lib.ts"], dock: "s:gone", order: ["s:gone", "f:lib.ts"] };
  const { groups: { main, side }, front, dock } = arrange(tabs.slice(1, 3), layout, "f:readme.md");
  assert.deepEqual(ids(main), ["f:lib.ts", "f:readme.md"]);
  assert.deepEqual(side, []);
  assert.equal(front, tabs[2]);
  assert.equal(dock, undefined);
  assert.equal(neighbor(main, "f:lib.ts"), "f:readme.md");
  assert.equal(neighbor(main, "f:readme.md"), "f:lib.ts");
});

test("narrow windows give the most recently requested panel priority", () => {
  assert.deepEqual(fitPanels(1440, 268, 264, "left"), { left: 268, right: 264 });
  assert.deepEqual(fitPanels(720, 268, 264, "left"), { left: 268, right: 0 });
  assert.deepEqual(fitPanels(720, 268, 264, "right"), { left: 0, right: 264 });
  assert.deepEqual(fitPanels(720, 0, 510, "right"), { left: 0, right: 330 });
});

test("splitting a document keeps the last code file visible ahead of older sessions", () => {
  const layout = placeTab(tabs, {
    mainTab: "f:readme.md", recent: ["f:readme.md", "f:gone.ts", "f:lib.ts", "s:agent"],
  }, "f:readme.md", "side");
  const result = arrange(tabs, layout, "f:readme.md");
  assert.equal(result.fronts.main, tabs[1]);
  assert.equal(result.fronts.side, tabs[2]);
});

test("several terminals share the place below", () => {
  const tabs = ["s:1", "s:2", "s:3", "f:a"].map((id) => ({ id }));
  let layout = placeTab(tabs, {}, "s:1", "dock");
  layout = placeTab(tabs, layout, "s:2", "dock");
  let view = arrange(tabs, layout);
  assert.deepEqual([view.docks.map((t) => t.id), view.dock?.id, view.groups.main.map((t) => t.id)], [["s:1", "s:2"], "s:2", ["s:3", "f:a"]]);
  layout = placeTab(tabs, layout, "s:1", "dock");
  assert.deepEqual([layout.docks, layout.dock], [["s:1", "s:2"], "s:1"]);
  layout = placeTab(tabs, layout, "s:1", "main");
  view = arrange(tabs, layout);
  assert.deepEqual([view.docks.map((t) => t.id), view.dock?.id], [["s:2"], "s:2"]);
  // One that ended leaves its place to another.
  view = arrange(tabs.slice(1), { docks: ["s:1", "s:2"], dock: "s:1" });
  assert.equal(view.dock?.id, "s:2");
  // Kept from a version that knew only one.
  assert.equal(arrange(tabs, { dock: "s:3" }).dock?.id, "s:3");
});
