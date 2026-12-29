import { useRef, useState } from "preact/hooks";

import { LAUNCHERS } from "../lib/agents.ts";
import { t } from "../lib/i18n.ts";
import { startsWith } from "../lib/launch.ts";
import { agentCommand, optionsFor, overrides, prefs, setPref } from "../lib/preferences.ts";
import { canRequest } from "../lib/requests.ts";
import { parallelEdits, startLauncher, type Workspace } from "../lib/store.ts";
import { AgentMark, Icon } from "./Icons.tsx";
import { openMenu } from "./Menu.tsx";

/** An existing worktree needs neither a new branch nor a separate plan. */
export function QuickTask({ ws }: { ws: Workspace }) {
  const [prompt, write] = useState("");
  const [busy, setBusy] = useState(false);
  const sending = useRef(false);
  const available = LAUNCHERS.filter(({ id }) => canRequest(ws.host, id,
    agentCommand(ws.host, id, optionsFor(ws.host, id)), !!overrides(ws.hostId)[id]));
  const agent = available.find((a) => a.id === prefs.value.launcher) ?? available[0];
  if (!agent) return null;
  const parallel = parallelEdits(ws.host, prompt);
  const disabled = !ws.host.ready || busy;
  const submit = async () => {
    if (disabled || sending.current || !prompt.trim()) return;
    sending.current = true;
    setBusy(true);
    try {
      if (await startLauncher(ws, agent.id, "main", undefined, prompt.trim())) write("");
    } finally {
      sending.current = false;
      setBusy(false);
    }
  };
  return (
    <form class="quick-task" onSubmit={(e) => { e.preventDefault(); void submit(); }}>
      <textarea aria-label={t("Request", "작업 요청")} value={prompt} rows={3} disabled={disabled}
        placeholder={t("What should change in this task?", "이 작업에서 무엇을 바꿀까요?")}
        onInput={(e) => write(e.currentTarget.value)}
        onKeyDown={(e) => {
          if (e.key !== "Enter" || e.isComposing || e.keyCode === 229 || e.shiftKey) return;
          e.preventDefault();
          if (!e.repeat) void submit();
        }} />
      {parallel && <ParallelHint count={parallel.length} />}
      <div>
        <button type="button" class="btn quiet s" aria-haspopup="menu" disabled={disabled} onClick={(e) => openMenu(e.currentTarget,
          available.map((a) => ({ label: a.label, hint: startsWith(ws.host, a.id), checked: a === agent, onPick: () => setPref("launcher", a.id) })))}>
          <AgentMark kind={agent.kind} size={15} />{agent.label}<Icon name="chevrons-up-down" size={13} /></button>
        <span class="cut grow">{startsWith(ws.host, agent.id)}</span>
        <button type="submit" class="btn main s" disabled={disabled || !prompt.trim()}>{t("Start", "바로 실행")}<Icon name="arrow-right" size={14} /></button>
      </div>
    </form>
  );
}

export function ParallelHint({ count }: { count: number }) {
  return <small title={t("Each is committed and checked on its own branch. With uncommitted changes they stay in one session.",
    "각각 별도 브랜치에서 커밋하고 검증합니다. 커밋하지 않은 변경이 있으면 한 세션에서 진행합니다.")}>
    {t(`${count} edits on separate branches`, `작업 ${count}개를 별도 브랜치에서 진행`)}</small>;
}
