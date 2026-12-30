// What stands under a task in the list: the subagents that run in its sessions,
// and the workers of the parallel runs that were started from it.

import { computed, signal } from "@preact/signals";
import type { Run, RunTask, Session, SessionAgent } from "@worky/protocol";

import { activeRuns, origins } from "./runs.ts";
import { allWorkspaces, type Workspace } from "./store.ts";
import { load, save } from "./util.ts";
import { parentOf, workerName } from "./workers.ts";

/** Which tasks have it open in the list, by key. */
export const openFamilies = signal<Record<string, boolean>>(load("families", {}));
export function openFamily(key: string, open: boolean): void {
  const { [key]: _, ...others } = openFamilies.peek();
  openFamilies.value = { ...Object.fromEntries(Object.entries(others).slice(-200)), [key]: open };
  save("families", openFamilies.peek());
}

export interface Worker {
  run: Run;
  task: RunTask;
  name: string;
  /** Its own worktree, once it has one. */
  ws?: Workspace;
}
export interface Family {
  agents: { session: Session; agent: SessionAgent }[];
  workers: Worker[];
}

/** Workers by the key of the task they stand under. */
const workers = computed(() => {
  const under = new Map<string, Worker[]>();
  for (const [hostId, runs] of Object.entries(activeRuns.value)) for (const run of runs) {
    const places = allWorkspaces.value.filter((ws) => ws.hostId === hostId && ws.projectId === run.projectId).map((ws) => ({ key: ws.key, path: ws.path, main: ws.tree.main, ws }));
    const parent = parentOf(run, places, origins.value);
    if (!parent) continue;
    const list = under.get(parent.key) ?? under.set(parent.key, []).get(parent.key)!;
    for (const task of run.tasks) list.push({ run, task, name: workerName(task), ws: places.find((place) => place.path === task.attempt?.worktree)?.ws });
  }
  return under;
});

/** The tasks that stand under another one, and have no place of their own in the list. */
export const workerTasks = computed(() => new Set([...workers.value.values()].flat().flatMap((worker) => worker.ws?.key ?? [])));

export function familyOf(ws: Workspace): Family {
  return {
    agents: ws.sessions.filter((session) => session.status === "running").flatMap((session) => (session.agents ?? []).map((agent) => ({ session, agent }))),
    workers: workers.value.get(ws.key) ?? [],
  };
}
