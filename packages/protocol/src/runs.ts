// Optional orchestration.v1 extension. Keep in sync with internal/protocol/runs.go.
import type { Agent } from "./accounts.ts";

export interface ManagedSession {
  runId: string;
  taskId: string;
  attemptId: string;
  verifier: boolean;
}

export interface RunPlan {
  projectId: string;
  title: string;
  base: string;
  limit: number;
  tasks: TaskSpec[];
}

export interface TaskSpec {
  id: string;
  name: string;
  mode: "auto" | "manual" | "merge" | "check";
  spec?: string;
  command?: string[];
  verify: string[];
  verifyTimeoutSeconds?: number;
  dependsOn?: string[];
  after?: string[];
  paths?: string[];
  /** For scoped edits require a non-empty diff limited to these files. */
  strictPaths?: boolean;
  outputs?: string[];
  approval?: boolean;
}

export type RunStatus = "draft" | "running" | "attention" | "succeeded" | "failed" | "cancelled";
export type TaskStatus = "blocked" | "blocked_failed" | "ready" | "preparing" | "launching"
  | "running" | "waiting_input" | "resume_ready" | "reported" | "awaiting_report" | "collecting" | "verify_ready"
  | "verifying" | "awaiting_approval" | "conflict" | "passed" | "failed" | "cancelled" | "stopping" | "unknown";

export interface RunSummary {
  scoped?: boolean;
  id: string;
  projectId: string;
  title: string;
  status: RunStatus;
  createdAt: string;
  updatedAt: string;
  seq: number;
  released: boolean;
  passed: number;
  total: number;
}

export interface Run extends RunSummary {
  projectPath: string;
  base: string;
  baseSHA: string;
  limit: number;
  tasks: RunTask[];
  warnings?: string[];
  updates?: WorkerUpdate[];
  /** Agents that ran into a usage limit. Their queued tasks are held until one of them is retried. */
  limited?: Agent[];
}

export interface WorkerUpdate {
  seq: number;
  from: string;
  to: string;
  topic: "interface" | "change" | "decision" | "result" | "blocker";
  message: string;
  state: "sent" | "fetched" | "applied" | "skipped" | "expired";
}

export interface RunTask extends TaskSpec {
  status: TaskStatus;
  reason?: string;
  attempt?: Attempt;
}

export interface Attempt {
  id: string;
  generation: number;
  inputSHA: string;
  parents?: string[];
  worktree?: string;
  branch?: string;
  verifyPath: string;
  sessionId?: string;
  verifySessionId?: string;
  pid?: number;
  exitCode?: number;
  verifyExitCode?: number;
  outputSHA?: string;
  summary?: string;
  changes?: string[];
  moreChanges?: boolean;
  verifyLog?: string;
  decision?: { manual?: boolean; async?: boolean; id: string; question: string; artifactId?: string; answer?: string; clientId?: string };
  startedAt: string;
  finishedAt?: string;
}

export interface RunReceipt { runId: string; seq: number }
export interface RunEvent extends RunReceipt {
  at: string;
  kind: string;
  status: RunStatus | TaskStatus;
  taskId?: string;
  attemptId?: string;
  clientId?: string;
  message?: string;
}

interface AttemptTarget {
  runId: string;
  taskId: string;
  attemptId: string;
  generation: number;
}
export interface RunActions {
  "run.create": { plan: RunPlan };
  "run.extend": { runId: string; expectedSeq: number; tasks: TaskSpec[]; joinInto?: string };
  "run.start": { runId: string; expectedSeq: number };
  "run.cancel": { runId: string; expectedSeq: number };
  "run.release": { runId: string; expectedSeq: number };
  "task.retry": AttemptTarget;
  "attempt.report": AttemptTarget & { message?: string };
  "attempt.ask": AttemptTarget & { message: string };
  "attempt.resolveUnknown": AttemptTarget & { message: string };
  "decision.resolve": AttemptTarget & { decisionId: string; artifactId?: string; choice: string };
}
export type RunCommands = {
  [M in keyof RunActions]: {
    params: RunActions[M] & { commandId: string; storeId: string };
    result: RunReceipt;
  }
};

export interface RunQueries {
  "run.subscribe": { params: Record<string, never>; result: Record<string, never> };
  "run.list": { params: { projectId?: string; before?: number; openOnly?: boolean }; result: { runs: RunSummary[]; next?: number } };
  "run.get": { params: { runId: string }; result: Run };
  "run.events": { params: { runId: string; afterSeq: number }; result: { events: RunEvent[]; seq: number } };
  "command.get": { params: { commandId: string }; result: RunReceipt };
  "attempt.get": { params: { runId: string; attemptId: string }; result: Attempt };
}
