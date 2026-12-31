// How much of their limits the agents have used, where a host tells: a short
// line under the tasks, and all of it in a panel that a click opens above it.

import { signal } from "@preact/signals";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";

import { agentOf, LAUNCHERS } from "../lib/agents.ts";
import { t } from "../lib/i18n.ts";
import { detected } from "../lib/launch.ts";
import { openSettings, showsUsage } from "../lib/preferences.ts";
import { now, onQuiet, report, supports, type Host } from "../lib/store.ts";
import { remaining, type LimitWindow, type Provider } from "../lib/usage.ts";
import { HINT, providers, readings, refreshUsage } from "../lib/usageFeed.ts";
import { ago, classes } from "../lib/util.ts";
import { AgentMark, Icon } from "./Icons.tsx";

const COLOR = { claude: "var(--coral)", codex: "var(--muted)", agy: "var(--sky)", gemini: "var(--sky)" };
const nameOf = (id: Provider) => LAUNCHERS.find((l) => l.id === id)!.label;

/** Where the panel stands while it is open: over the line that opened it. */
const panel = signal<{ left: number; bottom: number } | null>(null);

/** The agents that have a place in the line, each with the limits that still count. */
function listed(host: Host): { id: Provider; rows: LimitWindow[] }[] {
  const limits = readings.value[host.config.id];
  return providers.flatMap((id) => {
    const rows = (limits?.[id]?.rows ?? []).filter((row) => !row.resetsAt || row.resetsAt > now.value);
    return !showsUsage(host.config.id, id) || !rows.length && (id === "gemini" || !detected(host, id)) ? [] : [{ id, rows }];
  });
}

function Panel({ host }: { host: Host }) {
  const box = useRef<HTMLDivElement>(null);
  const [busy, setBusy] = useState(false);
  const close = () => (panel.value = null);
  // Before it is seen: a key pressed as soon as it is there must find it listening.
  useLayoutEffect(() => {
    box.current?.focus({ preventScroll: true });
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      event.preventDefault();
      event.stopPropagation();
      close();
    };
    // The line itself closes it with the click that would open it again.
    const onDown = (event: MouseEvent) => {
      const target = event.target as Element | null;
      if (!box.current?.contains(target) && !target?.closest?.(".quota")) close();
    };
    window.addEventListener("keydown", onKey, true);
    window.addEventListener("mousedown", onDown, true);
    window.addEventListener("blur", close);
    window.addEventListener("resize", close);
    return () => {
      window.removeEventListener("keydown", onKey, true);
      window.removeEventListener("mousedown", onDown, true);
      window.removeEventListener("blur", close);
      window.removeEventListener("resize", close);
    };
  }, []);
  const limits = readings.value[host.config.id];
  // Each has a time of its own: Codex is asked, and Claude only tells while it works.
  const age = (id: Provider) => { const at = limits?.[id]?.at; return at ? ago(new Date(at).toISOString(), now.value) : ""; };
  const read = async () => {
    setBusy(true);
    try { await refreshUsage(host, "refresh"); } catch (error) { report(error); } finally { setBusy(false); }
  };
  const settings = (provider?: Provider) => {
    close();
    openSettings("agents", provider && { hostId: host.config.id, provider });
  };
  return (
    <div class="usage" role="dialog" aria-label={t("Usage", "사용량")} tabIndex={-1} ref={box} style={{ left: panel.value!.left + "px", bottom: panel.value!.bottom + "px" }}>
      <header>
        <b>{t("Usage", "사용량")}</b>
        <span class="aside cut grow">{!host.config.local && host.config.label}</span>
        <button type="button" class="ib s" disabled={busy} aria-label={t("Read again", "새로 읽기")} title={t("Read again", "새로 읽기")} onClick={() => void read()}><Icon name="refresh-cw" size={14} /></button>
      </header>
      {listed(host).map(({ id, rows }) => (
        <section key={id}>
          <button type="button" class="row" title={t("Agent settings", "에이전트 설정")} onClick={() => settings(id)}>
            <span class="slot"><AgentMark kind={{ id }} size={16} /></span><span class="cut grow">{nameOf(id)}</span>{!!rows.length && <span class="aside">{age(id)}</span>}<Icon name="chevron-right" size={14} color="var(--dim)" />
          </button>
          {rows.map((row) => (
            <div key={row.label} class="usage-row num">
              <span class="cut">{row.label}</span>
              <span class="quota-bar"><span style={{ width: row.percent + "%", background: COLOR[id] }} /></span>
              <span>{row.percent}%</span>
              <span class="cut">{row.resetsAt ? t(`in ${remaining(row, now.value)}`, `${remaining(row, now.value)} 후`) : ""}</span>
            </div>
          ))}
          {!rows.length && <p class="usage-note">{limits?.[id]?.error || HINT[id]?.()}</p>}
        </section>
      ))}
      <div class="rule" />
      <button type="button" class="row" onClick={() => settings()}><span class="slot"><Icon name="settings" size={15} color="var(--muted)" /></span>{t("Agent settings", "에이전트 설정")}</button>
    </div>
  );
}

export function Usage({ host }: { host?: Host }) {
  // Which agents are there decides whom to ask, so that comes first.
  const ready = !!host?.ready && !!host.home && (!!host.info || !supports(host, "host.info"));
  const asked = ready && ["codex", "agy"].filter((id) => detected(host, id)).join();
  useEffect(() => {
    if (!ready || !host) return;
    const update = () => { if (!document.hidden) void refreshUsage(host); };
    const timer = window.setInterval(update, 60000);
    document.addEventListener("visibilitychange", update);
    // Claude tells it with each answer.
    const quiet = onQuiet((id, session) => { if (id === host.config.id && agentOf(session).id === "claude") update(); });
    update();
    return () => { quiet(); clearInterval(timer); document.removeEventListener("visibilitychange", update); };
  }, [host?.config.id, host?.clientId, ready, asked]);
  // Another device's numbers are another panel.
  useEffect(() => () => { panel.value = null; }, [host?.config.id]);
  if (!ready) return null;
  const limits = readings.value[host.config.id];
  const agents = listed(host);
  const open = !!panel.value && agents.length > 0;
  const toggle = (event: MouseEvent) => {
    const line = (event.currentTarget as Element).closest(".side-foot")!.getBoundingClientRect();
    panel.value = panel.value ? null : { left: line.left + 10, bottom: window.innerHeight - line.top + 2 };
  };
  return <>
    {agents.map(({ id, rows }) => {
      const detail = rows.map((r) => `${r.label} ${r.percent}%`).join(", ") || limits?.[id]?.error || HINT[id]?.() || "";
      return (
        <button key={id} type="button" class={classes("quota", id, !rows[0] && "none")} title={[nameOf(id), !rows[0] && detail].filter(Boolean).join("\n")}
          aria-label={t(`${nameOf(id)} usage`, `${nameOf(id)} 사용량`) + " " + detail} aria-haspopup="dialog" aria-expanded={open} onClick={toggle}>
          <AgentMark kind={{ id }} size={13} />
          {rows[0] && <><span class="quota-bar"><span style={{ width: rows[0].percent + "%", background: COLOR[id] }} /></span>{rows[0].percent}%</>}
        </button>
      );
    })}
    {open && <Panel host={host} />}
  </>;
}
