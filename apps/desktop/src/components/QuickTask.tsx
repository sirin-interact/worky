import { useEffect, useRef, useState } from "preact/hooks";

import { LAUNCHERS } from "../lib/agents.ts";
import { t } from "../lib/i18n.ts";
import { describeStart, fresh, shortName, starts, takesRequest } from "../lib/launch.ts";
import { allWorkspaces, parallelEdits, type Workspace } from "../lib/store.ts";
import { draftsOf, useDraft } from "../lib/unsent.ts";
import { Chip } from "./Form.tsx";
import { AgentMark, Icon } from "./Icons.tsx";
import { launch, StartOptions, useStart } from "./Options.tsx";
import { openPopover, popover } from "./Popover.tsx";

/** What was begun for each task. A look at a file must not cost it. */
const prompts = draftsOf((key) => allWorkspaces.peek().some((ws) => ws.key === key));

/** The line of a task in which nothing runs: what to do, and who does it.
 * Without a word in it, the agent just opens. */
export function QuickTask({ ws }: { ws: Workspace }) {
  const [prompt, write] = useDraft(prompts, ws.key);
  const [busy, setBusy] = useState(false);
  const sending = useRef(false);
  const field = useRef<HTMLTextAreaElement>(null);
  const { host, key } = ws;
  const picked = useStart(host, starts.peek()[key]);
  // What the window of a new task picked for this one.
  useEffect(() => { if (starts.value[key]) picked.value = starts.value[key]; }, [starts.value[key]]);
  useEffect(() => {
    if (fresh.value !== key) return;
    fresh.value = "";
    requestAnimationFrame(() => field.current?.focus());
  }, [fresh.value]);
  const start = picked.value;
  const kind = LAUNCHERS.find((l) => l.id === start.agent)!;
  const text = prompt.trim();
  const accepts = takesRequest(host, start);
  // A plan has no account of its own, so one that was picked keeps it in one session.
  const parallel = accepts && !start.account ? parallelEdits(host, text) : undefined;
  const disabled = !host.ready || busy;
  const submit = async () => {
    if (disabled || sending.current || text && !accepts) return;
    sending.current = true;
    setBusy(true);
    // On its way, it is not there to be sent again by whoever looks in meanwhile.
    prompts.delete(key);
    try {
      if (!await launch(ws, start, text)) write(prompt);
      else {
        write("");
        const { [key]: _, ...rest } = starts.peek();
        starts.value = rest;
      }
    } finally {
      sending.current = false;
      setBusy(false);
    }
  };
  const label = text ? t("Send", "보내기") : t(`Open ${shortName(kind.label)}`, `${shortName(kind.label)} 열기`);
  return (
    <form class="quick-task" onSubmit={(e) => { e.preventDefault(); void submit(); }}>
      <label class="say"><span aria-hidden="true">&gt;</span>
        <textarea ref={field} class="mono scroll" aria-label={t("Request", "작업 요청")} value={prompt} rows={1} disabled={disabled} spellcheck={false}
          onInput={(e) => write(e.currentTarget.value)}
          onKeyDown={(e) => {
            if (e.key !== "Enter" || e.isComposing || e.keyCode === 229 || e.shiftKey) return;
            e.preventDefault();
            if (!e.repeat) void submit();
          }} />
        <button type="submit" class="ib s" aria-label={label} title={label} disabled={disabled || !!text && !accepts}><Icon name="arrow-up" size={16} /></button>
      </label>
      <div class="say-foot">
        <span class="cut grow" role="status">{text && !accepts ? <span class="warned">{t("This one can't be started with a request", "요청을 보낼 수 없는 에이전트입니다")}</span>
          : parallel && <ParallelHint count={parallel.length} />}</span>
        <Chip label={t("Agent", "에이전트")} text={describeStart(host, start)} icon={<AgentMark kind={kind.kind} size={14} />} disabled={disabled} open={popover.value?.kind === "line"}
          onClick={(e) => openPopover(e.currentTarget, t("Agent", "에이전트"), () => <StartOptions host={host} projectId={ws.projectId} start={picked} />, { above: true, kind: "line" })} />
      </div>
    </form>
  );
}

function ParallelHint({ count }: { count: number }) {
  return <span title={t("Each is committed and checked on its own branch. With uncommitted changes they stay in one session.",
    "각각 별도 브랜치에서 커밋하고 검증합니다. 커밋하지 않은 변경이 있으면 한 세션에서 진행합니다.")}>
    {t(`${count} edits on separate branches`, `작업 ${count}개를 별도 브랜치에서 진행`)}</span>;
}
