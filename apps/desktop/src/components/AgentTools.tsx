// The two buttons of the agent view, at the end of the tabs.

import type { Session } from "@worky/protocol";

import { isReadable, isUnfolded, showsView, showTerminal, unfoldAll } from "../lib/agentView.ts";
import { t } from "../lib/i18n.ts";
import type { Host } from "../lib/store.ts";
import { Icon } from "./Icons.tsx";

export function AgentTools({ host, session }: { host: Host; session?: Session }) {
  if (!session || !isReadable(host, session)) return null;
  const view = showsView(host, session);
  const all = isUnfolded(session.id);
  return <>
    {view && <button type="button" class="ib" aria-pressed={all} title={t("Open everything (Ctrl+O)", "전부 펼치기 (Ctrl+O)")} aria-label={t("Open everything", "전부 펼치기")} onClick={() => unfoldAll(session.id)}><Icon name="list-tree" /></button>}
    <button type="button" class="ib" aria-pressed={!view} title={t("Show the terminal", "터미널로 보기")} aria-label={t("Show the terminal", "터미널로 보기")} onClick={() => showTerminal(host, session, view)}><Icon name="square-terminal" /></button>
  </>;
}
