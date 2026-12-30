// Who the workers of parallel runs belong to, and what they go by.

import type { Run, RunTask, TaskStatus } from "@worky/protocol";

/** What a worker goes by: the first letters of the id that its branch is named after. */
export function workerName(task: Pick<RunTask, "id" | "mode" | "attempt">): string {
  if (task.mode === "merge" || task.mode === "check") return task.id;
  const id = task.attempt?.id.replace(/^a_/, "");
  return id ? "worker-" + id.slice(0, 4) : "worker";
}

/** How far a worker is, as far as it is of interest in a list. */
export function workerState(status: TaskStatus): "asks" | "waits" | "works" | "checks" | "passed" | "failed" | "stopped" {
  switch (status) {
    case "waiting_input": case "awaiting_approval": return "asks";
    case "blocked": case "blocked_failed": case "ready": case "verify_ready": case "resume_ready": return "waits";
    case "verifying": return "checks";
    case "passed": return "passed";
    case "failed": case "conflict": case "unknown": return "failed";
    case "cancelled": case "stopping": return "stopped";
    default: return "works";
  }
}

interface Place {
  key: string;
  path: string;
  main: boolean;
}

/**
 * The place a run stands under: the one it was started from, by the key that was
 * kept for it. Without that it is the main one of the project. A place of its own
 * workers is never the one.
 */
export function parentOf<P extends Place>(run: Pick<Run, "id" | "tasks">, places: readonly P[], origins: Record<string, string>): P | undefined {
  const own = new Set(run.tasks.map((task) => task.attempt?.worktree));
  return places.find((place) => place.key === origins[run.id] && !own.has(place.path)) ?? places.find((place) => place.main && !own.has(place.path));
}
