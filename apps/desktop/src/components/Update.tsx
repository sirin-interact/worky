// What there is to press while a newer release of the app is out.

import { useState } from "preact/hooks";

import { t } from "../lib/i18n.ts";
import { report } from "../lib/store.ts";
import { arriving, newerDaemon, release, renewDaemon, update } from "../lib/updates.ts";
import { Icon } from "./Icons.tsx";

export function UpdateButton({ look }: { look: string }) {
  const found = release.value;
  if (!found) return null;
  return <button type="button" class={look + " num"} disabled={arriving.value !== null} onClick={() => void update()}>
    {arriving.value !== null ? arriving.value + "%" : found.ready ? t("Restart", "다시 시작") : found.installed ? t("Update", "업데이트") : t("Download", "받기")}
  </button>;
}

/** The same for the daemon here, while it is older than the one the app came with. */
export function DaemonButton() {
  const [busy, setBusy] = useState(false);
  if (!newerDaemon.value) return null;
  return <button type="button" class="btn line s" disabled={busy} title={t("Restarts workyd", "workyd를 다시 시작합니다")} onClick={async () => {
    setBusy(true);
    await renewDaemon(true).catch(report);
    setBusy(false);
  }}>{t("Update", "업데이트")}</button>;
}

/** Stands over the foot of the sidebar. */
export function UpdateRow() {
  return release.value && <div class="lost fresh">
    <span class="slot"><Icon name="arrow-down-to-line" size={15} color="var(--muted)" /></span>
    <span class="cut grow num">Worky {release.value.version}</span>
    <UpdateButton look="link" />
  </div>;
}
