import { test } from "node:test";
import assert from "node:assert/strict";
import { fitWindow } from "./windowBounds.ts";

const display = {
  name: "laptop", scaleFactor: 1.25, workArea: { position: { x: 0, y: 26 }, size: { width: 1920, height: 1040 } },
};
const saved = { monitor: "laptop", width: 1200, height: 700, x: 80, y: 60, maximized: false };

test("restore the last usable window in device pixels", () => {
  assert.deepEqual(fitWindow(saved, display), { x: 100, y: 101, width: 1500, height: 875, maximized: false });
  assert.deepEqual(fitWindow({ ...saved, x: -160, y: 1600, width: 4000, maximized: true }, display, { width: 16, height: 9 }),
    { x: 0, y: 182, width: 1904, height: 875, maximized: true });
});

test("recentre when the saved monitor disappears or the saved size is invalid", () => {
  assert.deepEqual(fitWindow({ ...saved, monitor: "other" }, display), { x: 210, y: 109, width: 1500, height: 875, maximized: false });
  assert.deepEqual(fitWindow({ ...saved, height: NaN }, display), fitWindow(null, display));
});
