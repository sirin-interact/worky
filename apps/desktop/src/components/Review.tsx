// The changed files of a task, one after the other, with a decision for each:
// take it into the next commit, throw it away, or go on.

import { useEffect, useState } from "preact/hooks";

import { discard, inConflict, isGone, sides, stage } from "../lib/changes.ts";
import { highlight, languageOf, type Token } from "../lib/highlight.ts";
import { t } from "../lib/i18n.ts";
import { readPatch, signOf, type Hunk } from "../lib/patch.ts";
import { baseName, dirName, join } from "../lib/paths.ts";
import { clientOf, closeReview, gitStatus, openFile, refreshGit, reviewFile, reviews, type Workspace } from "../lib/store.ts";
import { focusField, showRight } from "../lib/ui.ts";
import { classes, fromBase64 } from "../lib/util.ts";
import { messageFor } from "../lib/validation.ts";
import { Delta } from "./Changes.tsx";
import { FileMark, Icon } from "./Icons.tsx";
import { Line } from "./MarkdownView.tsx";

/** A long difference is drawn a part at a time. */
const ROWS = 3000;

/** The rows of a difference. Colours come in once the language is loaded. */
export function DiffView({ hunks, path }: { hunks: Hunk[]; path: string }) {
  const [paint, setPaint] = useState<Map<object, Token[]>>();
  const [most, setMost] = useState(ROWS);
  useEffect(() => {
    setPaint(undefined);
    const language = languageOf(baseName(path));
    if (!language) return;
    let live = true;
    void (async () => {
      const found = new Map<object, Token[]>();
      for (const { rows } of hunks) {
        // Each side is read as a text of its own, or the two would mix.
        for (const side of ["before", "after"] as const) {
          const own = rows.filter((row) => row[side] !== undefined);
          const lines = await highlight(own.map((row) => row.text).join("\n"), language);
          own.forEach((row, i) => found.set(row, lines[i] ?? []));
        }
      }
      if (live) setPaint(found);
    })().catch(() => {});
    return () => { live = false; };
  }, [hunks, path]);
  const all = hunks.reduce((n, h) => n + h.rows.length, 0);
  let left = most;
  return (
    <div class="diff mono scroll" tabIndex={0}>
      {hunks.map((hunk, i) => {
        if (left <= 0) return null;
        const rows = hunk.rows.slice(0, left);
        left -= rows.length;
        return <section key={i}>
          {(hunk.title || i > 0) && <h3><span class="cut">{hunk.title}</span></h3>}
          {rows.map((row, n) => {
            const sign = signOf(row);
            return <div key={n} class={classes("diff-row", sign === "+" && "added", sign === "−" && "removed")}>
              <span class="line-number">{row.before}</span><span class="line-number">{row.after}</span><span class="sign">{sign}</span>
              <code><Line text={row.text} tokens={paint?.get(row)} /></code>
            </div>;
          })}
        </section>;
      })}
      {all > most && <button type="button" class="btn quiet more" onClick={() => setMost(most + ROWS * 3)}>{t(`${all - most} more lines`, `${all - most}줄 더 보기`)}</button>}
    </div>
  );
}

interface Loaded {
  of: string;
  hunks: Hunk[];
  patch: string;
  binary: boolean;
  truncated: boolean;
  error?: string;
}

/** Shows the change before or after the one on screen. False when there is none. */
export function stepReview(ws: Workspace, by: 1 | -1): boolean {
  const { staged, changed } = sides(gitStatus.peek()[ws.key]);
  const all = [...staged.map((file) => ({ file, staged: true })), ...changed.map((file) => ({ file, staged: false }))];
  const shown = reviews.peek()[ws.key];
  const at = all.findIndex((c) => c.file.path === shown?.file && c.staged === shown.staged);
  const next = at < 0 ? all[staged.length] ?? all[0] : all[at + by];
  if (next) reviewFile(ws, next.file.path, next.staged);
  return !!next;
}

export function Review({ ws }: { ws: Workspace }) {
  const review = reviews.value[ws.key]!;
  const status = gitStatus.value[ws.key];
  const { staged, changed } = sides(status);
  const side = review.staged ? staged : changed;
  const file = side.find((f) => f.path === review.file);
  const at = file ? (review.staged ? 0 : staged.length) + side.indexOf(file) + 1 : 0;
  const count = staged.length + changed.length;
  const [loaded, setLoaded] = useState<Loaded>();
  const [busy, setBusy] = useState(false);
  const id = review.file + (review.staged ? "\n+" : "");

  useEffect(() => {
    if (!file || !status || !ws.host.ready) return;
    let live = true;
    clientOf(ws.hostId).request("git.diff", {
      path: status.root, file: file.path, ...(review.staged ? { staged: true } : {}), ...(review.staged && file.origPath ? { origPath: file.origPath } : {}),
    }).then((result) => {
      if (!live) return;
      setLoaded((old) => {
        // Git is asked again now and then. What is on screen stays put
        // unless the file has really changed.
        if (old?.of === id && old.patch === result.patch && !old.error) return old;
        const patch = new TextDecoder().decode(fromBase64(result.patch));
        return { of: id, patch: result.patch, hunks: readPatch(patch), binary: result.binary, truncated: result.truncated };
      });
    }).catch((e) => { if (live) setLoaded({ of: id, patch: "", hunks: [], binary: false, truncated: false, error: messageFor(e) }); });
    return () => { live = false; };
  }, [id, status, ws.host.ready]);
  const shown = loaded?.of === id ? loaded : undefined;

  const act = async (work: () => Promise<boolean>) => {
    if (!file || busy) return;
    // Decided before the list changes: what comes after this one, or before.
    const i = side.indexOf(file);
    const next = side[i + 1] ?? side[i - 1];
    setBusy(true);
    try {
      if (await work()) reviewFile(ws, next?.path ?? "", review.staged);
    } finally { setBusy(false); }
  };

  if (!file) return (
    <div class="body"><div class="blank">
      <Icon name={status === undefined ? "refresh-cw" : "file-check"} size={22} />
      <span>{status === undefined ? t("Reading the changes…", "변경 사항을 읽는 중…") : count ? staged.length === count ? t("Everything is staged", "모두 스테이징했습니다") : t("This file has no more changes", "이 파일에는 남은 변경 사항이 없습니다") : t("No changed files", "변경된 파일이 없습니다")}</span>
      <div class="acts">
        {!!count && staged.length < count && <button type="button" class="btn s" onClick={() => stepReview(ws, 1)}>{t("Next file", "다음 파일")}</button>}
        {!!staged.length && staged.length === count && <button type="button" class="btn main s" onClick={() => { showRight("git"); focusField("commit-message"); }}>{t("Write the commit", "커밋 메시지 쓰기")}</button>}
        <button type="button" class="btn quiet s" onClick={() => closeReview(ws)}>{t("Close tab", "탭 닫기")}</button>
      </div>
    </div></div>
  );
  const dir = dirName(file.path);
  const open = () => status && openFile(ws, join(status.root, file.path, ws.host.os));
  return <>
    <header class="review-head">
      <FileMark path={file.path} size={16} /><b class="cut">{baseName(file.path)}</b><span class="aside cut grow">{dir}</span>
      <Delta file={file} />
      <span class="aside num">{at} / {count}</span>
      <span class="tools"><button type="button" class="ib" aria-label={t("Previous file", "이전 파일")} title={t("Previous file (Shift+F7)", "이전 파일 (Shift+F7)")} disabled={at <= 1} onClick={() => stepReview(ws, -1)}><Icon name="chevron-up" /></button>
        <button type="button" class="ib" aria-label={t("Next file", "다음 파일")} title={t("Next file (F7)", "다음 파일 (F7)")} disabled={at >= count} onClick={() => stepReview(ws, 1)}><Icon name="chevron-down" /></button></span>
    </header>
    <div class="body">
      {shown?.error ? <div class="blank"><Icon name="triangle-alert" size={22} /><span>{shown.error}</span>
          <button type="button" class="btn s" onClick={() => void refreshGit(ws)}>{t("Try again", "다시 시도")}</button></div>
        : shown?.binary ? <div class="blank"><Icon name="file" size={22} /><span>{t("A binary file can't be compared line by line.", "바이너리 파일은 줄 단위로 비교할 수 없습니다.")}</span></div>
        : shown && !shown.hunks.length ? <div class="blank"><Icon name="file" size={22} /><span>{inConflict(file) ? t("This conflict has no lines to compare.", "줄로 비교할 내용이 없는 충돌입니다.") : t("Its lines are the same.", "바뀐 줄이 없습니다.")}</span></div>
        : shown && <DiffView key={id} hunks={shown.hunks} path={file.path} />}
    </div>
    {shown?.truncated && <p class="note">{t("The change is too long to show whole.", "변경 내용이 길어 일부만 표시합니다.")}</p>}
    <footer class="foot review-foot">
      {!review.staged && <button type="button" class="btn quiet" disabled={busy} onClick={() => void act(() => discard(ws, file))}><Icon name="undo-2" size={15} />{t("Discard changes", "변경 사항 버리기")}</button>}
      <button type="button" class="btn quiet" disabled={isGone(file)} onClick={open}><Icon name="file-code" size={15} />{t("Open file", "파일 열기")}</button>
      <span class="grow" />
      {review.staged ? <button type="button" class="btn" disabled={busy} onClick={() => void act(() => stage(ws, [file], true))}>{t("Unstage", "스테이징 취소")}</button>
        : <button type="button" class="btn main" disabled={busy} onClick={() => void act(() => stage(ws, [file]))}>{side.length > 1 ? t("Stage and go on", "스테이징 후 다음 파일") : t("Stage", "스테이징")}</button>}
    </footer>
  </>;
}
