// What waits for the user's word, and the runs it can come from: a question of
// an agent in a task, or a decision for a worker of a parallel run.

import { computed, signal } from "@preact/signals";
import type { Run, RunTask } from "@worky/protocol";

import { labelOf } from "./agents.ts";
import { t } from "./i18n.ts";
import { additionalEdit } from "./planning.ts";
import { agentCommand, optionsFor, overrides } from "./preferences.ts";
import { canRequest } from "./requests.ts";
import { activeRuns, cancelRun, needsAnswer, runChanged } from "./runs.ts";
import { allWorkspaces, clientOf, hosts, projects, report, say, sessions, supports, type Host, type Workspace } from "./store.ts";

export interface Step {
  host: Host;
  run: Run;
  task: RunTask;
}

export interface Question {
  id: string;
  host: Host;
  /** What is asked. */
  message: string;
  /** Who asks. */
  from: string;
  /** Whether the one who asks goes on with something else until the answer is needed. */
  working: boolean;
  /** The task it is asked in, unless that is in no project here. */
  ws?: Workspace;
  sessionId?: string;
  step?: Step;
}

const at = (host: Host, path: string | undefined) => path ? allWorkspaces.value.find((w) => w.hostId === host.config.id && w.path === path) : undefined;
export const stepName = (task: RunTask) => task.mode === "merge" && task.name === "Integration" ? t("Integration", "통합") : task.name;

export const questions = computed<Question[]>(() => hosts.value.filter((host) => host.ready).flatMap((host) => {
  const id = host.config.id;
  const direct = (sessions.value[id] ?? []).filter((s) => s.question && s.status === "running").map((s): Question => {
    const ws = at(host, s.worktree ?? undefined);
    return { id: s.question!.id, host, message: s.question!.message, from: [ws?.title, ws?.title !== labelOf(s) && labelOf(s)].filter(Boolean).join(" · "), working: !s.question!.waiting, ws, sessionId: s.id };
  });
  const decisions = (activeRuns.value[id] ?? []).flatMap((run) => run.tasks.filter(needsAnswer).map((task): Question => {
    const { decision, worktree } = task.attempt!;
    const project = projects.value[id]?.find((p) => p.id === run.projectId);
    return {
      id: decision!.id, host, message: decision!.artifactId ? t("Approve this verified commit?", "검증을 통과한 이 커밋을 승인할까요?") : decision!.question,
      from: [project?.name, run.scoped ? undefined : run.title, stepName(task)].filter(Boolean).join(" · "), working: task.status === "running", ws: at(host, worktree), step: { host, run, task },
    };
  }));
  return [...direct, ...decisions];
}));

/** Runs to be shown while they go on, and after that until they are released. */
export const runs = computed(() => hosts.value.filter((host) => host.ready).flatMap((host) =>
  (activeRuns.value[host.config.id] ?? []).filter((run) => run.scoped || run.tasks.some((task) => task.status === "resume_ready")).map((run) => ({ host, run }))));

/** The step of a run that works in a task. */
export function stepOf(ws: Workspace): Step | undefined {
  for (const run of activeRuns.value[ws.hostId] ?? []) {
    const task = run.tasks.find((task) => task.attempt?.worktree === ws.path);
    if (task) return { host: ws.host, run, task };
  }
}

/** The question whose answer is to be typed next. */
export const asked = signal("");

const sent = new Map<string, { value: string; commandId: string }>();
/** Sends an answer. The same one, sent again, counts once. */
export async function answer(question: Question, value: string): Promise<void> {
  const { host, id, sessionId, step } = question;
  const client = clientOf(host.config.id);
  if (!client.hello || client.hello.clientId !== host.clientId) throw new Error(t("Reconnect first.", "먼저 다시 연결하세요."));
  if (sessionId) await client.request("session.answer", { sessionId, decisionId: id, choice: value });
  else {
    const attempt = step?.task.attempt;
    if (!step || !attempt || !client.hello.storeId) throw new Error(t("This question has expired.", "만료된 질문입니다."));
    if (sent.get(id)?.value !== value) sent.set(id, { value, commandId: crypto.randomUUID() });
    const receipt = await client.request("decision.resolve", {
      storeId: client.hello.storeId, commandId: sent.get(id)!.commandId, decisionId: id, runId: step.run.id, taskId: step.task.id,
      attemptId: attempt.id, generation: attempt.generation, artifactId: attempt.decision?.artifactId, choice: value,
    });
    sent.delete(id);
    runChanged(host.config.id, receipt);
  }
  say(t("Decision saved", "답변을 저장했습니다"));
}

export const finished = (run: Run) => ["failed", "succeeded", "cancelled"].includes(run.status);

const pending = new Set<string>();
type RunAction = "run.cancel" | "run.start" | "run.release" | "task.retry" | "run.extend";
/** Does something with a run, once at a time. False when that was not possible, which the user is told. */
export async function actOn({ host, run, task }: { host: Host; run: Run; task?: RunTask }, action: RunAction, more?: ReturnType<typeof additionalEdit>): Promise<boolean> {
  if (pending.has(run.id)) return false;
  pending.add(run.id);
  try {
    const client = clientOf(host.config.id);
    const hello = client.hello;
    // Stopping holds for a run whatever has come of it since, and of the connection.
    if (!hello?.storeId || action !== "run.cancel" && hello.clientId !== host.clientId) throw new Error(t("Reconnect first.", "먼저 다시 연결하세요."));
    // The menu can have been open for a while. What is added goes by the run it was made for.
    const newest = activeRuns.peek()[host.config.id]?.find((other) => other.id === run.id) ?? run;
    const base = { storeId: hello.storeId, commandId: crypto.randomUUID(), runId: run.id };
    const receipt = action === "run.extend" ? await client.request(action, { ...base, expectedSeq: run.seq, ...more! })
      : action === "task.retry" ? await client.request(action, { ...base, taskId: task!.id, generation: task!.attempt!.generation, attemptId: task!.attempt!.id })
      : action === "run.cancel" ? await cancelRun(client, hello.storeId, newest)
      : await client.request(action, { ...base, expectedSeq: newest.seq });
    runChanged(host.config.id, receipt);
    return true;
  } catch (error) {
    report(error);
    return false;
  } finally { pending.delete(run.id); }
}

/** What an edit that is added to a run is started with, or nothing when none can be added any more. */
export function addsWith(host: Host, run: Run): string[] | undefined {
  const agent = run.tasks[0]?.command?.[0];
  if (!agent || !run.scoped || !["running", "attention"].includes(run.status) || !supports(host, "run.extend") || !host.taskAgents?.includes(agent) ||
    run.tasks.filter((task) => task.mode === "auto").length >= 4 ||
    !run.tasks.some((task) => task.id === "join" && task.mode === "merge" && !task.attempt && ["blocked", "ready"].includes(task.status))) return;
  const command = agentCommand(host, agent, optionsFor(host, agent));
  return canRequest(host, agent, command, !!overrides(host.config.id)[agent]) ? command : undefined;
}

export const extension = (host: Host, run: Run, line: string) => {
  const command = addsWith(host, run);
  return command && additionalEdit(run, command, line, supports(host, "worker.inbox"));
};
