// A file in a tab: its text in the editor, what it looks like, or both side
// by side, and a line under it that says which file it is.

import type { ComponentChildren } from "preact";
import { lazy, Suspense } from "preact/compat";
import { useEffect, useMemo, useState } from "preact/hooks";

import { readEdits } from "../lib/changes.ts";
import { checkDoc, closeDoc, confirmSave, currentText, docKey, docs, openDoc, readFile, reloadDoc, saveDoc } from "../lib/docs.ts";
import { cursorInfo, editorSearch } from "../lib/docViews.ts";
import { josa, t } from "../lib/i18n.ts";
import { compare, type Hunk } from "../lib/patch.ts";
import { baseName, isWithin, parent, relative } from "../lib/paths.ts";
import { closeFile, gitStatus, report, rightView, watch, type Workspace } from "../lib/store.ts";
import { changeMode, modeOf, outlineOpen, panels, showRight } from "../lib/ui.ts";
import { classes, debounce } from "../lib/util.ts";
import { MODE_LABEL, viewerOf, type ViewMode } from "../lib/viewers.ts";
import { Icon, type IconName } from "./Icons.tsx";

const CodeEditor = lazy(async () => ({ default: (await import("./CodeEditor.tsx")).CodeEditor }));
const TextViewer = lazy(async () => ({ default: (await import("./Viewers.tsx")).TextViewer }));
const MediaViewer = lazy(async () => ({ default: (await import("./Viewers.tsx")).MediaViewer }));
const DiffView = lazy(async () => ({ default: (await import("./Review.tsx")).DiffView }));

export async function closeFileTab(ws: Workspace, path: string): Promise<void> {
  const key = docKey(ws.hostId, path);
  if (docs.peek()[key]?.dirty && !(await confirmSave([key]))) return;
  closeFile(ws, path);
  closeDoc(key);
}

/** Where a file is, from the task's folder on. */
export function FilePath({ ws, path }: { ws: Workspace; path: string }) {
  const parts = (isWithin(path, ws.path, ws.host.os) ? relative(path, ws.path, ws.host.os) : path).split(/[\\/]/);
  return <button type="button" class="path cut" title={t("Copy path", "경로 복사") + "\n" + path} onClick={() => void navigator.clipboard.writeText(path).catch(report)}>
    {parts.slice(0, -1).map((part) => part + " / ").join("")}<b>{parts.at(-1)}</b></button>;
}

const MODE_ICON: Record<ViewMode, IconName> = { preview: "eye", source: "code-xml", split: "columns-2" };

/** How many letters a text has, without its spaces. */
const letters = (text: string) => text.replace(/\s/g, "").length.toLocaleString();

export function FileView({ ws, path }: { ws: Workspace; path: string }) {
  const viewer = viewerOf(path);
  if (viewer && !viewer.text) return <Media key={path} ws={ws} path={path} />;
  return <TextFile key={path} ws={ws} path={path} />;
}

function Media({ ws, path }: { ws: Workspace; path: string }) {
  const [info, setInfo] = useState("");
  return <>
    <div class="body"><Suspense fallback={null}><MediaViewer workspace={ws} path={path} viewer={viewerOf(path)!} onInfo={setInfo} /></Suspense></div>
    <footer class="foot"><FilePath ws={ws} path={path} /><span class="grow" /><span class="num">{info}</span></footer>
  </>;
}

function TextFile({ ws, path }: { ws: Workspace; path: string }) {
  const key = docKey(ws.hostId, path);
  const doc = docs.value[key];
  const [version, refresh] = useState(0);
  const [against, setAgainst] = useState<Hunk[] | null>(null);
  const edited = useMemo(() => debounce(() => refresh((v) => v + 1), 100), []);
  useEffect(() => () => edited.cancel(), [edited]);

  useEffect(() => {
    if (docs.peek()[key]?.status === "ready") void checkDoc(key);
    else if (docs.peek()[key]?.status === "error") void reloadDoc(key);
    else openDoc(ws.hostId, path);
  }, [key, ws.host.clientId]);

  // Agents edit the same files. The daemon says when something in the
  // file's directory changed, and the file on screen is then looked at again.
  useEffect(() => {
    const dir = parent(path, ws.host.os);
    if (dir === null) return;
    const name = baseName(path);
    const sameName = ws.host.os === "linux" ? (n: string) => n === name : (n: string) => n.toLowerCase() === name.toLowerCase();
    return watch(ws.hostId, dir, (names) => {
      if (names === null || names.some(sameName)) void checkDoc(key);
    });
  }, [key]);
  // Asked again when git says so, or when what is on the disk is new here.
  const status = gitStatus.value[ws.key];
  useEffect(() => { if (status && doc?.status === "ready" && !doc.unreadable) void readEdits(ws, path).catch(() => {}); }, [status, key, doc?.version]);
  useEffect(() => { if (!doc?.conflict) setAgainst(null); }, [doc?.conflict]);

  const viewer = viewerOf(path);
  const mode = modeOf(key, path);
  const preview = !!viewer && mode !== "source";
  const prose = viewer?.id === "markdown";
  const text = useMemo(() => (preview || prose ? currentText(key) : ""), [preview, prose, version, key, doc?.revision, mode]);

  const foot = (...rest: ComponentChildren[]) => <footer class="foot"><FilePath ws={ws} path={path} />{rest}</footer>;
  if (!doc || doc.status === "loading") return <><div class="body" />{foot()}</>;
  if (doc.status === "error" || doc.unreadable) return <>
    <div class="body"><div class="blank">
      <Icon name="file" size={22} />
      <span>{doc.status === "error" ? doc.error : doc.unreadable === "large" ? t("The file is too large to open (over 4 MB).", "파일이 너무 커서 열 수 없습니다(4MB 초과).") : t("This isn't a text file.", "텍스트 파일이 아닙니다.")}</span>
      <div class="acts"><button type="button" class="btn quiet s" onClick={() => void closeFileTab(ws, path)}>{t("Close tab", "탭 닫기")}</button>
        <button type="button" class="btn s" onClick={() => void reloadDoc(key)}><Icon name="rotate-cw" size={14} />{t("Read again", "다시 읽기")}</button></div>
    </div></div>
    {foot()}
  </>;

  const showDisk = async () => {
    if (against) return setAgainst(null);
    try {
      const file = await readFile(ws.hostId, path);
      if (file === "large") return report(t("The file on disk is too large to compare.", "디스크의 파일이 너무 커서 비교할 수 없습니다."));
      setAgainst(compare(new TextDecoder().decode(file.bytes).replace(/\r\n/g, "\n"), currentText(key)));
    } catch (error) { report(error); }
  };
  const outline = !!panels.value.right && rightView.value === "files" && outlineOpen.value;
  const info = cursorInfo.value.key === key ? cursorInfo.value : undefined;
  return <>
    {doc.conflict && <div class="strip warn file-strip" role="status">
      <Icon name="triangle-alert" size={17} />
      <span class="grow">{doc.missing ? t(`${baseName(path)} was deleted from the disk`, `디스크에서 ${baseName(path)} 파일이 삭제되었습니다`)
        : t(`Another program changed ${baseName(path)}`, "다른 프로그램이 " + josa(baseName(path), "을", "를") + " 변경했습니다")}</span>
      {doc.missing ? <button type="button" class="btn s" onClick={() => void saveDoc(key, true)}>{t("Save it again", "다시 저장")}</button> : <>
        <button type="button" class="btn s" aria-pressed={!!against} onClick={() => void showDisk()}><Icon name="file-diff" size={14} />{against ? t("Back to editing", "편집으로 돌아가기") : t("Compare", "비교")}</button>
        <button type="button" class="btn line s" onClick={() => void reloadDoc(key)}>{t("Load the disk's version", "디스크 버전 불러오기")}</button>
        <button type="button" class="btn line s" onClick={() => void saveDoc(key, true)}>{t("Save mine", "내 버전으로 저장")}</button></>}
    </div>}
    <div class={classes("body", !against && mode === "split" && viewer && "dual")}>
      <Suspense fallback={null}>
        {against ? <DiffView hunks={against} path={path} /> : <>
          {(!viewer || mode !== "preview") && <CodeEditor docKey={key} wrap={prose} onEdit={preview || prose ? edited : undefined} />}
          {preview && <div class="viewer"><TextViewer viewer={viewer} workspace={ws} path={path} text={text} onEdit={edited} /></div>}
        </>}
      </Suspense>
    </div>
    {foot(
      prose && <span key="n" class="num extra">{t(`${letters(text)} characters`, `${letters(text)}자`)}</span>,
      <span key="g" class="grow" />,
      info && mode !== "preview" && <span key="c" class="num">{info.line}:{info.column}</span>,
      info?.language && !viewer && <span key="l" class="extra">{info.language}</span>,
      <span key="t" class="tools">
        {mode !== "preview" && <button type="button" class="ib s" aria-label={t("Find in the file", "파일에서 찾기")} title={t("Find in the file (Ctrl+F)", "파일에서 찾기 (Ctrl+F)")} onClick={() => editorSearch.get(key)?.()}><Icon name="search" size={15} /></button>}
        {prose && mode !== "source" && <button type="button" class="ib s" aria-label={t("Contents", "목차")} title={t("Contents", "목차")} aria-pressed={outline}
          onClick={() => { outlineOpen.value = !outline; if (!outline) showRight("files"); }}><Icon name="list-tree" size={15} /></button>}
        {viewer && (["preview", "source", "split"] as ViewMode[]).map((m) => <button key={m} type="button" class="ib s" aria-label={MODE_LABEL[m]()} title={MODE_LABEL[m]()} aria-pressed={mode === m}
          onClick={() => changeMode(key, m)}><Icon name={MODE_ICON[m]} size={15} /></button>)}
      </span>,
    )}
  </>;
}
