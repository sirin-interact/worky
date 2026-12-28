// How much of their limits the agents have used, where a host tells.

import { useEffect } from "preact/hooks";

import { agentOf, LAUNCHERS } from "../lib/agents.ts";
import { t } from "../lib/i18n.ts";
import { detected } from "../lib/launch.ts";
import { openSettings, showsUsage } from "../lib/preferences.ts";
import { now, onQuiet, supports, type Host } from "../lib/store.ts";
import { remaining } from "../lib/usage.ts";
import { HINT, providers, readings, refreshUsage } from "../lib/usageFeed.ts";
import { AgentMark } from "./Icons.tsx";

const COLOR = { claude: "var(--coral)", codex: "var(--muted)", gemini: "var(--sky)" };

export function Usage({ host }: { host?: Host }) {
  // Which agents are there decides whom to ask, so that comes first.
  const ready = !!host?.ready && !!host.home && (!!host.info || !supports(host, "host.info"));
  const codex = ready && detected(host, "codex");
  useEffect(() => {
    if (!ready || !host) return;
    const update = () => { if (!document.hidden) void refreshUsage(host); };
    const timer = window.setInterval(update, 60000);
    document.addEventListener("visibilitychange", update);
    // Claude tells it with each answer.
    const quiet = onQuiet((id, session) => { if (id === host.config.id && agentOf(session).id === "claude") update(); });
    update();
    return () => { quiet(); clearInterval(timer); document.removeEventListener("visibilitychange", update); };
  }, [host?.config.id, host?.clientId, ready, codex]);
  const limits = ready ? readings.value[host.config.id] : undefined;
  return <>{providers.map((id) => {
    const rows = (limits?.[id]?.rows ?? []).filter((row) => !row.resetsAt || row.resetsAt > now.value);
    if (!ready || !showsUsage(host.config.id, id) || !rows.length && (id === "gemini" || !detected(host, id))) return null;
    const name = LAUNCHERS.find((l) => l.id === id)!.label;
    const detail = rows.map((r) => `${r.percent}% · ${remaining(r, now.value)}`).join("\n") || limits?.[id]?.error || HINT[id]?.() || "";
    return (
      <button key={id} type="button" class={"quota " + id} title={[name, detail].filter(Boolean).join("\n")} aria-label={t(`${name} usage`, `${name} 사용량`) + " " + detail}
        onClick={() => openSettings("agents", { hostId: host.config.id, provider: id })}>
        <AgentMark kind={{ id }} size={13} />
        {rows[0] ? <><span class="quota-bar"><span style={{ width: rows[0].percent + "%", background: COLOR[id] }} /></span>{rows[0].percent}%</> : "—"}
      </button>
    );
  })}</>;
}
