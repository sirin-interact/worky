import assert from "node:assert/strict";
import test from "node:test";

import { arrange, fitPanels, neighbor, placeTab, splitTab } from "./layout.ts";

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
  assert.deepEqual(ids(result.main), ["s:agent", "f:lib.ts"]);
  assert.deepEqual(ids(result.side), ["f:readme.md"]);
  assert.equal(result.mainTab, tabs[1]);
  assert.equal(result.sideTab, result.front);
  assert.equal(result.dock, tabs[3]);
  assert.equal(placeTab(tabs, layout, "f:lib.ts", "dock"), layout);
});

test("dropping onto an earlier tab reorders and merging removes the empty group", () => {
  const split = placeTab(tabs, {}, "f:readme.md", "side");
  const merged = placeTab(tabs, split, "f:readme.md", "main", "s:agent");
  assert.deepEqual(ids(arrange(tabs, merged).main), ["f:readme.md", "s:agent", "f:lib.ts", "s:shell"]);
  assert.deepEqual(merged.right, []);
  assert.equal(placeTab(tabs, merged, "s:agent", "main", "s:agent"), merged);
});

test("a tab that is dropped on a side gets it for itself", () => {
  const recent = ["f:lib.ts", "s:agent"];
  const left = arrange(tabs, splitTab(tabs, { recent, dock: "s:shell" }, "f:readme.md", "main"), "f:readme.md");
  assert.deepEqual([ids(left.main), ids(left.side), ids(left.docks)], [["f:readme.md"], ["s:agent", "f:lib.ts"], ["s:shell"]]);
  assert.deepEqual([left.front, left.sideTab], [tabs[2], tabs[1]]);
  const first = arrange(tabs, splitTab(tabs, { recent }, "s:agent", "main"), "s:agent");
  assert.deepEqual([ids(first.main), ids(first.side)], [["s:agent"], ["f:lib.ts", "f:readme.md", "s:shell"]]);
  // With two groups it joins the one it is dropped on.
  const split = splitTab(tabs, { recent }, "f:readme.md", "side");
  const joined = arrange(tabs, splitTab(tabs, split, "f:readme.md", "main"), "f:readme.md");
  assert.deepEqual([ids(joined.main).at(-1), ids(joined.side)], ["f:readme.md", []]);
  assert.deepEqual(ids(arrange(tabs, splitTab(tabs, split, "s:shell", "side"), "s:shell").side), ["f:readme.md", "s:shell"]);
});

test("a disappearing session or last main tab cannot leave a blank pane", () => {
  const layout = { right: ["f:readme.md", "f:lib.ts"], dock: "s:gone", order: ["s:gone", "f:lib.ts"] };
  const { main, side, front, dock } = arrange(tabs.slice(1, 3), layout, "f:readme.md");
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
  assert.equal(result.mainTab, tabs[1]);
  assert.equal(result.sideTab, tabs[2]);
});

test("several terminals share the place below", () => {
  const tabs = ["s:1", "s:2", "s:3", "f:a"].map((id) => ({ id }));
  let layout = placeTab(tabs, {}, "s:1", "dock");
  layout = placeTab(tabs, layout, "s:2", "dock");
  let view = arrange(tabs, layout);
  assert.deepEqual([view.docks.map((t) => t.id), view.dock?.id, view.main.map((t) => t.id)], [["s:1", "s:2"], "s:2", ["s:3", "f:a"]]);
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
