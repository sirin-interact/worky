// How much of their limits the agents have used, where a host tells.

import { useEffect } from "preact/hooks";

import { LAUNCHERS } from "../lib/agents.ts";
import { t } from "../lib/i18n.ts";
import { openSettings } from "../lib/preferences.ts";
import { now, type Host } from "../lib/store.ts";
import { remaining } from "../lib/usage.ts";
import { providers, readings, refreshUsage } from "../lib/usageFeed.ts";
import { AgentMark } from "./Icons.tsx";

const COLOR = { claude: "var(--coral)", codex: "var(--muted)", gemini: "var(--sky)" };

export function Usage({ host }: { host?: Host }) {
  const ready = !!host?.ready && !!host.home;
  useEffect(() => {
    if (!ready || !host) return;
    const update = () => { if (!document.hidden) void refreshUsage(host); };
    const timer = window.setInterval(update, 60000);
    document.addEventListener("visibilitychange", update);
    update();
    return () => { clearInterval(timer); document.removeEventListener("visibilitychange", update); };
  }, [host?.config.id, host?.clientId, ready]);
  const limits = ready ? readings.value[host.config.id] : undefined;
  return <>{providers.map((id) => {
    const rows = (limits?.[id]?.rows ?? []).filter((row) => !row.resetsAt || row.resetsAt > now.value);
    if (!rows.length) return null;
    const name = LAUNCHERS.find((l) => l.id === id)!.label;
    const detail = rows.map((r) => `${r.percent}% · ${remaining(r, now.value)}`).join("\n");
    return (
      <button key={id} type="button" class={"quota " + id} title={name + "\n" + detail} aria-label={t(`${name} usage`, `${name} 사용량`) + " " + detail}
        onClick={() => openSettings("agents", { hostId: host!.config.id, provider: id })}>
        <AgentMark kind={{ id }} size={13} />
        <span class="quota-bar"><span style={{ width: rows[0]!.percent + "%", background: COLOR[id] }} /></span>
        {rows[0]!.percent}%
      </button>
    );
  })}</>;
}
