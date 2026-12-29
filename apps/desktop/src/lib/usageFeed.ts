import { effect, signal } from "@preact/signals";
import type { Account, Agent } from "@worky/protocol";

import { readAccountLimits } from "./accountActions.ts";
import { defaultAccount, findAccount } from "./accounts.ts";
import { agentOf } from "./agents.ts";
import { RequestError } from "./daemon.ts";
import { t } from "./i18n.ts";
import { join } from "./paths.ts";
import { detected } from "./launch.ts";
import { prefs, showsUsage } from "./preferences.ts";
import { clientOf, current, hostOf, hosts, supports, type Host } from "./store.ts";
import { readLimits, type LimitWindow, type Provider } from "./usage.ts";
import { fromBase64 } from "./util.ts";
import { messageFor } from "./validation.ts";

export const providers: Provider[] = ["claude", "codex", "agy", "gemini"];
/** When the usage of an agent shows up. The others tell it right away. */
export const HINT: Partial<Record<Provider, () => string>> = {
  claude: () => t("Once Claude has run in Worky", "Worky에서 Claude를 쓰면 표시"),
  gemini: () => t("Read from /stats in a Gemini tab", "Gemini 탭의 /stats 화면에서 읽음"),
};
const usagePath = (host: Host, provider: string) => join(host.home, ".worky/usage/" + provider + ".json", host.os);
interface Reading {
  rows: LimitWindow[];
  source: "cli" | "file" | "screen" | "account";
  error?: string;
  at?: number;
}
export const readings = signal<Record<string, Partial<Record<Provider, Reading>>>>({});

// Only the normalized percentage and reset time of a Gemini tab live in
// memory. No terminal content reaches storage or the host.
export function recordGemini(host: Host, percent: number, minutes: number) {
  const id = host.config.id;
  if (!showsUsage(id, "gemini") || !host.ready || hostOf(id)?.clientId !== host.clientId) return;
  const at = Date.now();
  const row = { percent, label: t("Quota", "한도"), resetsAt: at + 60000 * minutes };
  const entry: Reading = { source: "screen", at, rows: [row] };
  readings.value = { ...readings.peek(), [id]: { ...readings.peek()[id], gemini: entry } };
}

const asking = new Set<string>();
/** Antigravity takes a few seconds and a good part of a core to answer. So it is
 * asked seldom, and the others are not kept waiting for it. */
async function askAgy(host: Host, now: boolean) {
  const id = host.config.id;
  const last = readings.peek()[id]?.agy;
  const put = (reading: Reading) => {
    if (hostOf(id)?.clientId === host.clientId) readings.value = { ...readings.peek(), [id]: { ...readings.peek()[id], agy: reading } };
  };
  if (!supports(host, "usage.agy") || !showsUsage(id, "agy") || !detected(host, "agy")) {
    if (last) put({ rows: [], source: "cli" });
    return;
  }
  if (asking.has(id) || !now && Date.now() - (last?.at ?? 0) < 600000) return;
  asking.add(id);
  try {
    const rows = readLimits(await clientOf(id).request("usage.agy"));
    if (!rows.length) throw Error(t("No limits reported.", "조회된 한도가 없습니다."));
    put({ rows, source: "cli", at: Date.now() });
  } catch (e) {
    put({ rows: [], source: "cli", at: Date.now(), error: messageFor(e) });
  } finally { asking.delete(id); }
}

async function snapshot(host: Host, provider: Provider): Promise<Reading> {
  const base: Reading = { rows: [], source: "file" };
  try {
    const result = await clientOf(host.config.id).request("fs.read", { path: usagePath(host, provider), length: 32768 });
    if (result.size > 32768) throw Error(t("The usage file is over 32 KB.", "사용량 파일이 32KB를 넘습니다."));
    const data = JSON.parse(new TextDecoder().decode(fromBase64(result.data)));
    return { ...base, rows: readLimits(data), at: typeof data?.updatedAt === "number" ? data.updatedAt : undefined };
  } catch (err) {
    if (err instanceof RequestError && err.code === "not_found") return base;
    return { ...base, error: err instanceof SyntaxError ? t("The usage file isn't valid JSON.", "사용량 파일이 올바른 JSON이 아닙니다.") : messageFor(err) };
  }
}

/** The account whose usage counts now: that of the agent of the task in front,
 * or the one it would get. The agent's own login is read the way it always was. */
function shownAccount(host: Host, provider: Provider): Account | undefined {
  const id = host.config.id;
  const ws = current.peek();
  const here = ws?.hostId === id ? ws : undefined;
  const session = here?.agent && agentOf(here.agent).id === provider ? here.agent : undefined;
  const account = findAccount(id, session?.account) ?? defaultAccount(id, provider as Agent, here?.projectId);
  return account && !account.own && supports(host, "account.usage") ? account : undefined;
}

let shown = "";
effect(() => {
  const host = current.value?.host ?? hosts.value.find((h) => h.config.local);
  if (!host?.ready || !prefs.value.showUsage) return;
  const next = [host.config.id, ...providers.map((provider) => shownAccount(host, provider)?.id ?? "")].join();
  if (next === shown) return;
  // Nothing was read for an account so far, so there is nothing to replace.
  const first = !shown;
  shown = next;
  if (!first) void refreshUsage(host, "account");
});

const waiting = new Map<string, Promise<void>>();
/** What Codex said last about its own login, by host. */
const ownCodex = new Map<string, Reading>();
/** "account" reads what another account needs, and does not make do with a reading under way. */
export async function refreshUsage(host: Host, mode: "poll" | "refresh" | "codex" | "import" | "account" = "poll"): Promise<void> {
  const id = host.config.id;
  if (!host.ready || !host.home) return;
  const pending = waiting.get(id);
  if (pending) {
    await pending;
    if (mode === "poll") return;
    return refreshUsage(host, mode);
  }
  if (mode === "account") mode = "poll";
  void askAgy(host, mode === "refresh");
  const run = async () => {
    const always = showsUsage(id, "codex") && detected(host, "codex");
    // An account's numbers can have stood in their place meanwhile.
    const last = readings.peek()[id]?.codex;
    if (last?.source === "cli") ownCodex.set(id, last);
    const previous = last?.source === "account" ? ownCodex.get(id) : last;
    const result = await Promise.all(providers.filter((provider) => provider !== "agy").map(async (provider): Promise<[Provider, Reading]> => {
      const account = shownAccount(host, provider);
      if (account) {
        const limits = showsUsage(id, provider) ? await readAccountLimits(id, account, mode === "refresh") : undefined;
        return [provider, { rows: limits?.rows ?? [], source: "account", at: limits?.at, error: limits?.error }];
      }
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
    const next: Partial<Record<Provider, Reading>> = Object.fromEntries(result);
    next.agy = readings.peek()[id]?.agy;
    const live = readings.peek()[id]?.gemini;
    if (live?.source === "screen" && showsUsage(id, "gemini") &&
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
