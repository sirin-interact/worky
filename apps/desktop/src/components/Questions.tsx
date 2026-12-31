// Questions for the user. The list of tasks says how many there are, and each is
// answered at the bottom of the task it comes from. Beside them, the parallel
// runs that go on.

import type { Run, RunTask } from "@worky/protocol";
import { useEffect, useRef, useState } from "preact/hooks";

import { t } from "../lib/i18n.ts";
import { actOn, addsWith, answer, asked, extension, finished, questions, runs, stepName, stepOf, type Question } from "../lib/questions.ts";
import { allWorkspaces, ask, dialog, hosts, select, showTab, type Host, type Workspace } from "../lib/store.ts";
import { activeRuns } from "../lib/runs.ts";
import { draftsOf, useDraft, useUnsent } from "../lib/unsent.ts";
import { classes } from "../lib/util.ts";
import { messageFor } from "../lib/validation.ts";
import { close, Frame, hostName, Line } from "./Form.tsx";
import { Icon, StateMark, type IconName } from "./Icons.tsx";
import { openMenu, type MenuItem } from "./Menu.tsx";
import { closePopover, openPopover, popover } from "./Popover.tsx";

/* ---- In the list of tasks ---- */

/** Goes to where a question is asked. One of no task here is answered in the list. */
function goTo(question: Question): void {
  const { ws, sessionId, step } = question;
  if (!ws) return;
  closePopover(false);
  select(ws);
  const session = sessionId ?? step?.task.attempt?.sessionId;
  if (session && ws.sessions.some((s) => s.id === session)) showTab(ws, "s:" + session);
  asked.value = question.id;
}

function QuestionList() {
  return <div class="asked-list">{questions.value.map((q, i) => q.ws
    ? <button key={q.host.clientId + q.id} type="button" class="row" data-first={!i || undefined} title={q.message} onClick={() => goTo(q)}>
      <StateMark status="wait" size={11} /><span class="cut">{q.message}</span><small class="cut">{[!q.host.config.local && hostName(q.host), q.from, q.working && t("Still working", "작업 계속 중")].filter(Boolean).join(" · ")}</small></button>
    : <Answer key={q.host.clientId + q.id} question={q} />)}
    {!questions.value.length && <p class="note" role="status">{t("All caught up.", "남은 질문이 없습니다.")}</p>}</div>;
}

const under = { gap: 2, kind: "asked" };
export function QuestionRows() {
  const n = questions.value.length;
  const going = runs.value.length;
  return <>
    {!!n && <button type="button" class="questions" aria-haspopup={n > 1 ? "dialog" : undefined} aria-expanded={popover.value?.kind === "asked"}
      onClick={(e) => { const [only] = questions.peek(); if (n === 1 && only?.ws) goTo(only); else openPopover(e.currentTarget, t("Your decisions", "답변할 질문"), () => <QuestionList />, under); }}>
      <Icon name="info" size={16} /><span class="cut grow">{t("Your decisions", "답변할 질문")}</span><span class="num">{n}</span></button>}
    {!!going && <button type="button" class="questions progress" aria-haspopup="dialog" onClick={(e) => openPopover(e.currentTarget, t("Parallel tasks", "병렬 작업"), () => <Runs />, { gap: 2, kind: "runs" })}>
      <Icon name="columns-2" size={16} /><span class="cut grow">{t("Parallel tasks", "병렬 작업")}</span><span class="num">{going}</span></button>}
  </>;
}

/* ---- At the bottom of a task ---- */

/** What was begun as an answer, by the question. */
const answers = draftsOf((id) => questions.peek().some((question) => question.id === id));

/** One question, and the place for its answer. */
function Answer({ question }: { question: Question }) {
  const [text, setText] = useDraft(answers, question.id);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const field = useRef<HTMLTextAreaElement>(null);
  const attempt = question.step?.task.attempt;
  const artifact = attempt?.decision?.artifactId;
  const manual = attempt?.decision?.manual;
  const wanted = asked.value === question.id;
  useEffect(() => {
    if (!wanted) return;
    // The terminal of the task takes the focus once it is there, which can be a moment later.
    const timers = [50, 200, 500].map((ms, i, all) => window.setTimeout(() => {
      const now = document.activeElement;
      if (!now || now === document.body || now.closest(".xterm, .side")) field.current?.focus();
      if (i === all.length - 1 && asked.peek() === question.id) asked.value = "";
    }, ms));
    return () => timers.forEach(clearTimeout);
  }, [wanted]);
  const submit = async (value: string) => {
    if (!value.trim() || busy) return;
    setBusy(true);
    setError("");
    // It goes away once the answer is known, and stays when that failed.
    try { await answer(question, value); setText(""); } catch (e) { setError(messageFor(e)); }
    setBusy(false);
  };
  return <section class="asked" aria-label={t("Question", "질문")}>
    <h2><StateMark status="wait" size={11} /><span>{question.message}</span>{question.working && <small>{t("Still working", "작업 계속 중")}</small>}</h2>
    {artifact ? <>
      <p><code class="mono">{artifact}</code></p>
      {attempt.summary && <p>{attempt.summary}</p>}
      <details><summary>{t("Changes and verification", "변경 파일과 검증 결과")}</summary>
        <pre class="mono scroll">{[...(attempt.changes ?? []), attempt.moreChanges ? "…" : "", question.step!.task.verify.join(" "), attempt.verifyLog].filter(Boolean).join("\n")}</pre></details>
      <div class="acts"><button type="button" class="btn line s" disabled={busy} onClick={() => void submit("reject")}>{t("Reject", "반려")}</button>
        <button type="button" class="btn main s" disabled={busy} onClick={() => void submit("approve")}>{t("Approve commit", "커밋 승인")}</button></div>
    </> : <label class="say"><span aria-hidden="true">&gt;</span>
      <textarea ref={field} class="mono scroll" rows={1} aria-label={t("Answer", "답변")} value={text} disabled={busy} spellcheck={false} onInput={(e) => setText(e.currentTarget.value)}
        onKeyDown={(e) => {
          if (e.key !== "Enter" || e.isComposing || e.keyCode === 229 || e.shiftKey) return;
          e.preventDefault();
          if (!e.repeat) void submit(text);
        }} />
      <button type="button" class="ib s" disabled={busy || !text.trim()} aria-label={manual ? t("Save", "기록") : t("Send", "보내기")} title={manual ? t("Save", "기록") : t("Send", "보내기")} onClick={() => void submit(text)}><Icon name="arrow-up" size={16} /></button></label>}
    {manual && <p class="aside">{t("This is only recorded. The worker's terminal doesn't get it.", "기록만 남습니다. 작업의 터미널에는 전달되지 않습니다.")}</p>}
    {error && <p class="wrong" role="alert">{error}</p>}
  </section>;
}

/** What is asked in a task, and how its step of a run is doing. */
export function Asked({ ws }: { ws: Workspace }) {
  const own = questions.value.filter((q) => q.ws?.key === ws.key);
  const step = stepOf(ws);
  return <>
    {step && !own.length && <div class="strip in-sheet step" role="status"><Phase run={step.run} task={step.task} />
      <span class="grow"><span class="cut">{stepName(step.task)}</span>{(step.task.reason || step.task.attempt?.summary) && <span class="aside">{step.task.reason || step.task.attempt?.summary}</span>}</span>
      {step.task.status === "failed" && <button type="button" class="btn s" onClick={() => void actOn(step, "task.retry")}>{t("Retry", "재시도")}</button>}
      <button type="button" class="ib" aria-label={t("Parallel tasks", "병렬 작업")} title={t("Parallel tasks", "병렬 작업")} aria-haspopup="menu" onClick={(e) => openMenu(e.currentTarget, runMenu(step.host, step.run, step.task))}><Icon name="ellipsis" /></button></div>}
    {own.map((q) => <Answer key={q.host.clientId + q.id} question={q} />)}
  </>;
}

/** Whether a task has something to say at its bottom, in place of an empty line. */
export const isAsked = (ws: Workspace): boolean => !!stepOf(ws) || questions.value.some((q) => q.ws?.key === ws.key);

/* ---- Parallel runs ---- */

function phase({ status, command }: RunTask, { limited }: Run): string {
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
const Phase = ({ run, task }: { run: Run; task: RunTask }) => <span class={classes("phase", task.status)}>{phase(task, run)}</span>;

/** What can be done with a run, and with one step of it. */
export function runMenu(host: Host, run: Run, task?: RunTask): (MenuItem | null)[] {
  const icon = (name: IconName) => <Icon name={name} size={15} />;
  const stop = async () => {
    if (await ask(t("Stop these tasks?", "병렬 작업을 중단할까요?"), t("Stop", "중단"), t("What they have done so far stays.", "지금까지 만든 파일과 기록은 남습니다."))) await actOn({ host, run }, "run.cancel");
  };
  const failed = task ? [task].filter((task) => task.status === "failed") : run.tasks.filter((task) => task.status === "failed" && task.attempt);
  return [
    ...failed.map((task) => ({ label: t("Retry", "재시도"), hint: stepName(task), icon: icon("rotate-cw"), onPick: () => void actOn({ host, run, task }, "task.retry") })),
    ...(addsWith(host, run) ? [{ label: t("Add an edit…", "작업 추가…"), icon: icon("plus"), onPick: () => { dialog.value = { kind: "run-add" as const, hostId: host.config.id, runId: run.id }; } }] : []),
    ...(run.status === "draft" ? [{ label: t("Start", "시작"), icon: icon("arrow-right"), onPick: () => void actOn({ host, run }, "run.start") }] : []),
    finished(run) ? { label: t("Release worktrees", "작업 폴더 예약 해제"), icon: icon("check"), onPick: () => void actOn({ host, run }, "run.release") }
      : { label: t("Stop parallel tasks", "병렬 작업 중단"), icon: icon("circle-stop"), onPick: () => void stop() },
  ];
}

function RunView({ host, run }: { host: Host; run: Run }) {
  const time = Math.max(0, Date.parse(run.updatedAt) - Date.parse(run.createdAt));
  const updates = run.updates ?? [];
  const nameOf = (id: string) => { const task = run.tasks.find((task) => task.id === id); return task ? stepName(task) : id; };
  return <article class="run">
    <header><span class="cut grow" title={run.title}>{!host.config.local && hostName(host) + " · "}{run.title}</span>
      <span class="aside num">{run.passed}/{run.total}{finished(run) && " · " + (time / 1000).toFixed(1) + "s"}</span>
      <button type="button" class="ib s" aria-label={t(`Menu of ${run.title}`, `${run.title} 메뉴`)} aria-haspopup="menu" onClick={(e) => openMenu(e.currentTarget, runMenu(host, run))}><Icon name="ellipsis" size={15} /></button></header>
    {run.tasks.map((task) => {
      const a = task.attempt;
      const ws = a?.worktree ? allWorkspaces.value.find((w) => w.hostId === host.config.id && w.path === a.worktree) : undefined;
      const line = <><span class="cut grow" title={task.paths?.join(", ")}>{stepName(task)}</span><Phase run={run} task={task} /></>;
      return <div class="work-step" key={task.id}>
        {ws ? <button type="button" class="row" title={t("Open task", "작업 열기")} onClick={() => { closePopover(false); select(ws); }}>{line}</button> : <div class="row still">{line}</div>}
        {task.reason && <p role="alert">{task.reason}</p>}
        {a?.summary && <p>{a.summary}</p>}
        {a && (a.verifyLog || a.outputSHA || task.mode === "merge") && <details open={task.mode === "merge" && task.status === "passed"}>
          <summary>{task.mode === "merge" ? t("Integration branch", "통합 브랜치") : t("Details", "상세 정보")}</summary>
          {a.branch && <p><code class="mono">{a.branch}</code></p>}
          {a.outputSHA && <p><code class="mono">{a.outputSHA}</code></p>}
          <pre class="mono scroll">{[task.verify.join(" "), a.verifyLog].filter(Boolean).join("\n")}</pre>
        </details>}
      </div>;
    })}
    {!!updates.length && <details class="worker-updates">
      <summary>{t("Worker updates", "워커 간 공유")} · {updates.length}</summary>
      {updates.map((u) => <p key={u.seq}><span class="who">{nameOf(u.from)} → {nameOf(u.to)}</span>{" · "}{({
        sent: t("Sent", "전달됨"), fetched: t("Fetched", "조회됨"), applied: t("Reported applied", "반영 보고"),
        skipped: t("Reported skipped", "제외 보고"), expired: t("Expired without a report", "보고 없이 만료"),
      })[u.state]}<br />{u.message}</p>)}
    </details>}
  </article>;
}

function Runs() {
  return <div class="runs">{runs.value.map(({ host, run }) => <RunView key={host.clientId + run.id} host={host} run={run} />)}
    {!runs.value.length && <p class="note" role="status">{t("Nothing runs in parallel.", "병렬 작업이 없습니다.")}</p>}</div>;
}

/** One more edit for a run that goes on: another file, from the same commit and with the same agent. */
export function AddEdit({ hostId, runId }: { hostId: string; runId: string }) {
  const [text, setText] = useState("");
  useUnsent(text);
  const [busy, setBusy] = useState(false);
  const host = hosts.value.find((h) => h.config.id === hostId);
  const run = activeRuns.value[hostId]?.find((run) => run.id === runId);
  const edit = host && run && text.trim() ? extension(host, run, text) : undefined;
  const add = async () => {
    if (!host || !run || !edit) return;
    setBusy(true);
    if (await actOn({ host, run }, "run.extend", edit)) close();
    else setBusy(false);
  };
  const over = !host || !run || !addsWith(host, run);
  return <Frame title={t("Add an edit", "작업 추가")} header={false} width={500} line busy={busy}>
    <Line label={t("Additional edit", "추가 작업")} value={text} change={setText} busy={busy} placeholder={t("docs/faq.md: Add an example", "docs/faq.md: 예제 추가")} icon={<Icon name="plus" size={15} color="var(--dim)" />}
      items={over ? [{ key: "over", tone: "problem", icon: <Icon name="triangle-alert" size={15} />, text: t("Nothing can be added to it any more", "더 추가할 수 없는 작업입니다") }]
        : !text.trim() ? [] : edit ? [{ key: "add", icon: <Icon name="plus" size={15} color="var(--mint)" />, text: <b>{t("Add", "추가")}</b>, where: edit.tasks[0]!.paths![0], onPick: () => void add() }]
        : [{ key: "wrong", tone: "problem", icon: <Icon name="triangle-alert" size={15} />, text: t("Check the file, edit instructions and launcher settings.", "파일 경로, 수정 지시와 실행 설정을 확인하세요.") }]} />
  </Frame>;
}
