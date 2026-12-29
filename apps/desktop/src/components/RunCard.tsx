import type { Run, RunTask } from "@worky/protocol";
import { useRef, useState } from "preact/hooks";

import { t } from "../lib/i18n.ts";
import { additionalEdit } from "../lib/planning.ts";
import { agentCommand, optionsFor, overrides } from "../lib/preferences.ts";
import { canRequest } from "../lib/requests.ts";
import { runChanged } from "../lib/runs.ts";
import { allWorkspaces, clientOf, dialog, select, supports, type Host } from "../lib/store.ts";
import { messageFor } from "../lib/validation.ts";
import { hostName } from "./Form.tsx";

function phase({ status, command }: RunTask, limited: Run["limited"]) {
  if (status === "ready" && limited?.some((agent) => agent === command?.[0])) return t("Held by the usage limit", "사용량 한도로 보류");
  switch (status) {
    case "passed": return t("Passed", "검증 통과");
    case "blocked": case "blocked_failed": return t("Waiting for earlier work", "선행 작업 대기");
    case "ready": case "verify_ready": case "resume_ready": return t("Queued", "순서 대기");
    case "running": return t("Working", "작업 중");
    case "verifying": return t("Checking", "검증 중");
    case "waiting_input": return t("Needs input", "답변 대기");
    case "awaiting_approval": return t("Needs approval", "승인 대기");
    case "failed": return t("Failed", "실패");
    case "conflict": return t("Merge conflict", "병합 충돌");
    case "unknown": return t("Check process", "프로세스 확인 필요");
    case "cancelled": case "stopping": return t("Cancelled", "취소");
    default: return t("Preparing", "준비 중");
  }
}

export function RunCard({ host, run }: { host: Host; run: Run }) {
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [confirm, setConfirm] = useState(false);
  const [line, setLine] = useState("");
  const pending = useRef(false);
  const agent = run.tasks[0]?.command?.[0];
  const available = agent && run.scoped && ["running", "attention"].includes(run.status) &&
    supports(host, "run.extend") && host.taskAgents?.includes(agent) &&
    run.tasks.filter((t) => t.mode === "auto").length < 4 &&
    run.tasks.some((t) => t.id === "join" && t.mode === "merge" && !t.attempt && ["blocked", "ready"].includes(t.status));
  const command = available ? agentCommand(host, agent, optionsFor(host, agent)) : undefined;
  const add = agent && command && canRequest(host, agent, command, !!overrides(host.config.id)[agent])
    ? additionalEdit(run, command, line, supports(host, "worker.inbox")) : undefined;
  const perform = async (action: "run.extend" | "run.cancel" | "run.start" | "run.release" | "task.retry", task?: RunTask) => {
    if (pending.current || (action === "run.extend" && !add)) return;
    pending.current = true;
    setBusy(true);
    setError("");
    try {
      const client = clientOf(host.config.id);
      const hello = client.hello;
      if (!hello?.storeId || hello.clientId !== host.clientId) throw new Error(t("Device reconnected", "기기가 다시 연결되었습니다"));
      const base = { storeId: hello.storeId, commandId: crypto.randomUUID(), runId: run.id };
      const receipt = action === "run.extend"
        ? await client.request(action, { ...base, expectedSeq: run.seq, ...add! })
        : action === "task.retry"
        ? await client.request(action, { ...base, taskId: task!.id, generation: task!.attempt!.generation, attemptId: task!.attempt!.id })
        : await client.request(action, { ...base, expectedSeq: run.seq });
      if (action === "run.extend") setLine("");
      runChanged(host.config.id, receipt);
    } catch (err) {
      setError(messageFor(err));
    } finally {
      setConfirm(false);
      setBusy(false);
      pending.current = false;
    }
  };
  const finished = ["failed", "succeeded", "cancelled"].includes(run.status);
  const time = Math.max(0, Date.parse(run.updatedAt) - Date.parse(run.createdAt));
  return <article class="decision run-progress">
    <div class="decision-meta"><span class="grow cut">{hostName(host)} · {run.title}</span>
      <span class="num">{run.passed}/{run.total}{finished && " · " + (time / 1000).toFixed(1) + "s"}</span>
    </div>
    {run.tasks.map((task) => {
      const a = task.attempt;
      const name = task.mode === "merge" && task.name === "Integration"
        ? t("Integration", "통합")
        : task.name;
      const ws = a?.worktree && allWorkspaces.value.find((w) => w.hostId === host.config.id && w.path === a.worktree);
      return <div class="work-step" key={task.id}>
        <div><span class="grow cut" title={task.paths?.join(", ")}>{name}</span>
          {task.status === "failed" && a && <button type="button" class="btn line s" disabled={busy}
            onClick={() => void perform("task.retry", task)}>{t("Retry", "재시도")}</button>}
          <span class={task.status}>{phase(task, run.limited)}</span></div>
        {task.reason && <p role="alert">{task.reason}</p>}
        {a?.summary && <p>{a.summary}</p>}
        {a && <details open={task.mode === "merge" && task.status === "passed"}>
          <summary>{task.mode === "merge" ? t("Integration branch", "통합 브랜치") : t("Details", "상세 정보")}</summary>
          {a.branch && <p><code class="mono">{a.branch}</code></p>}
          {a.outputSHA && <p><code class="mono">{a.outputSHA}</code></p>}
          <pre class="mono">{[task.verify.join(" "), a.verifyLog].filter(Boolean).join("\n")}</pre>
          {ws && <button type="button" class="btn s" onClick={() => { dialog.value = null; select(ws); }}>{t("Open task", "작업 열기")}</button>}
        </details>}
      </div>;
    })}
    {!!run.updates?.length && <details class="add-edit worker-updates">
      <summary>{t("Worker updates", "워커 간 공유")} · {run.updates.length}</summary>
      {run.updates.map((u) => <p key={u.seq}>
        <strong>{run.tasks.find((task) => task.id === u.from)?.name ?? u.from} → {run.tasks.find((task) => task.id === u.to)?.name ?? u.to}</strong>
        {" · "}{({
          sent: t("Sent", "전달됨"), fetched: t("Fetched", "조회됨"),
          applied: t("Reported applied", "반영 보고"), skipped: t("Reported skipped", "제외 보고"),
          expired: t("Expired without a report", "보고 없이 만료"),
        })[u.state]}<br />
        {u.message}
      </p>)}
    </details>}
    {command && <details class="add-edit">
      <summary title={t("Another file, from the same base with the same agent", "같은 기준 커밋과 에이전트로 다른 파일 수정")}>{t("Add an independent edit", "독립 작업 추가")}</summary>
      <div class="decision-actions">
        <input class="box grow" aria-label={t("Additional edit", "추가 작업")} value={line} disabled={busy}
          placeholder={t("docs/faq.md: Add an example", "docs/faq.md: 예제 추가")}
          onInput={(e) => setLine(e.currentTarget.value)}
          onKeyDown={(e) => {
            if (e.key !== "Enter" || e.isComposing || e.keyCode === 229) return;
            e.preventDefault();
            if (!e.repeat && add) void perform("run.extend");
          }} />
        <button class="btn main s" type="button" disabled={!add || busy} onClick={() => void perform("run.extend")}>{t("Add", "추가")}</button>
      </div>
      {!!line && !add && <small>{t("Check the file, edit instructions and launcher settings.", "파일 경로, 수정 지시와 실행 설정을 확인하세요.")}</small>}
    </details>}
    {error && <p role="alert">{error}</p>}
    <div class="decision-actions">
      {run.status === "draft" && <button type="button" class="btn main s" disabled={busy} onClick={() => void perform("run.start")}>{t("Start", "시작")}</button>}
      {finished ? <button type="button" class="btn line s" disabled={busy} title={t("Keep the files and history", "파일과 기록은 남습니다")}
        onClick={() => void perform("run.release")}>{t("Release worktrees", "작업 폴더 예약 해제")}</button>
        : <button type="button" class="btn line s" disabled={busy} onClick={() => confirm ? void perform("run.cancel") : setConfirm(true)}>
          {confirm ? t("Stop these tasks?", "작업을 중단할까요?") : t("Stop", "중단")}</button>}
    </div>
  </article>;
}
