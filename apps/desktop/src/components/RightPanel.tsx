// The right panel: the task's files, a search through them, and what git says
// has changed.

import { useEffect, useState } from "preact/hooks";

import { docKey, saved } from "../lib/docs.ts";
import { activeHeading, outlines } from "../lib/docViews.ts";
import { t } from "../lib/i18n.ts";
import { current, frontTab, gitStatus, onQuiet, refreshGit, rightView, sessions, type RightView } from "../lib/store.ts";
import { focusField, isMarkdown, modeOf, outlineHeight, outlineOpen, panels, rightWidth, showRight } from "../lib/ui.ts";
import { classes } from "../lib/util.ts";
import { Changes } from "./Changes.tsx";
import { ResizeHandle } from "./Chrome.tsx";
import { Files } from "./Files.tsx";
import { Icon, type IconName } from "./Icons.tsx";
import { Search } from "./Search.tsx";

/** The headings of the document on screen. */
function Outline({ file }: { file: string }) {
  const [room, setRoom] = useState(window.innerHeight);
  useEffect(() => {
    const resize = () => setRoom(window.innerHeight);
    window.addEventListener("resize", resize);
    return () => window.removeEventListener("resize", resize);
  }, []);
  const headings = outlines.value[file] ?? [];
  if (!headings.length) return null;
  const level = Math.min(...headings.map((h) => h.level));
  const max = Math.max(140, room - 320);
  const height = Math.min(max, outlineHeight.value);
  return <section class="outline" style={{ maxHeight: height + "px" }}>
    <ResizeHandle vertical reverse min={110} max={max} reset={220} label={t("Contents height", "목차 높이")} value={height} change={(v) => (outlineHeight.value = v)} />
    <div class="heading"><span class="grow">{t("Contents", "목차")}<span class="num">{headings.length}</span></span>
      <button type="button" class="ib" aria-label={t("Close contents", "목차 닫기")} title={t("Close contents", "목차 닫기")} onClick={() => (outlineOpen.value = false)}><Icon name="x" size={15} color="var(--dim)" /></button></div>
    <div class="scroll">{headings.map((heading) => (
      <button key={heading.id} type="button" title={heading.text} class={classes("node", heading.id === activeHeading.value[file] && "on")} style={{ paddingLeft: 10 + (heading.level - level) * 14 + "px" }}
        onClick={() => heading.element.scrollIntoView({ block: "start" })}><span class="cut">{heading.text}</span></button>
    ))}</div>
  </section>;
}

const VIEWS: { id: RightView; label: () => string; icon: IconName; keys: string }[] = [
  { id: "files", label: () => t("Files", "파일"), icon: "files", keys: "Ctrl+P" },
  { id: "search", label: () => t("Search", "검색"), icon: "search", keys: "Ctrl+Shift+F" },
  { id: "git", label: () => t("Changes", "변경 사항"), icon: "file-diff", keys: "Ctrl+Shift+G" },
];

export function RightPanel() {
  const ws = current.value;
  const view = rightView.value;
  const key = ws?.key ?? "";
  const front = frontTab.value;
  const file = ws && front?.path && isMarkdown(front.path) ? docKey(ws.hostId, front.path) : "";
  const outline = file && outlineOpen.value && modeOf(file, front!.path) !== "source";
  const count = gitStatus.value[key]?.files.length;

  useEffect(() => {
    if (!ws) return;
    const ask = () => { if (document.hasFocus()) void refreshGit(ws, true); };
    void refreshGit(ws, true);
    // Files change while a session here is busy. Otherwise mostly in another
    // window, and coming back from that asks at once.
    let skipped = 0;
    const timer = window.setInterval(() => {
      const busy = sessions.peek()[ws.hostId]?.some((s) => s.worktree === ws.path && s.activity === "busy");
      if (!busy && ++skipped < 3) return;
      skipped = 0;
      ask();
    }, 10000);
    window.addEventListener("focus", ask);
    const stopQuiet = onQuiet((hostId, session) => {
      if (hostId === ws.hostId && session.worktree === ws.path) void refreshGit(ws);
    });
    const stopSaved = saved.subscribe(() => void refreshGit(ws, true));
    return () => {
      window.clearInterval(timer);
      window.removeEventListener("focus", ask);
      stopQuiet();
      stopSaved();
    };
  }, [key]);

  const choose = (id: RightView) => {
    showRight(id);
    if (id === "search") focusField("content-query");
  };
  if (!ws) return null;
  return (
    <aside class="right" aria-label={t("Files and changes", "파일과 변경 사항")} style={{ width: panels.value.right + "px" }}>
      <div class="bar" data-tauri-drag-region="">
        <div class="views">{VIEWS.map((v) => {
          const on = view === v.id;
          return <button key={v.id} type="button" class={classes("view-tab", on && "front")} aria-label={v.label()} aria-pressed={on} title={`${v.label()} (${v.keys})`} onClick={() => choose(v.id)}>
            <Icon name={v.icon} />{v.id === "git" && !!count && <span class="num">{count}</span>}</button>;
        })}</div>
      </div>
      {view === "files" && <Files key={key} ws={ws} />}
      {view === "files" && outline && <Outline file={file} />}
      {view === "search" && <Search key={key} ws={ws} />}
      {view === "git" && <Changes key={key} ws={ws} />}
      <ResizeHandle label={t("Right panel width", "오른쪽 패널 너비")} reverse min={260} max={560} reset={324} value={panels.value.right} change={(v) => (rightWidth.value = v)} />
    </aside>
  );
}
