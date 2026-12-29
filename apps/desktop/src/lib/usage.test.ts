import assert from "node:assert/strict";
import test from "node:test";

import { setLang } from "./i18n.ts";
import { canIntegrateClaude, geminiQuota, readLimits, remaining } from "./usage.ts";

const now = 1800000000000;
setLang("ko");

test("Gemini accepts only used quota with a recognizable reset interval", () => {
  assert.deepEqual(geminiQuota("│ 35% used (Limit resets in 4h 20m) │"), { percent: 35, minutes: 260 });
  assert.deepEqual(geminiQuota("0% used\n(Limit resets in 2m)"), { percent: 0, minutes: 2 });
  assert.deepEqual(geminiQuota("99.8% used (Limit resets in 9h)"), { percent: 100, minutes: 540 });
  for (const text of ["20% used", "20% left (Limit resets in 1h)", "Context 60%", "12% used (Limit resets in )",
    "120% used (Limit resets in 1h)", "-5% used (Limit resets in 1h)", "23% used (Limit resets in 90m)"]) {
    assert.equal(geminiQuota(text), undefined);
  }
});

test("Claude integration respects custom arguments and wrappers", () => {
  assert.ok(canIntegrateClaude(["claude"]));
  assert.ok(canIntegrateClaude(["C:\\Program Files\\Claude.cmd", "--model", "default"]));
  assert.ok(canIntegrateClaude(["claude", "--settings", '{"fastMode":true}']));
  for (const command of [undefined, [], ["npx", "claude"], ["claude", "--settings=file"], ["claude", "--settings", "custom"]]) {
    assert.ok(!canIntegrateClaude(command));
  }
});

test("Codex rate limit windows show actual reset times", () => {
  const result = readLimits({ result: { rateLimits: {
    primary: { usedPercent: 0, windowDurationMins: 300, resetsAt: now / 1000 + 3900 },
    secondary: { usedPercent: 43.8, windowDurationMins: 10080, resetsAt: now + 176400000 },
  } } }, now);
  assert.deepEqual(result.map((r) => r.percent), [0, 44]);
  assert.deepEqual(result.map((r) => remaining(r, now)), ["1시간 5분", "2일 1시간"]);
});

test("Claude status line windows drop expired data and preserve zero", () => {
  const rows = readLimits({ rate_limits: {
    five_hour: { used_percentage: 45, resets_at: now / 1000 - 1 },
    seven_day: { used_percentage: 0 },
  } }, now);
  assert.deepEqual(rows.map((r) => [r.label, r.percent]), [["주간", 0]]);
});

test("unsupported, invalid and missing readings never become a usage value", () => {
  for (const input of [null, {}, [], "12%", { windows: [{ usedPercent: -1 }, { usedPercent: 300 }] },
    { primary: { usedPercent: null } }, { rateLimits: { primary: { usedPercent: NaN } } }]) {
    assert.deepEqual(readLimits(input, now), []);
  }
  const [row] = readLimits({ windows: [{ label: "일간", usedPercent: 76 }] }, now);
  assert.equal(remaining(row, now), "일간");
});
