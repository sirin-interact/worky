// What git says has changed in a task, and what can be done about it.

import type { GitFile, GitStatus } from "@worky/protocol";

import { checkDoc, docKey, docs } from "./docs.ts";
import { lineEdits } from "./docViews.ts";
import { t } from "./i18n.ts";
import { editedLines, readPatch, type EditedLines } from "./patch.ts";
import { baseName, join, relative, samePath } from "./paths.ts";
import { ask, clientOf, gitStatus, refreshGit, report, type Workspace } from "./store.ts";
import { fromBase64 } from "./util.ts";

/** The two sides a changed file can be on. One that is on both is in both. */
export function sides(status: GitStatus | null | undefined): { staged: GitFile[]; changed: GitFile[] } {
  const files = status?.files ?? [];
  return {
    // Of one in conflict nothing is in the next commit, whatever git has written down of it.
    staged: files.filter((f) => f.index !== "." && f.index !== "?" && !inConflict(f)),
    changed: files.filter((f) => f.worktree !== "." || f.index === "?"),
  };
}

export const isNew = (file: GitFile): boolean => file.index === "?" || file.index === "A";
export const isGone = (file: GitFile): boolean => file.worktree === "D" || (file.index === "D" && file.worktree === ".");
/** Also when both sides added the file, or both deleted it. */
export const inConflict = (file: GitFile): boolean => file.index === "U" || file.worktree === "U" ||
  (file.index === "A" || file.index === "D") && file.worktree === file.index;

/** What a file has gone through, where its name does not already say so. */
export function changeNote(file: GitFile): string {
  if (inConflict(file)) return t("Conflict", "충돌");
  if (isNew(file)) return t("New", "새 파일");
  if (file.origPath) return t(`Was ${baseName(file.origPath)}`, `이전 이름 ${baseName(file.origPath)}`);
  return "";
}

export function totals(status: GitStatus | null | undefined): { files: number; added: number; removed: number } {
  const files = status?.files ?? [];
  return { files: files.length, added: files.reduce((n, f) => n + f.added, 0), removed: files.reduce((n, f) => n + f.removed, 0) };
}

/** The changed files by their path inside the task's folder. */
export function changedFiles(ws: Workspace): Map<string, GitFile> {
  const status = gitStatus.value[ws.key];
  const files = new Map<string, GitFile>();
  if (!status) return files;
  // Git reports paths from the working tree's root, which this folder is.
  const prefix = relative(ws.path, status.root, ws.host.os);
  for (const file of status.files) {
    if (prefix === "" || prefix === ws.path) files.set(file.path, file);
    else if (file.path.startsWith(prefix + "/")) files.set(file.path.slice(prefix.length + 1), file);
  }
  return files;
}

/** Finds out which lines of an open file are not in the next commit yet. */
export async function readEdits(ws: Workspace, path: string): Promise<void> {
  const key = docKey(ws.hostId, path);
  const status = gitStatus.peek()[ws.key];
  const file = status && status.files.find((f) => samePath(join(status.root, f.path, ws.host.os), path, ws.host.os));
  // Every line of a new file is new, which says nothing.
  let edits: EditedLines = { added: [], removed: [] };
  if (file && file.worktree !== "." && !isNew(file) && !isGone(file)) {
    const { patch } = await clientOf(ws.hostId).request("git.diff", { path: status.root, file: file.path });
    edits = editedLines(readPatch(new TextDecoder().decode(fromBase64(patch))));
  }
  const before = lineEdits.peek()[key];
  if (JSON.stringify(before ?? { added: [], removed: [] }) !== JSON.stringify(edits)) lineEdits.value = { ...lineEdits.peek(), [key]: edits };
}

/** Moves files to the next commit, or back out of it. */
export async function stage(ws: Workspace, files: GitFile[], undo = false): Promise<boolean> {
  const status = gitStatus.peek()[ws.key];
  if (!status || !files.length) return false;
  try {
    await clientOf(ws.hostId).request(undo ? "git.unstage" : "git.stage", {
      path: status.root, files: [...new Set(files.flatMap((f) => (undo && f.origPath ? [f.path, f.origPath] : [f.path])))],
    });
    return true;
  } catch (error) {
    report(error);
    return false;
  } finally {
    await refreshGit(ws);
  }
}

/** Throws away what is not staged in a file, once the user agrees. */
export async function discard(ws: Workspace, file: GitFile): Promise<boolean> {
  const status = gitStatus.peek()[ws.key];
  if (!status) return false;
  const name = baseName(file.path);
  const fresh = file.index === "?";
  if (!(await ask(fresh ? t(`Delete ${name}?`, `${name} 파일을 삭제할까요?`) : t(`Discard the changes in ${name}?`, `${name}의 변경 사항을 버릴까요?`),
    fresh ? t("Delete", "삭제") : t("Discard changes", "변경 사항 버리기"), t("You can't undo this.", "버린 내용은 복구할 수 없습니다."), true))) return false;
  try {
    await clientOf(ws.hostId).request("git.discard", { path: status.root, files: [file.path] });
    const key = docKey(ws.hostId, join(status.root, file.path, ws.host.os));
    if (docs.peek()[key]) void checkDoc(key);
    return true;
  } catch (error) {
    report(error);
    return false;
  } finally {
    await refreshGit(ws);
  }
}
