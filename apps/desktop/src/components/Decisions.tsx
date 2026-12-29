import { computed } from "@preact/signals";
import type { Run, RunTask } from "@worky/protocol";
import { useRef, useState } from "preact/hooks";

import { labelOf } from "../lib/agents.ts";
import { t } from "../lib/i18n.ts";
import { activeRuns, needsAnswer, runChanged } from "../lib/runs.ts";
import { allWorkspaces, clientOf, dialog, hosts, projects, sessions, say, type Host } from "../lib/store.ts";
import { messageFor } from "../lib/validation.ts";
import { Frame, hostName } from "./Form.tsx";
import { RunCard } from "./RunCard.tsx";
import { Icon } from "./Icons.tsx";

interface Item {
  host: Host;
  title: string;
  id: string;
  message: string;
  working: boolean;
  sessionId?: string;
  managed?: { run: Run; task: RunTask };
}

const items = computed(() => {
  const list: Item[] = [];
  for (const host of hosts.value) {
    if (!host.ready) continue;
    const id = host.config.id;
    for (const s of sessions.value[id] ?? []) {
      if (!s.question || s.status !== "running") continue;
      const ws = allWorkspaces.value.find((w) => w.hostId === id && w.path === s.worktree);
      list.push({
        host, title: [ws?.project.name, ws?.branch, labelOf(s)].filter(Boolean).join(" · "), id: s.question.id, message: s.question.message,
        working: !s.question.waiting, sessionId: s.id,
      });
    }
    for (const run of activeRuns.value[id] ?? []) {
      const project = projects.value[id]?.find((p) => p.id === run.projectId);
      for (const task of run.tasks) {
        const d = task.attempt?.decision;
        if (!d || (!needsAnswer(task) && task.status !== "resume_ready")) continue;
        list.push({
          host, title: [project?.name, run.scoped ? undefined : run.title, task.paths?.length === 1 ? task.paths[0] : task.name].filter(Boolean).join(" · "),
          id: d.id, message: d.question, working: task.status === "running", managed: { run, task },
        });
      }
    }
  }
  return list;
});

const plans = computed(() => hosts.value.flatMap((host) =>
  host.ready ? (activeRuns.value[host.config.id] ?? []).filter((r) => r.scoped).map((run) => ({ host, run })) : []));

export function DecisionButton() {
  const n = items.value.filter((i) => i.managed?.task.status !== "resume_ready").length;
  if (!items.value.length && !plans.value.length) return null;
  return <button type="button" class={n ? "questions" : "questions progress"} onClick={() => (dialog.value = { kind: "decisions" })}>
    <Icon name="info" size={16} /><span class="cut grow">{n ? t("Your decisions", "답변할 질문") : items.value.length ? t("Resuming", "재개 대기") : t("Parallel tasks", "병렬 작업")}</span>
    <span class="num">{n || items.value.length || plans.value.length}</span>
  </button>;
}

function Decision({ item }: { item: Item }) {
  const { id, managed, host, sessionId } = item;
  const [choice, setChoice] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const pending = useRef(false);
  const sent = useRef<{ value: string; commandId: string } | undefined>(undefined);
  const task = managed?.task;
  const attempt = task?.attempt;
  const artifact = attempt?.decision?.artifactId;
  const manual = attempt?.decision?.manual;
  const queued = task?.status === "resume_ready";
  const answer = async (value: string) => {
    if (!value.trim() || pending.current || queued) return;
    pending.current = true;
    setBusy(true);
    setError("");
    try {
      const client = clientOf(host.config.id);
      if (!client.hello || client.hello.clientId !== host.clientId) throw new Error(t("Reconnect first.", "먼저 다시 연결하세요."));
      if (sessionId) {
        await client.request("session.answer", { sessionId, decisionId: id, choice: value });
      } else if (managed && attempt && client.hello.storeId) {
        if (sent.current?.value !== value) sent.current = { value, commandId: crypto.randomUUID() };
        const receipt = await client.request("decision.resolve", {
          storeId: client.hello.storeId, commandId: sent.current.commandId, decisionId: id,
          runId: managed.run.id, taskId: managed.task.id, attemptId: attempt.id, generation: attempt.generation,
          artifactId: artifact, choice: value,
        });
        runChanged(host.config.id, receipt);
      } else throw new Error(t("This question has expired.", "만료된 질문입니다."));
      say(t("Decision saved", "답변을 저장했습니다"));
    } catch (err) {
      pending.current = false;
      setError(messageFor(err));
      setBusy(false);
    }
  };
  return (
    <article class="decision">
      <div class="decision-meta"><span class="cut grow" title={item.title}>{hostName(host)} · {item.title}</span>
        <span class={item.working ? "working" : ""}>{queued ? t("Resuming", "재개 대기") : artifact ? t("Verified", "검증 통과")
          : item.working ? t("Still working", "작업 계속 중") : t("Waiting", "답변 대기")}</span></div>
      <h2>{artifact ? t("Approve this verified commit?", "검증을 통과한 이 커밋을 승인할까요?") : item.message}</h2>
      {manual && <p>{t("This answer is recorded only. Enter it separately in the worker terminal if needed.",
        "답변은 기록에만 남습니다. 터미널 입력이 필요하면 해당 작업에 직접 입력하세요.")}</p>}
      {queued ? <p role="status">{t("Answer saved. This task resumes when a slot opens.", "답변을 저장했습니다. 실행 자리가 나면 이어서 진행합니다.")}</p>
        : artifact ? <>
          <code class="mono">{artifact}</code>
          {!!attempt?.summary && <p>{attempt.summary}</p>}
          <details><summary>{t("Changes and verification", "변경 파일과 검증 결과")}</summary>
            <pre class="mono">{[...(attempt?.changes ?? []), attempt?.moreChanges ? "…" : "", task?.verify.join(" "), attempt?.verifyLog].filter(Boolean).join("\n")}</pre>
          </details>
          <div class="decision-actions">
            <button class="btn line s" type="button" disabled={busy} onClick={() => void answer("reject")}>{t("Reject", "반려")}</button>
            <button class="btn main s" type="button" disabled={busy} onClick={() => void answer("approve")}>{t("Approve commit", "커밋 승인")}</button>
          </div>
        </> : <div class="decision-actions">
          <textarea rows={2} class="box" aria-label={t("Answer", "답변")} disabled={busy} placeholder={t("Your answer", "답변을 입력하세요")}
            value={choice} onInput={(e) => setChoice(e.currentTarget.value)}
            onKeyDown={(e) => {
              if (e.isComposing || e.keyCode === 229 || e.key !== "Enter" || e.shiftKey) return;
              e.preventDefault();
              if (!e.repeat) void answer(choice);
            }} />
          <button class="btn main s" type="button" disabled={busy || !choice.trim()} onClick={() => void answer(choice)}>{manual ? t("Save", "기록") : t("Send", "보내기")}</button>
        </div>}
      {error && <p role="alert">{error}</p>}
    </article>
  );
}

export function Decisions() {
  return <Frame title={items.value.length ? t("Your decisions", "답변할 질문") : t("Parallel tasks", "병렬 작업")} size="task">
    {items.value.map((item) => <Decision key={item.host.clientId + item.id} item={item} />)}
    {plans.value.map(({ host, run }) => <RunCard key={host.clientId + run.id} host={host} run={run} />)}
    {!items.value.length && !plans.value.length && <p role="status">{t("All caught up.", "남은 요청이 없습니다.")}</p>}
  </Frame>;
}
