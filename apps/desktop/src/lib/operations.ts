import { batch } from "@preact/signals";
import type { Project } from "@worky/protocol";
import { closeDoc, docKey, docs } from "./docs.ts";
import { josa, t } from "./i18n.ts";
import { baseName, isWithin, join, parent, samePath } from "./paths.ts";
import {
  activeTab, archived, ask, clientOf, fileTabs, layouts, mark, pinned, projectKey, projects, refreshGit, removeHost, report, reviews, select, selected,
  workspaceKey,
  type Host, type Workspace,
} from "./store.ts";
import { viewModes } from "./ui.ts";
import { dropDrafts } from "./unsent.ts";
import { nameError } from "./validation.ts";

export function dirtyUnder(host: Host, paths?: string[]): boolean {
  return Object.values(docs.peek()).some((d) => d.hostId === host.config.id && d.dirty &&
    (!paths || paths.some((path) => isWithin(d.path, path, host.os))));
}

export async function disconnect(host: Host) {
  if (dirtyUnder(host)) return report(t("Save the files you edited on this device first.", "이 기기에서 편집 중인 파일을 먼저 저장하세요."));
  if (!await ask(t(`Remove ${host.config.label}?`, `${host.config.label} 연결을 삭제할까요?`), t("Remove", "삭제"), t("Its files and sessions stay as they are.", "기기의 파일과 세션은 그대로 남습니다."))) return;
  try {
    await removeHost(host.config.id);
  } catch (e) { report(e); }
}

export async function forgetProject(host: Host, project: Project) {
  const id = host.config.id;
  if (dirtyUnder(host, project.worktrees.map((tree) => tree.path))) return report(t("Save the files you're editing first.", "편집 중인 파일을 먼저 저장하세요."));
  if (!await ask(t(`Remove ${project.name} from the list?`, `${project.name} 프로젝트를 목록에서 뺄까요?`), t("Remove", "빼기"), t("Its files and branches stay on the device.", "파일과 브랜치는 기기에 그대로 남습니다."))) return;
  try {
    await clientOf(id).request("project.remove", { projectId: project.id });
    projects.value = { ...projects.peek(), [id]: (projects.peek()[id] ?? []).filter((p) => p.id !== project.id) };
    for (const marks of [pinned, archived]) mark(marks, [projectKey(host, project), ...project.worktrees.map((tree) => workspaceKey({ hostId: id, path: tree.path }))], false);
    const ref = selected.peek();
    if (ref?.hostId === id && ref.projectId === project.id) select(null);
  } catch (e) { report(e); }
}

/** Forgets what a deleted task was and had open. Another one can come to stand in the same place. */
export function forgetTask(ws: Workspace): void {
  const open = fileTabs.peek()[ws.key] ?? [];
  batch(() => {
    for (const marks of [pinned, archived]) mark(marks, [ws.key], false);
    for (const kept of [fileTabs, activeTab, layouts, reviews]) {
      const { [ws.key]: _, ...others } = kept.peek() as Record<string, unknown>;
      (kept as { value: Record<string, unknown> }).value = others;
    }
  });
  // Another task on the device can have the same file open.
  const elsewhere = new Set(Object.entries(fileTabs.peek()).filter(([key]) => key.startsWith(workspaceKey({ hostId: ws.hostId, path: "" }))).flatMap(([, paths]) => paths));
  for (const path of open) if (!elsewhere.has(path)) closeDoc(docKey(ws.hostId, path));
  dropDrafts(ws.key);
}

function checkEntry(ws: Workspace, path: string) {
  const os = ws.host.os;
  if (!isWithin(path, ws.path, os) || samePath(path, ws.path, os) ||
      path.slice(ws.path.length).split(/[\\/]/).some((part) => part === ".." || part.toLowerCase() === ".git")) {
    throw Error(t("This location can't be changed.", "이 위치는 변경할 수 없습니다."));
  }
  if (dirtyUnder(ws.host, [path])) throw Error(t("Save the files you're editing first.", "편집 중인 파일을 먼저 저장하세요."));
}

// Keep the active pane, order and preview mode when a folder changes name.
function retarget(ws: Workspace, from: string, to?: string) {
  const matches = (path: string) => isWithin(path, from, ws.host.os);
  const replace = (p: string) => matches(p) ? to && to + p.slice(from.length) : p;
  const mapId = (key?: string) => {
    if (!key?.startsWith("f:")) return key;
    const next = replace(key.slice(2));
    return next ? "f:" + next : undefined;
  };
  const present = (s?: string): s is string => !!s;
  const order = (ids?: string[]) => ids?.map(mapId).filter(present);
  const key = ws.key;
  const layout = layouts.peek()[key] ?? {};
  batch(() => {
    const modes = { ...viewModes.peek() };
    const prefix = ws.hostId + "\n";
    for (const k of Object.keys(modes)) {
      if (!k.startsWith(prefix) || !matches(k.slice(prefix.length))) continue;
      const value = modes[k];
      delete modes[k];
      if (to) modes[prefix + replace(k.slice(prefix.length))!] = value;
    }
    viewModes.value = modes;
    for (const doc of Object.values(docs.peek())) {
      if (doc.hostId === ws.hostId && matches(doc.path) && !doc.dirty) closeDoc(doc.key);
    }
    fileTabs.value = { ...fileTabs.peek(), [key]: (fileTabs.peek()[key] ?? []).map(replace).filter(present) };
    activeTab.value = { ...activeTab.peek(), [key]: mapId(activeTab.peek()[key]) ?? "" };
    layouts.value = { ...layouts.peek(), [key]: { ...layout, mainTab: mapId(layout.mainTab),
      sideTab: mapId(layout.sideTab), mainLowTab: mapId(layout.mainLowTab), sideLowTab: mapId(layout.sideLowTab), order: order(layout.order), right: order(layout.right), low: order(layout.low), recent: order(layout.recent) } };
  });
  void refreshGit(ws);
}

export async function renameEntry(ws: Workspace, path: string, name: string) {
  checkEntry(ws, path);
  const problem = nameError(name, ws.host.os);
  if (problem) throw Error(problem);
  const to = join(parent(path, ws.host.os)!, name, ws.host.os);
  if (path === to) return;
  await clientOf(ws.hostId).request("fs.rename", { from: path, to });
  retarget(ws, path, to);
}

export async function deleteEntry(ws: Workspace, path: string, folder: boolean) {
  try {
    checkEntry(ws, path);
    if (!await ask(t(`Delete ${baseName(path)}?`, josa(baseName(path), "을", "를") + " 삭제할까요?"), t("Delete", "삭제"),
      folder ? t("Everything in it goes too. You can't undo this.", "안에 있는 파일도 모두 삭제되며 복구할 수 없습니다.") : t("You can't undo this.", "삭제하면 복구할 수 없습니다."), true)) return;
    checkEntry(ws, path);
    await clientOf(ws.hostId).request("fs.remove", { path, ...(folder ? { recursive: true } : {}) });
    retarget(ws, path);
  } catch (e) { report(e); }
}
