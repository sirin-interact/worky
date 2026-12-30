import assert from "node:assert/strict";
import { test } from "node:test";

import { setLang } from "./i18n.ts";
import { ago, day, dropOldDefaults, fromBase64, lasting, load, older, splitCommand, toBase64 } from "./util.ts";

test("base64 carries any bytes there and back", () => {
  const bytes = new Uint8Array(70000);
  for (let i = 0; i < bytes.length; i++) bytes[i] = (i * 31) & 0xff;
  assert.deepEqual(fromBase64(toBase64(bytes)), bytes);
  assert.equal(toBase64(new TextEncoder().encode("한글")), "7ZWc6riA");
  assert.equal(toBase64(new Uint8Array(0)), "");
});

test("a command line splits into arguments", () => {
  assert.deepEqual(splitCommand("claude --model claude-fable-5-2"), ["claude", "--model", "claude-fable-5-2"]);
  assert.deepEqual(splitCommand('  node "C:/my scripts/run.js"  --flag '), ["node", "C:/my scripts/run.js", "--flag"]);
  assert.deepEqual(splitCommand("echo 'a b' \"\" c"), ["echo", "a b", "", "c"]);
  assert.deepEqual(splitCommand("   "), []);
});

test("ages are short", () => {
  const now = Date.parse("2026-11-27T12:00:00Z");
  const times = ["2026-11-27T11:59:40Z", "2026-11-27T11:48:00Z", "2026-11-27T09:00:00Z", "2026-11-26T10:00:00Z", "2026-11-23T12:00:00Z", "2026-11-10T12:00:00Z", "not a time"];
  setLang("ko");
  assert.deepEqual(times.map((time) => ago(time, now)), ["방금", "12분 전", "3시간 전", "어제", "4일 전", "2주 전", ""]);
  assert.equal(lasting(times[1]!, now), "12분");
  setLang("en");
  assert.deepEqual(times.map((time) => ago(time, now)), ["Now", "12m", "3h", "Yesterday", "4d", "2w", ""]);
  assert.deepEqual([times[0]!, times[2]!, "not a time"].map((time) => lasting(time, now)), ["", "3 h", ""]);
});

test("defaults an earlier version kept give way once, and choices stay", () => {
  const kept = new Map<string, string>([
    ["worky.leftWidth", "268"], ["worky.rightWidth", "300"],
    ["worky.preferences", JSON.stringify({ editorSize: 13.5, terminalSize: 15, launcher: "", wrap: true })],
  ]);
  const before = Object.getOwnPropertyDescriptor(globalThis, "localStorage");
  Object.defineProperty(globalThis, "localStorage", { configurable: true, value: {
    getItem: (key: string) => kept.get(key) ?? null, setItem: (key: string, value: string) => kept.set(key, value), removeItem: (key: string) => kept.delete(key),
  } });
  try {
    dropOldDefaults();
    assert.equal(kept.has("worky.leftWidth"), false);
    assert.equal(load("rightWidth", 0), 300);
    assert.deepEqual(load("preferences", {}), { terminalSize: 15, wrap: true });
    kept.set("worky.leftWidth", "268");
    dropOldDefaults();
    assert.equal(load("leftWidth", 0), 268);
  } finally {
    if (before) Object.defineProperty(globalThis, "localStorage", before);
    else delete (globalThis as { localStorage?: unknown }).localStorage;
  }
});

test("after a week the day says more than how long ago it was", () => {
  const now = Date.parse("2026-12-30T12:00:00");
  assert.equal(day("2026-12-29T11:00:00", now), "Yesterday");
  assert.equal(day("2026-12-14T11:00:00", now), "Dec 14");
  assert.equal(day("2025-12-14T11:00:00", now), "Dec 14, 2025");
  assert.equal(day("nonsense", now), "");
});

test("an older release is told from a newer one", () => {
  for (const [a, b] of [["0.2.1", "0.2.2"], ["0.2.9", "0.2.10"], ["0.9.9", "1.0.0"], ["0.2.9", "0.3.0"]]) {
    assert.ok(older(a, b), `${a} ${b}`);
    assert.ok(!older(b, a), `${b} ${a}`);
  }
  for (const [a, b] of [["0.2.1", "0.2.1"], ["dev+1a2b3c4", "0.2.2"], ["0.2.1", ""], ["0.2.1-rc.1", "0.2.1"]]) assert.ok(!older(a, b), `${a} ${b}`);
});
