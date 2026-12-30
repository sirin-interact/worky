// What git says has changed, and the commit it becomes.

import type { GitFile } from "@worky/protocol";
import { useEffect, useRef, useState } from "preact/hooks";

import { changeNote, discard, inConflict, isGone, sides, stage } from "../lib/changes.ts";
import { docs } from "../lib/docs.ts";
import { many, t } from "../lib/i18n.ts";
import { baseName, dirName, isWithin, join } from "../lib/paths.ts";
import { allWorkspaces, clientOf, frontTab, gitErrors, gitStatus, openFile, refreshGit, report, reviewFile, reviews, say, supports, type Workspace } from "../lib/store.ts";
import { holdsUnsent } from "../lib/unsent.ts";
import { classes } from "../lib/util.ts";
import { FileMark, Icon } from "./Icons.tsx";
import { openMenu } from "./Menu.tsx";
import { openSync, reopen } from "./Sync.tsx";
import { openTerminal } from "./Workbench.tsx";

const drafts = new Map<string, string>();
holdsUnsent(() => allWorkspaces.peek().some((ws) => !!drafts.get(ws.key)?.trim()));

export function Delta({ file }: { file: Pick<GitFile, "added" | "removed"> }) {
  if (!file.added && !file.removed) return null;
  return <span class="delta">{!!file.added && <span class="plus">+{file.added}</span>}{!!file.removed && <span class="minus">−{file.removed}</span>}</span>;
}

/** Says what there is to send or to take, and does it, or opens the list of it. */
function SyncButton({ ws, open }: { ws: Workspace; open: (button: HTMLElement) => void }) {
  const status = gitStatus.value[ws.key];
  const [busy, setBusy] = useState(false);
  if (!status?.branch) return null;
  const lists = supports(ws.host, "git.sync");
  // An older daemon has no list to give.
  const run = async (method: "git.push" | "git.pull", done: string) => {
    setBusy(true);
    try {
      await clientOf(ws.hostId).request(method, { path: status.root });
      say(done);
    } catch (error) { report(error); }
    finally {
      setBusy(false);
      void refreshGit(ws);
    }
  };
  const { ahead, behind, upstream } = status;
  // Where there is nothing to decide, one click does it. The branch beside it
  // still opens the list.
  const button = (label: string, act?: () => void) =>
    <button type="button" class="btn line sync" aria-haspopup={act ? undefined : "dialog"} disabled={busy || !ws.host.ready || !lists && !act} onClick={(e) => act ? act() : open(e.currentTarget)}>{busy ? t("Working…", "처리 중…") : label}</button>;
  if (ahead && behind) return button(t("Sync", "동기화"));
  if (ahead) return button(t(`Push ${ahead}`, `푸시 ${ahead}`), () => void run("git.push", t("Pushed", "푸시했습니다")));
  // The list says what is in the way of a pull.
  const held = lists && (status.files.length > 0 || Object.values(docs.value).some((doc) => doc.dirty && doc.hostId === ws.hostId && isWithin(doc.path, status.root, ws.host.os)));
  if (behind) return button(t(`Pull ${behind}`, `풀 ${behind}`), held ? undefined : () => void run("git.pull", t("Pulled", "풀했습니다")));
  if (!upstream && lists) return button(t("Push branch", "브랜치 푸시"));
  return null;
}

export function Changes({ ws }: { ws: Workspace }) {
  const status = gitStatus.value[ws.key];
  const branch = useRef<HTMLButtonElement>(null);
  const sync = (button: HTMLElement, remote = "") => openSync(ws, button, () => void openTerminal(ws), remote);
  reopen.current = (remote) => { if (branch.current) sync(branch.current, remote); };
  useEffect(() => () => { reopen.current = undefined; }, []);
  const [message, setMessage] = useState(drafts.get(ws.key) ?? "");
  const [busy, setBusy] = useState(false);
  const { staged, changed } = sides(status);
  const review = frontTab.value?.kind === "review" ? reviews.value[ws.key] : undefined;
  const setDraft = (text: string) => {
    if (text) drafts.set(ws.key, text);
    else drafts.delete(ws.key);
    setMessage(text);
  };
  const act = async (work: () => Promise<unknown>) => {
    if (busy) return;
    setBusy(true);
    try { await work(); } finally { setBusy(false); }
  };
  const commit = () => act(async () => {
    if (!status || !staged.length || !message.trim()) return;
    try {
      const { head } = await clientOf(ws.hostId).request("git.commit", { path: status.root, message });
      setDraft("");
      say(t("Committed", "커밋을 완료했습니다"), head.slice(0, 7));
    } catch (error) { report(error); }
    await refreshGit(ws);
  });

  const row = (file: GitFile, index: boolean) => {
    const open = () => status && openFile(ws, join(status.root, file.path, ws.host.os));
    const look = () => reviewFile(ws, file.path, index);
    const move = index ? t("Unstage", "스테이징 취소") : t("Stage", "스테이징");
    const note = changeNote(file);
    const name = baseName(file.path);
    const toss = file.index === "?" ? t("Delete file", "파일 삭제") : t("Discard changes", "변경 사항 버리기");
    return (
      <div key={file.path} class={classes("change", review?.file === file.path && review.staged === index && "on")}>
        <button type="button" class="change-main" title={file.path} onClick={look} onContextMenu={(e) => openMenu(e, [
          { label: t("Review", "변경 검토"), icon: <Icon name="file-diff" size={15} />, onPick: look },
          { label: t("Open file", "파일 열기"), icon: <Icon name="file-code" size={15} />, disabled: isGone(file), onPick: open },
          { label: move, icon: <Icon name={index ? "minus" : "plus"} size={15} />, disabled: busy, onPick: () => void act(() => stage(ws, [file], index)) },
          ...(index ? [] : [null, { label: toss, icon: <Icon name="undo-2" size={15} />, danger: true, disabled: busy, onPick: () => void act(() => discard(ws, file)) }]),
        ])}>
          <FileMark path={file.path} />
          <span class={classes("name", isGone(file) && "gone")}>{name}</span>
          <span class={classes("cut aside", inConflict(file) && "conflict")}>{note || dirName(file.path)}</span>
        </button>
        <Delta file={file} />
        <span class="change-acts">
          {!index && <button type="button" class="ib s" disabled={busy} aria-label={`${name} ${toss}`} title={toss} onClick={() => void act(() => discard(ws, file))}><Icon name="undo-2" size={15} /></button>}
          <button type="button" class="ib s" disabled={busy} aria-label={`${name} ${move}`} title={move} onClick={() => void act(() => stage(ws, [file], index))}><Icon name={index ? "minus" : "plus"} size={15} /></button>
        </span>
      </div>
    );
  };
  const section = (label: string, files: GitFile[], index: boolean) => {
    if (!files.length) return null;
    const all = index ? t("Unstage all", "모두 스테이징 취소") : t("Stage all", "모두 스테이징");
    return <section>
      <div class="heading"><span class="grow">{label}<span class="num">{files.length}</span></span>
        <button type="button" class="ib" disabled={busy} aria-label={all} title={all} onClick={() => void act(() => stage(ws, files, index))}><Icon name={index ? "minus" : "plus"} size={15} color="var(--dim)" /></button></div>
      {files.map((file) => row(file, index))}
    </section>;
  };

  return <>
    <div class="branch-line">
      <button type="button" ref={branch} class="cut" title={status?.upstream ?? undefined} aria-haspopup="dialog" disabled={!status || !supports(ws.host, "git.sync")} onClick={(e) => sync(e.currentTarget)}>{status ? status.branch ?? status.head.slice(0, 7) : ws.branch}</button>
      <button type="button" class="ib s" aria-label={t("Refresh", "새로 고침")} title={t("Refresh", "새로 고침")} onClick={() => void refreshGit(ws)}><Icon name="refresh-cw" size={14} color="var(--dim)" /></button>
      <SyncButton ws={ws} open={sync} />
    </div>
    <div class="list scroll">
      {status === null ? <div class="note">{gitErrors.value[ws.key]}<br /><button type="button" class="link" onClick={() => void refreshGit(ws)}>{t("Try again", "다시 시도")}</button></div>
        : !status ? <p class="note">{t("Reading the changes…", "변경 사항을 읽는 중…")}</p> : <>
          {section(t("Staged", "스테이징됨"), staged, true)}
          {section(t("Not staged", "스테이징 전"), changed, false)}
          {!staged.length && !changed.length && <p class="note">{t("No changed files.", "변경된 파일이 없습니다.")}</p>}
          {status.truncated && <p class="note">{t("There are more than can be shown.", "파일이 너무 많아 일부만 표시합니다.")}</p>}
        </>}
    </div>
    {!!(staged.length || changed.length) && <form class="commit" onSubmit={(e) => { e.preventDefault(); void commit(); }}>
      <textarea id="commit-message" aria-label={t("Commit message", "커밋 메시지")} placeholder={t("Commit message", "커밋 메시지")} value={message} disabled={busy} rows={2} onInput={(e) => setDraft(e.currentTarget.value)}
        onKeyDown={(e) => { if (e.key === "Enter" && (e.ctrlKey || e.metaKey) && !e.isComposing) { e.preventDefault(); void commit(); } }} />
      <div><span class="grow">{staged.length ? many(staged.length, "staged file", "staged files", "스테이징된 파일 #개") : t("Nothing staged", "스테이징된 파일 없음")}</span>
        <button type="submit" class={review ? "btn s" : "btn main s"} disabled={busy || !staged.length || !message.trim()} title={t("Commit (Ctrl+Enter)", "커밋 (Ctrl+Enter)")}>{t("Commit", "커밋")}</button></div>
    </form>}
  </>;
}
