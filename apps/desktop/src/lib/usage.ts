import { t } from "./i18n.ts";

/** Rates shared by a host's optional status-line integrations. */
export interface LimitWindow {
  percent: number;
  label: string;
  resetsAt?: number;
}

export type Provider = "claude" | "codex" | "agy" | "gemini";

export function canIntegrateClaude(command: string[] | undefined): boolean {
  return !!command?.length && /(?:^|[\\/])claude(?:\.(?:cmd|bat|exe))?$/i.test(command[0]!) &&
    // Settings on the command line itself can be added to, a file of the user's cannot.
    !command.some((arg, i) => arg === "--settings" ? !/^\s*\{/.test(command[i + 1] ?? "") : /^--settings=(?!\s*\{)/.test(arg));
}

function object(input: unknown): Record<string, unknown> {
  return typeof input === "object" && input !== null ? input as Record<string, unknown> : {};
}

function duration(minutes: unknown, fallback: string) {
  if (typeof minutes !== "number" || !Number.isFinite(minutes) || minutes <= 0) return fallback;
  if (minutes === 10080) return t("week", "주간");
  if (minutes % 1440 === 0) return minutes / 1440 + t("d", "일");
  if (minutes % 60 === 0) return minutes / 60 + t("h", "시간");
  return minutes + t("m", "분");
}

/** Accept only explicit usage. Missing or expired windows must never look like 0% usage. */
export function readLimits(input: unknown, now = Date.now()): LimitWindow[] {
  const data = object(input);
  const limits = object(data.rateLimits ?? object(data.result).rateLimits ?? data.rate_limits ?? data);
  const rows = Array.isArray(data.windows)
    ? data.windows.slice(0, 2)
    : [limits.primary ?? limits.five_hour, limits.secondary ?? limits.seven_day];
  return rows.flatMap((row, index) => {
    const entry = object(row);
    const percent = entry.usedPercent ?? entry.used_percentage;
    if (typeof percent !== "number" || !Number.isFinite(percent) || percent < 0 || percent > 100) return [];
    const reset = entry.resetsAt ?? entry.resets_at;
    const resetsAt = typeof reset === "number" && Number.isFinite(reset)
      ? reset * (reset < 1e12 ? 1000 : 1) : undefined;
    if (resetsAt !== undefined && resetsAt <= now) return [];
    const label = typeof entry.label === "string" ? entry.label.slice(0, 12)
      : duration(entry.windowDurationMins, index ? t("week", "주간") : t("5h", "5시간"));
    return [{ percent: Math.round(percent), label, resetsAt }];
  });
}

/** A Gemini session also shows e.g. context-window and tool percentages.
 * Accept only an explicit used quota paired with its reset interval. */
export function geminiQuota(screen: string) {
  const format = /(?:^|[\s:│┃])(\d{1,3}(?:\.\d+)?)%\s+used\s*\(\s*Limit\s+resets\s+in\s+(?:(\d{1,3})h\s*)?(?:(\d{1,2})m)?\s*\)/gi;
  const line = [...screen.matchAll(format)].at(-1);
  if (!line) return;
  const used = Number(line[1]);
  const hours = Number(line[2] || 0);
  const minutes = Number(line[3] || 0);
  if (used > 100 || minutes >= 60 || hours > 168 || !hours && !minutes) return;
  return { percent: Math.round(used), minutes: hours * 60 + minutes };
}

export function remaining(window: LimitWindow, now: number): string {
  if (!window.resetsAt) return window.label;
  const minutes = Math.ceil((window.resetsAt - now) / 60000);
  const [d, h, m] = [t("d", "일"), t("h", "시간"), t("m", "분")];
  if (minutes < 60) return Math.max(0, minutes) + m;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return hours + h + (minutes % 60 ? " " + minutes % 60 + m : "");
  return Math.floor(hours / 24) + d + (hours % 24 ? " " + hours % 24 + h : "");
}
