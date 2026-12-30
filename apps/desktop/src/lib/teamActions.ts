// What a user can do with a team and its list.

import { signal } from "@preact/signals";
import type { Project, Team, TeamCommand, TeamItem } from "@worky/protocol";

import { LAUNCHERS } from "./agents.ts";
import { t } from "./i18n.ts";
import { installed } from "./launch.ts";
import { agentCommand, optionsFor, overrides, prefs } from "./preferences.ts";
import { canRequest } from "./requests.ts";
import {
  allWorkspaces, ask, clientOf, closedProjects, dialog, hostOf, projects, report, say, select, startLauncher, workspaceKey, type Host, type Workspace,
} from "./store.ts";
import { branchFor, promptFor } from "./teamList.ts";
import { lists, showTeam, teamKey, type TeamRef } from "./teams.ts";

export const newId = (): string => crypto.randomUUID();

/** Changes a list. False when that was not possible, which the user is told. */
export async function change(at: TeamRef, command: Omit<TeamCommand, "id">): Promise<boolean> {
  try {
    await send(at, command);
    return true;
  } catch (error) {
    report(error);
    return false;
  }
}

/** With the same id, a command that is sent again is carried out once. */
export function send(at: TeamRef, command: Omit<TeamCommand, "id">, id = newId()): Promise<{ queued: boolean }> {
  return clientOf(at.hostId).request("team.do", { teamId: at.teamId, command: { id, ...command } });
}

export async function createTeam(host: Host, project: Project): Promise<void> {
  try {
    const { team } = await clientOf(host.config.id).request("team.create", { name: project.name, projectId: project.id });
    const at = { hostId: host.config.id, teamId: team.id };
    showTeam(at);
    dialog.value = { kind: "team-members", ...at };
  } catch (error) { report(error); }
}

export async function leaveTeam(at: TeamRef, team: Team): Promise<void> {
  const sure = await ask(
    team.host ? t(`End ${team.name} for everyone?`, `${team.name} 팀을 없앨까요?`) : t(`Leave ${team.name}?`, `${team.name} 팀에서 나갈까요?`),
    team.host ? t("End the team", "팀 없애기") : t("Leave", "나가기"),
    team.host ? t("The list is deleted from this computer.", "이 PC에서 할 일 목록을 지웁니다.") : t("Tasks on this computer stay.", "이 PC의 작업은 그대로 남습니다."), team.host);
  if (!sure) return;
  await clientOf(at.hostId).request("team.leave", { teamId: at.teamId }).catch(report);
}

/** Goes on with the list from the copy on this computer. */
export async function keepList(at: TeamRef): Promise<void> {
  const sure = await ask(t("Manage the list from this computer?", "이 PC에서 목록을 이어받을까요?"), t("Take over", "이어받기"),
    t("Everyone else has to open the new link.", "다른 구성원은 새 링크로 다시 들어와야 합니다."));
  if (!sure) return;
  try {
    await clientOf(at.hostId).request("team.host", { teamId: at.teamId });
    dialog.value = { kind: "team-members", ...at };
  } catch (error) { report(error); }
}

/** The task in which this user works on an item. */
export function taskOf(at: TeamRef, team: Team, item: TeamItem): Workspace | undefined {
  if (item.owner !== team.me || !item.branch) return undefined;
  return allWorkspaces.value.find((ws) => ws.hostId === at.hostId && ws.projectId === team.projectId && ws.tree.branch === item.branch);
}

/** Items whose task is being made. An item changes its place in the list meanwhile. */
export const starting = signal<string[]>([]);

/** Takes an item, makes a task for it and has an agent start on it. */
export async function startItem(at: TeamRef, team: Team, item: TeamItem): Promise<void> {
  if (starting.peek().includes(item.id)) return;
  starting.value = [...starting.peek(), item.id];
  try { await makeTask(at, team, item); } finally { starting.value = starting.peek().filter((id) => id !== item.id); }
}

async function makeTask(at: TeamRef, team: Team, item: TeamItem): Promise<void> {
  const open = taskOf(at, team, item);
  if (open) return select(open);
  const host = hostOf(at.hostId);
  const project = projects.peek()[at.hostId]?.find((p) => p.id === team.projectId);
  if (!host?.ready || !project) return report(t("Choose the project of this team first.", "이 팀의 프로젝트를 먼저 연결하세요."));
  const client = clientOf(at.hostId);
  const mine = item.state === "doing" && item.owner === team.me;
  try {
    const { branches } = await client.request("git.branches", { path: project.path });
    if (!branches.length) return report(t("Make the first commit in this project first.", "프로젝트에 첫 커밋을 먼저 만드세요."));
    const branch = mine && item.branch || branchFor(item.title, branches.map((b) => b.remote ? b.name.slice(b.name.indexOf("/") + 1) : b.name));
    // First of all, so that nothing is made for something another one has taken.
    await send(at, { kind: "claim", itemId: item.id, branch });
    let path: string;
    try {
      const { worktree } = await client.request("worktree.create", { projectId: project.id, branch });
      path = worktree.path;
      if (!allWorkspaces.peek().some((w) => w.key === workspaceKey({ hostId: at.hostId, path }))) {
        projects.value = { ...projects.peek(), [at.hostId]: (projects.peek()[at.hostId] ?? []).map((p) => p.id === project.id ? { ...p, worktrees: [...p.worktrees, worktree] } : p) };
      }
    } catch (error) {
      // Another window of this user can have been first.
      const made = allWorkspaces.peek().find((w) => w.hostId === at.hostId && w.projectId === project.id && w.tree.branch === branch);
      if (made) return select(made);
      if (!mine) await send(at, { kind: "release", itemId: item.id }).catch(() => {});
      throw error;
    }
    void client.request("worktree.rename", { projectId: project.id, path, title: item.title }).catch(() => {});
    closedProjects.value = { ...closedProjects.peek(), [project.name]: false };
    select({ hostId: at.hostId, projectId: project.id, path });
    const ws = allWorkspaces.peek().find((w) => w.key === workspaceKey({ hostId: at.hostId, path }));
    if (!ws) return;
    const members = lists.peek()[teamKey(at)]?.members ?? {};
    // What others wrote only goes to agents that are known to take it as a request.
    const agent = [prefs.peek().launcher, ...LAUNCHERS.map((l) => l.id)].find((id) => id !== "shell" && installed(host, id) &&
      canRequest(host, id, agentCommand(host, id, optionsFor(host, id)), !!overrides(at.hostId)[id]));
    if (!agent) return say(t("No agent here can take it over. The task is ready.", "맡길 수 있는 에이전트가 없어 작업만 만들었습니다."));
    // In this task, whose branch the others see.
    await startLauncher(ws, agent, "main", undefined, promptFor(item, (id) => members[id]?.name ?? "?", t("Notes from the team:", "팀 메모:")), undefined, false);
  } catch (error) { report(error); }
}
