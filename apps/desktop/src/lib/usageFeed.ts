import { signal } from "@preact/signals";
import { RequestError } from "./daemon.ts";
import { t } from "./i18n.ts";
import { join } from "./paths.ts";
import { overrides } from "./preferences.ts";
import { clientOf, hostOf, supports, type Host } from "./store.ts";
import { readLimits, type LimitWindow, type Provider } from "./usage.ts";
import { fromBase64 } from "./util.ts";
import { messageFor } from "./validation.ts";

export const providers: Provider[] = ["claude", "codex", "gemini"];
const usagePath = (host: Host, provider: string) => join(host.home, ".worky/usage/" + provider + ".json", host.os);
interface Reading {
  rows: LimitWindow[];
  source: "cli" | "file" | "screen";
  error?: string;
  at?: number;
}
export const readings = signal<Record<string, Partial<Record<Provider, Reading>>>>({});

// Only the normalized percentage and reset time of an explicitly enabled
// Gemini tab live in memory. No terminal content reaches storage or the host.
export function recordGemini(host: Host, percent: number, minutes: number) {
  const id = host.config.id;
  if (overrides(id).geminiLive !== "on" || !host.ready || hostOf(id)?.clientId !== host.clientId) return;
  const at = Date.now();
  const row = { percent, label: "Gemini", resetsAt: at + 60000 * minutes };
  const entry: Reading = { source: "screen", at, rows: [row] };
  readings.value = { ...readings.peek(), [id]: { ...readings.peek()[id], gemini: entry } };
}

async function snapshot(host: Host, provider: Provider): Promise<Reading> {
  const base: Reading = { rows: [], source: "file" };
  try {
    const result = await clientOf(host.config.id).request("fs.read", { path: usagePath(host, provider), length: 32768 });
    if (result.size > 32768) throw Error(t("The usage file is over 32 KB.", "사용량 파일이 32KB를 넘습니다."));
    const data = JSON.parse(new TextDecoder().decode(fromBase64(result.data)));
    const rows = readLimits(data);
    return { ...base, rows, at: typeof data?.updatedAt === "number" ? data.updatedAt : undefined,
      error: !rows.length ? t("No current limits in the usage file.", "사용량 파일에 유효한 한도가 없습니다.") : undefined };
  } catch (err) {
    if (err instanceof RequestError && err.code === "not_found") return base;
    return { ...base, error: err instanceof SyntaxError ? t("The usage file isn't valid JSON.", "사용량 파일이 올바른 JSON이 아닙니다.") : messageFor(err) };
  }
}

const waiting = new Map<string, Promise<void>>();
export async function refreshUsage(host: Host, mode: "poll" | "refresh" | "codex" | "import" = "poll"): Promise<void> {
  const id = host.config.id;
  if (!host.ready || !host.home) return;
  const pending = waiting.get(id);
  if (pending) {
    await pending;
    if (mode === "poll") return;
    return refreshUsage(host, mode);
  }
  const run = async () => {
    const always = overrides(id).codexLive === "on";
    const previous = readings.peek()[id]?.codex;
    const result = await Promise.all(providers.map(async (provider): Promise<[Provider, Reading]> => {
      if (provider !== "codex") return [provider, await snapshot(host, provider)];
      if ((mode === "poll" || mode === "import") && previous?.source === "cli" && Date.now() - (previous.at ?? 0) < 300000) return [provider, previous];
      if (supports(host, "usage.codex") && (mode === "codex" || always)) {
        try {
          const raw = await clientOf(id).request("usage.codex");
          const rows = readLimits(raw);
          if (!rows.length) throw Error(t("No limits reported.", "조회된 한도가 없습니다."));
          return [provider, { rows, source: "cli", at: Date.now() }];
        } catch (e) {
          return [provider, { rows: [], source: "cli", at: Date.now(), error: messageFor(e) }];
        }
      }
      const file = await snapshot(host, provider);
      // Refreshing another provider must not erase a successful one-off
      // Codex reading before its five-minute cache has expired.
      if (!file.rows.length && previous?.source === "cli" && previous.rows.length &&
          Date.now() - (previous.at ?? 0) < 300000) return [provider, previous];
      return [provider, file];
    }));
    if (hostOf(id)?.clientId !== host.clientId) return;
    const next = Object.fromEntries(result);
    const live = readings.peek()[id]?.gemini;
    if (live?.source === "screen" && overrides(id).geminiLive === "on" &&
        (live.rows[0]?.resetsAt ?? 0) > Date.now() && (live.at ?? 0) > (next.gemini?.at ?? 0)) {
      next.gemini = live;
    }
    readings.value = { ...readings.peek(), [id]: next };
  };
  const request = run().finally(() => {
    waiting.delete(id);
  });
  waiting.set(id, request);
  return request;
}
