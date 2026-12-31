// The middle of the window: tabs, and under them a sheet with what the front
// one shows. There can be up to four such groups, two beside each other and two
// below, and a terminal under those on the left.

import { signal } from "@preact/signals";
import type { Session } from "@worky/protocol";
import type { ComponentChildren } from "preact";
import { lazy, Suspense } from "preact/compat";
import { useEffect, useRef, useState } from "preact/hooks";

import { isShell, labelOf, STATUS_LABEL, statusOf, type Status } from "../lib/agents.ts";
import { handBack, isReadable, opensView, showsView, uncover } from "../lib/agentView.ts";
import { totals, sides } from "../lib/changes.ts";
import { docKey, docs, saveAll, saveDoc, saved, unsavedKeys } from "../lib/docs.ts";
import { terminals } from "../lib/docViews.ts";
import { dragged, startDrag, type Dragged } from "../lib/drag.ts";
import { workerTasks } from "../lib/family.ts";
import { josa, many, t } from "../lib/i18n.ts";
import { fresh, installed, offered, startsWith } from "../lib/launch.ts";
import { edgeAt, inRoom, isLow, isRight, lowOf, PANES, paneOf, type Edge, type Pane } from "../lib/layout.ts";
import { baseName, samePath, tilde } from "../lib/paths.ts";
import { openSettings } from "../lib/preferences.ts";
import {
  agentOf, allWorkspaces, apart, ask, blank, clientOf, closeReview, closeSession, current, dropAt, frontTab, gitStatus, hideDock, isAway, mergePanes, moveTab, now, onQuiet, openFile, panes,
  reconnectHost, refreshGit, report, restartSession, reviewFile, reviews, seen, select, sessions, showDock, showTab, startLauncher, startSession, tabs, takesKeys, titleOf,
  type Tab, type Workspace,
} from "../lib/store.ts";
import { leftRows, nativeWindow, panels, rightRows, splitRatio, terminalHeight, toggleLeft, toggleRight } from "../lib/ui.ts";
import { classes, lasting } from "../lib/util.ts";
import { LimitStrip, SessionAccount } from "./Accounts.tsx";
import { AgentTools } from "./AgentTools.tsx";
import { ResizeHandle } from "./Chrome.tsx";
import { closeFileTab, FileView } from "./FileView.tsx";
import { hostName } from "./Form.tsx";
import { Opening } from "./Greeting.tsx";
import { Home, TaskStart } from "./Home.tsx";
import { openLaunch } from "./Options.tsx";
import { AgentMark, FileMark, Icon, StateMark, type IconName } from "./Icons.tsx";
import { openMenu, type MenuItem } from "./Menu.tsx";
import { Asked } from "./Questions.tsx";
import { named, NameField, renaming } from "./Rename.tsx";
import { taskMenu } from "./Sidebar.tsx";

const TerminalView = lazy(async () => ({ default: (await import("./TerminalView.tsx")).TerminalView }));
const AgentView = lazy(async () => ({ default: (await import("./AgentView.tsx")).AgentView }));
const Review = lazy(async () => ({ default: (await import("./Review.tsx")).Review }));

const small = (name: IconName) => <Icon name={name} size={15} />;

// Docking a shell moves it out of the tab strip. The PTY stays in workyd.
const creatingTerminal = signal(false);
export async function toggleTerminal(ws: Workspace, create = false) {
  if (creatingTerminal.peek()) return;
  if (!create && panes.value.dock) {
    hideDock(ws);
    return;
  }
  if (!create && showDock(ws)) return;
  const shell = !create && ws.sessions.find((s) => isShell(s) && s.status === "running");
  if (shell) {
    moveTab(ws, "s:" + shell.id, "dock");
    return;
  }
  creatingTerminal.value = true;
  try {
    await startSession(ws, undefined, "dock");
  } finally {
    creatingTerminal.value = false;
  }
}

/** Has a terminal in sight, and runs nothing in it. */
export async function openTerminal(ws: Workspace): Promise<void> {
  if (!panes.peek().dock) await toggleTerminal(ws);
  const { dock } = panes.peek();
  // It is drawn a moment later, and takes the focus by itself then.
  if (dock?.session) terminals.get(dock.session.id)?.focus();
}

function runAgain(ws: Workspace, session: Session, resume = false): void {
  terminals.get(session.id)?.prepare();
  restartSession(ws.hostId, session.id, resume).catch(report);
  terminals.get(session.id)?.focus();
}

/** Wakes an agent that sleeps once somebody looks at it, and not only passes
 * by. Returns whether it is on its way. */
function useWaking(ws: Workspace, session: Session): boolean {
  const asleep = !!session.asleep && ws.host.ready;
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    setFailed(false);
    if (!asleep) return;
    let timer = 0;
    const look = () => {
      window.clearTimeout(timer);
      if (!document.hidden) timer = window.setTimeout(() => {
        terminals.get(session.id)?.prepare();
        restartSession(ws.hostId, session.id, true).catch((error) => { setFailed(true); report(error); });
      }, 300);
    };
    look();
    document.addEventListener("visibilitychange", look);
    return () => { window.clearTimeout(timer); document.removeEventListener("visibilitychange", look); };
  }, [asleep, session.id]);
  return asleep && !failed;
}

function launchItems(ws: Workspace, target: Pane, button: HTMLElement): (MenuItem | null)[] {
  return [
    ...offered(ws.host).map((launcher) => {
      const ready = installed(ws.host, launcher.id);
      return {
        label: launcher.label, icon: <AgentMark kind={launcher.kind} size={15} />,
        disabled: !ws.host.ready,
        hint: ready ? startsWith(ws.host, launcher.id) : t("Not installed", "설치되지 않음"),
        onPick: () => ready ? void startLauncher(ws, launcher.id, target) : openSettings("agents", { hostId: ws.hostId, provider: launcher.id }),
      };
    }),
    null,
    { label: t("Open with options…", "옵션 바꿔서 열기…"), icon: small("sliders-horizontal"), disabled: !ws.host.ready, onPick: () => openLaunch(ws, button, target) },
    ...(ws.sessions.length || tabs.value.length ? [{ label: t("New request", "새 요청"), icon: small("arrow-up"), disabled: !ws.host.ready, onPick: () => { blank.value = fresh.value = ws.key; } }] : []),
    { label: panes.value.dock ? t("New terminal below", "아래에 새 터미널") : t("Terminal below", "아래에 터미널 열기"), icon: small("panel-bottom"), hint: "Ctrl `",
      disabled: !ws.host.ready, onPick: () => void toggleTerminal(ws, !!panes.value.dock) },
  ];
}

export async function closeTab(ws: Workspace, tab: Tab) {
  if (tab.kind === "review") return closeReview(ws);
  if (tab.path) return closeFileTab(ws, tab.path);
  const session = tab.session!;
  if (session.status === "running" && !(await ask(t("End the session?", "세션을 종료할까요?"), t("End", "종료"),
    isShell(session) ? t("What runs in it stops too.", "실행 중인 프로그램도 함께 끝납니다.") : t(`${agentOf(session).name} in it stops too.`, `실행 중인 ${agentOf(session).name}도 함께 끝납니다.`)))) return;
  const below = panes.peek().docks.some((other) => other.id === tab.id);
  await closeSession(ws.hostId, session.id);
  // The keys went to it. Now they go to the one that is in front, or to the next one below.
  const next = frontTab.peek()?.session;
  if (!below && next && next.id !== session.id && document.activeElement === document.body) terminals.get(next.id)?.focus();
}

function tabActions(ws: Workspace, tab: Tab): (MenuItem | null)[] {
  const actions: (MenuItem | null)[] = [];
  if (tab.path) {
    const path = tab.path;
    const key = docKey(ws.hostId, path);
    actions.push(
      { label: t("Save", "저장"), hint: "Ctrl S", disabled: !docs.value[key]?.dirty, onPick: () => void saveDoc(key) },
      { label: t("Save all", "모두 저장"), hint: "Ctrl Shift S", disabled: !unsavedKeys().length, onPick: () => void saveAll() },
      { label: t("Copy path", "경로 복사"), icon: small("copy"), onPick: () => void navigator.clipboard.writeText(path).catch(report) },
    );
  }
  if (tab.session) {
    const session = tab.session;
    actions.push({ label: t("Rename", "이름 바꾸기"), icon: small("pencil"), onPick: () => { showTab(ws, tab.id); renaming.value = "session:" + session.id; } });
    if (session.status === "exited" && !session.asleep && !session.managed) actions.push({ label: t("Run again", "다시 실행"), icon: small("rotate-cw"), onPick: () => { showTab(ws, tab.id); runAgain(ws, session); } });
    if (isShell(session)) actions.push({ label: t("Move to the terminal below", "아래 터미널로 옮기기"), icon: small("panel-bottom"), onPick: () => moveTab(ws, tab.id, "dock") });
  }
  const { groups } = panes.value;
  const pane = paneOf(groups, tab.id) ?? "main";
  const right = isRight(pane);
  const low = isLow(pane);
  // Below only where there is a group below already.
  const across: Pane = right ? (low && groups.mainLow.length ? "mainLow" : "main") : low && groups.sideLow.length ? "sideLow" : "side";
  if (right || groups.main.length + groups.mainLow.length > 1) actions.push({
    label: right ? t("Move to the left", "왼쪽으로 옮기기") : t("Split to the right", "오른쪽으로 분할"), icon: small("columns-2"), onPick: () => moveTab(ws, tab.id, across),
  });
  if (low || groups[pane].length > 1) actions.push({
    label: low ? t("Move up", "위로 옮기기") : t("Split below", "아래로 분할"), icon: small("rows-2"), onPick: () => moveTab(ws, tab.id, low ? (right ? "side" : "main") : lowOf(pane)),
  });
  actions.push(null, { label: tab.session ? t("End session", "세션 종료") : t("Close tab", "탭 닫기"), hint: "Ctrl W", icon: small("x"), onPick: () => void closeTab(ws, tab) });
  return actions;
}

/** The tab of what is dragged, if it has one. */
function tabOf(ws: Workspace, what: Dragged): string | undefined {
  return what.tab ?? tabs.value.find((tab) => tab.path && samePath(tab.path, what.path!, ws.host.os))?.id;
}

function take(event: DragEvent): void {
  event.preventDefault();
  event.dataTransfer!.dropEffect = "move";
}

interface Box { left: number; top: number; width: number; height: number }
/** The tabs of a group, and the room under its sheet. */
const BAR = 48;
const GAP = 8;

interface DropProps {
  ws: Workspace;
  /** Where the groups are that are shown. */
  boxes: [Pane, Box][];
  size: { width: number; height: number };
  mainWidth: number;
  /** The heights that the upper group gets when a column is split. */
  upper: Record<"main" | "side", number>;
  wide: boolean;
  tall: boolean;
}

/** Over what is open while something is dragged. It shows where that would go, and puts it there.
 * It also keeps the drag from a terminal or a page inside, which would take it. */
function DropZones({ ws, boxes, size, mainWidth, upper, wide, tall }: DropProps) {
  const [at, setAt] = useState<{ pane: Pane; edge?: Edge }>();
  const what = dragged.value;
  useEffect(() => { if (!what) setAt(undefined); }, [what]);
  if (!what || what.key !== ws.key) return null;
  const id = tabOf(ws, what);
  const { groups } = panes.value;
  const alone = !PANES.some((pane) => groups[pane].some((tab) => tab.id !== id));
  if (what.tab && alone) return null;
  // Where not all groups are in sight, what is dropped comes to the front.
  const hidden = PANES.filter((pane) => groups[pane].length).length > boxes.length;
  const spot = (event: DragEvent & { currentTarget: HTMLElement }, pane: Pane): typeof at => {
    const { x, y, width, height } = event.currentTarget.getBoundingClientRect();
    const own = !!id && groups[pane].some((tab) => tab.id === id);
    const single = own && groups[pane].length === 1;
    const can = { beside: wide && !groups.side.length, below: tall && !groups[lowOf(pane)].length && !single };
    const edge = alone || hidden ? undefined : edgeAt((event.clientX - x) / width, (event.clientY - y) / height, can, mainWidth / size.width);
    // It is there already.
    return !edge && what.tab && own && !hidden ? undefined : { pane, edge };
  };
  const box = (): Box => {
    const { left, top, width, height } = boxes.find(([pane]) => pane === at!.pane)![1];
    const above = upper[isRight(at!.pane) ? "side" : "main"];
    switch (at!.edge) {
      case "left": return { left: 0, top: BAR, width: mainWidth, height: size.height - BAR - GAP };
      case "right": return { left: mainWidth + GAP, top: BAR, width: size.width - mainWidth - GAP, height: size.height - BAR - GAP };
      case "top": return { left, top: BAR, width, height: above - BAR - GAP };
      case "bottom": return { left, top: above, width, height: size.height - above - GAP };
      default: return { left, top: top + BAR, width, height: height - BAR - GAP };
    }
  };
  const place = ({ left, top, width, height }: Box) => ({ left: left + "px", top: top + "px", width: width + "px", height: height + "px" });
  return (
    <div class="drop-zones" aria-hidden="true"><div class="drop-room">
      {boxes.map(([pane, { left, top, width, height }]) => <div key={pane} class="drop-target" style={place({ left, top: top + BAR, width, height: height - BAR - GAP })}
        onDragOver={(e) => { const to = spot(e, pane); setAt((now) => (now && to && now.pane === to.pane && now.edge === to.edge ? now : to)); if (to) take(e); }}
        onDragLeave={() => setAt(undefined)}
        onDrop={(e) => {
          const to = spot(e, pane);
          if (!to) return;
          e.preventDefault();
          if (!alone && !hidden) dropAt(ws, what, to.pane, { edge: to.edge });
          else if (what.path) openFile(ws, what.path);
          else showTab(ws, id!);
          dragged.value = null;
        }} />)}
      {at && <div class="drop-zone" style={place(box())} />}
    </div></div>
  );
}

function TabButton({ ws, tab, pane, front, slot }: { ws: Workspace; tab: Tab; pane: Pane; front: boolean; slot?: "before" | "after" }) {
  const session = tab.session;
  const state = session ? statusOf(session, seen.value[session.id] ?? 0) : "idle";
  const label = session ? labelOf(session) : tab.path ? baseName(tab.path) : t("Review", "변경 검토");
  const tip = session ? [titleOf(session), agentOf(session).name, STATUS_LABEL[state]()].join("\n") : tab.path ?? label;
  const dirty = tab.path && docs.value[docKey(ws.hostId, tab.path)]?.dirty;
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (front) ref.current?.scrollIntoView({ block: "nearest", inline: "nearest" });
  }, [front, pane]);
  const close = () => void closeTab(ws, tab);
  const id = "session:" + session?.id;
  const editing = !!session && renaming.value === id;
  const mark = session ? <AgentMark kind={agentOf(session)} size={15} /> : tab.path ? <FileMark path={tab.path} /> : <Icon name="file-diff" size={15} color="var(--mint)" />;
  return (
    <div ref={ref} class={classes("tab", front && "front", slot && "slot-" + slot)} draggable={!editing} onDragStart={(e) => startDrag(e, { key: ws.key, tab: tab.id })}
      onContextMenu={(e) => openMenu(e, tabActions(ws, tab))}
      onAuxClick={(e) => { if (e.button === 1) { e.preventDefault(); close(); } }}>
      {editing ? <div class="tab-main">{mark}<NameField id={id} value={label} save={(name) => clientOf(ws.hostId).request("session.rename", { sessionId: session.id, name })} /></div>
      : <button type="button" class="tab-main" {...named(id)} aria-pressed={front} title={tip} onClick={() => showTab(ws, tab.id)}>
        {mark}
        <span class="cut">{label}</span>
        {!front && session && !isShell(session) && <StateMark status={state} size={12} />}
      </button>}
      {(front || dirty) && <button type="button" class={classes("tab-close", !!dirty && "dirty")} aria-label={dirty ? t(`${label}, not saved`, `${label} 저장하지 않음`) : t(`Close ${label}`, `${label} 닫기`)}
        title={dirty ? t("Not saved", "저장하지 않음") : t("Close (Ctrl+W)", "닫기 (Ctrl+W)")} onClick={close}><i /><Icon name="x" size={13} /></button>}
    </div>
  );
}

function TabBar({ ws, group, pane, front, last }: { ws: Workspace; group: Tab[]; pane: Pane; front?: Tab; last: boolean }) {
  const split = PANES.some((other) => other !== "main" && panes.value.groups[other].length > 0);
  // Only what is at the top of the window moves it.
  const grip = isLow(pane) ? undefined : "";
  const more = (event: MouseEvent) => openMenu(event.currentTarget as Element, [
    { label: panes.value.dock ? t("Hide the terminal", "아래 터미널 접기") : t("Terminal below", "아래에 터미널 열기"), icon: small("panel-bottom"), hint: "Ctrl `", disabled: !ws.host.ready, onPick: () => void toggleTerminal(ws) },
    { label: panels.value.right ? t("Hide the right panel", "오른쪽 패널 접기") : t("Show the right panel", "오른쪽 패널 열기"), icon: small("panel-right"), hint: "Ctrl Alt B", onPick: toggleRight },
    null,
    ...taskMenu(ws),
  ]);
  const canSplit = split || group.length > 1;
  // Where among the tabs something that is dragged would go.
  const [slot, setSlot] = useState<number>();
  const what = dragged.value?.key === ws.key ? dragged.value : undefined;
  const slotAt = (event: DragEvent & { currentTarget: HTMLElement }) => {
    const over = (event.target as Element).closest(".tab");
    const at = over ? [...event.currentTarget.querySelectorAll(".tab")].indexOf(over) : -1;
    if (at < 0) return group.length;
    const { x, width } = over!.getBoundingClientRect();
    return event.clientX < x + width / 2 ? at : at + 1;
  };
  const from = what && group.findIndex((tab) => tab.id === tabOf(ws, what));
  // Beside itself nothing would change.
  const shown = what && slot !== undefined && (from! < 0 || slot !== from && slot !== from! + 1) ? slot : undefined;
  return (
    <div class="tabs" data-tauri-drag-region={grip}
      onDragOver={(e) => { if (what) { take(e); setSlot(slotAt(e)); } }}
      onDragLeave={(e) => { if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setSlot(undefined); }}
      onDrop={(e) => {
        if (!what) return;
        e.preventDefault();
        const to = slotAt(e);
        const before = group[to === from ? to + 1 : to]?.id ?? null;
        dropAt(ws, what, pane, { before });
        setSlot(undefined);
        dragged.value = null;
      }}>
      <div class="tabs-list" onWheel={(e) => { if (Math.abs(e.deltaY) > Math.abs(e.deltaX)) e.currentTarget.scrollLeft += e.deltaY; }}>
        {group.map((tab, i) => <TabButton ws={ws} tab={tab} front={tab.id === front?.id} pane={pane} key={tab.id}
          slot={shown === i ? "before" : shown === group.length && i === shown - 1 ? "after" : undefined} />)}
      </div>
      <button type="button" class="ib tab-add" aria-label={t("New tab", "새 탭")} title={t("New tab (Ctrl+T)", "새 탭 (Ctrl+T)")} onClick={(e) => openMenu(e.currentTarget, launchItems(ws, pane, e.currentTarget))}><Icon name="plus" size={15} /></button>
      <div class={grip === undefined ? "grow" : "grow drag"} data-tauri-drag-region={grip} />
      <AgentTools host={ws.host} session={front?.session} />
      {last && <>
        <button type="button" class="ib" title={split ? t("One group again", "분할 합치기") : t("Split to the right", "오른쪽으로 분할")} aria-label={split ? t("One group again", "분할 합치기") : t("Split to the right", "오른쪽으로 분할")} aria-pressed={split} disabled={!canSplit}
          onClick={() => split ? mergePanes(ws) : front && moveTab(ws, front.id, "side")}><Icon name="columns-2" /></button>
        <button type="button" class="ib" title={t("Task menu", "작업 메뉴")} aria-label={t("Task menu", "작업 메뉴")} onClick={more}><Icon name="ellipsis" /></button>
        {!panels.value.right && <button type="button" class="ib" title={t("Show the right panel (Ctrl+Alt+B)", "오른쪽 패널 열기 (Ctrl+Alt+B)")} aria-label={t("Show the right panel", "오른쪽 패널 열기")} onClick={toggleRight}><Icon name="panel-right" /></button>}
        {!!panels.value.right && <span class="bar-rule" />}
      </>}
    </div>
  );
}

/** Stands in for the sidebar while it is closed. */
function Crumbs({ ws }: { ws: Workspace | null }) {
  return (
    <div class="crumbs">
      <button type="button" class="ib" title={t("Show the sidebar (Ctrl+B)", "사이드바 열기 (Ctrl+B)")} aria-label={t("Show the sidebar", "사이드바 열기")} onClick={() => toggleLeft(true)}><Icon name="panel-left" /></button>
      {ws && <button type="button" class="crumb" title={[ws.project.name, ws.title, ws.branch].join("\n")}
        onClick={(e) => openMenu(e.currentTarget, allWorkspaces.value.filter((w) => w.key === ws.key || !workerTasks.value.has(w.key) && !apart(w) && !isAway(w)).map((w) => ({
          label: w.title, hint: w.project.name, checked: w.key === ws.key, icon: w.agent ? <AgentMark kind={agentOf(w.agent)} size={15} /> : <Icon name="git-branch" size={15} color="var(--dim)" />, onPick: () => select(w),
        })))}><span class="cut">{ws.project.name}</span><Icon name="chevrons-up-down" size={13} color="var(--dim)" /></button>}
    </div>
  );
}

const DOING: Record<Status, () => string> = {
  wait: () => t("Waiting for you", "입력 대기 중"),
  run: () => t("Running", "실행 중"),
  done: () => t("Done", "완료"),
  idle: () => "",
};

/** Opens the review at the first change that is not staged. */
export function openReview(ws: Workspace): void {
  const { staged, changed } = sides(gitStatus.peek()[ws.key]);
  const kept = reviews.peek()[ws.key];
  const still = kept && (kept.staged ? staged : changed).some((f) => f.path === kept.file);
  const first = changed[0] ?? staged[0];
  if (still) reviewFile(ws, kept.file, kept.staged);
  else if (first) reviewFile(ws, first.path, !changed.length);
}

function SessionFoot({ ws, session }: { ws: Workspace; session: Session }) {
  const state = isShell(session) && !session.state ? "idle" : statusOf(session, seen.value[session.id] ?? 0);
  const { files, added, removed } = totals(gitStatus.value[ws.key]);
  const age = lasting(session.stateAt ?? session.activityAt, now.value);
  const borrowed = session.status === "running" && session.sizeOwner !== null && session.sizeOwner !== ws.host.clientId;
  return (
    <footer class="foot">
      {state !== "idle" && session.status === "running" && ws.host.ready && <span class="doing"><StateMark status={state} />{DOING[state]()}{age && <span class="num">{age}</span>}</span>}
      <SessionAccount ws={ws} session={session} />
      <span class="cut" title={session.cwd}>{tilde(session.cwd, ws.host.home, ws.host.os)}</span>
      {borrowed && <span class="cut extra" title={t("Type here to use this window's size.", "여기에 입력하면 이 창의 크기로 바뀝니다.")}>{t("Sized for another window", "다른 창의 크기로 표시 중")}</span>}
      <span class="grow" />
      {!!files && <button type="button" class="changed" title={t("Review the changes (F7)", "변경 사항 검토 (F7)")} onClick={() => openReview(ws)}>
        {many(files, "changed file", "changed files", "변경된 파일 #개")}
        <span class="delta">{!!added && <span class="plus">+{added}</span>}{!!removed && <span class="minus">−{removed}</span>}</span><Icon name="arrow-right" size={14} color="var(--muted)" /></button>}
    </footer>
  );
}

function SessionStrips({ ws, session }: { ws: Workspace; session: Session }) {
  const host = ws.host;
  const waking = useWaking(ws, session);
  if (host.state !== "open") return (
    <div class="strip warn in-sheet" role="status"><Icon name="unplug" size={17} />
      <span class="grow">{host.state === "connecting" && !host.detail ? t(`Connecting to ${hostName(host)}…`, `${hostName(host)}에 연결하는 중…`) : t(`The connection to ${hostName(host)} was lost`, josa(hostName(host), "과의", "와의") + " 연결이 끊겼습니다")}</span>
      <button type="button" class="btn s" onClick={() => reconnectHost(host.config.id)}>{t("Reconnect", "다시 연결")}</button></div>
  );
  if (waking) return null;
  if (session.status !== "exited") return session.limited ? <LimitStrip ws={ws} session={session} /> : null;
  return (
    <div class="strip in-sheet" role="status"><Icon name="circle-stop" size={17} color="var(--muted)" />
      <span class="grow">{t("Session ended", "세션 종료됨")}{session.exitCode !== null && <span class="aside"> · {t(`code ${session.exitCode}`, `코드 ${session.exitCode}`)}</span>}</span>
      <button type="button" class="btn quiet s" onClick={() => void closeSession(ws.hostId, session.id)}>{t("Close tab", "탭 닫기")}</button>
      {!session.managed && <button type="button" class="btn s restart" onClick={() => runAgain(ws, session, !!session.conversation)}><Icon name="rotate-cw" size={14} />{session.conversation ? t("Continue", "이어서 실행") : t("Run again", "다시 실행")}</button>}</div>
  );
}

/** The terminal of a session, with what is to say about it. */
function SessionTerminal({ ws, session, children }: { ws: Workspace; session: Session; children?: ComponentChildren }) {
  const { host } = ws;
  // The agent holds back a question that the app could show, and here only the terminal can.
  const asks = isReadable(host, session) && (session.state === "waiting" || !!session.agents?.some((agent) => agent.waiting));
  useEffect(() => { if (asks && host.ready) handBack(host, session); }, [asks, session.stateAt, host.ready]);
  // The terminal is there from the start, as the agent asks it for its size and the
  // like. Until the conversation can be drawn nobody has to see it, or types into it.
  const covered = opensView(host, session);
  return <>
    <div class="body"><div class="under" inert={covered}><Suspense fallback={null}><TerminalView key={session.id} host={host} session={session} takes={() => !covered && takesKeys(session.id)} /></Suspense></div>
      {covered && <Opening key={session.id} name={agentOf(session).name} uncover={() => { uncover(session); requestAnimationFrame(() => terminals.get(session.id)?.focus()); }} />}</div>
    <SessionStrips ws={ws} session={session} />
    {children}
    <SessionFoot ws={ws} session={session} />
  </>;
}

function TerminalDock({ ws, session, available }: { ws: Workspace; session: Session; available: number }) {
  const [expanded, setExpanded] = useState(false);
  const max = Math.max(140, available - 220);
  const height = expanded ? max : Math.min(max, terminalHeight.value);
  return (
    <section class="sheet dock" style={{ height: height + "px" }} aria-label={t("Terminal below", "아래 터미널")}>
      <ResizeHandle label={t("Terminal height", "터미널 높이")} vertical reverse value={height} min={140} max={max} reset={236} change={(v) => { setExpanded(false); terminalHeight.value = v; }} />
      <div class="dock-bar">
        <div class="tabs-list">{panes.value.docks.map((tab) => { const s = tab.session!; const front = s.id === session.id; return (
          <div key={s.id} class={classes("tab", front && "front")} onContextMenu={(e) => openMenu(e, [
            { label: t("Move to a tab", "탭으로 옮기기"), icon: small("arrow-up"), onPick: () => moveTab(ws, tab.id, "main") },
            { label: t("End session", "세션 종료"), icon: small("x"), onPick: () => void closeTab(ws, tab) },
          ])}>
            <button type="button" class="tab-main" aria-pressed={front} title={titleOf(s)} onClick={() => moveTab(ws, tab.id, "dock")}>
              <AgentMark kind={agentOf(s)} size={15} /><span class="cut">{labelOf(s)}</span></button>
            {front && <button type="button" class="tab-close" aria-label={t(`Close ${labelOf(s)}`, `${labelOf(s)} 닫기`)} title={t("End session", "세션 종료")} onClick={() => void closeTab(ws, tab)}><Icon name="x" size={13} /></button>}
          </div>); })}</div>
        <button type="button" class="ib" title={t("New terminal", "새 터미널")} aria-label={t("New terminal", "새 터미널")} disabled={creatingTerminal.value} onClick={() => void toggleTerminal(ws, true)}><Icon name="plus" size={15} /></button>
        <span class="grow" />
        <button type="button" class="ib" aria-label={expanded ? t("Make it smaller", "원래 크기로") : t("Make it larger", "크게 보기")} title={expanded ? t("Make it smaller", "원래 크기로") : t("Make it larger", "크게 보기")} onClick={() => setExpanded(!expanded)}><Icon name={expanded ? "minimize-2" : "maximize-2"} size={14} /></button>
        <button type="button" class="ib" aria-label={t("Hide the terminal", "터미널 접기")} title={t("Hide the terminal (Ctrl+`)", "터미널 접기 (Ctrl+`)")} onClick={() => hideDock(ws)}><Icon name="x" size={15} /></button>
      </div>
      <div class="body"><Suspense fallback={null}><TerminalView key={session.id} host={ws.host} session={session} takes={() => takesKeys(session.id)} /></Suspense></div>
      <SessionStrips ws={ws} session={session} />
    </section>
  );
}

interface GroupProps {
  ws: Workspace | null;
  pane: Pane;
  group: Tab[];
  front?: Tab;
  /** Its height, where another one is below it. */
  height?: number;
  available: number;
  last: boolean;
  dock?: Session;
}

function TabGroup({ ws, pane, group, front, height, available, last, dock }: GroupProps) {
  const activate = () => {
    if (ws && front && front.id !== frontTab.peek()?.id) showTab(ws, front.id);
  };
  const main = pane === "main";
  return (
    <section class={classes("group", pane)} style={height === undefined ? undefined : { flex: "none", height: height + "px" }}>
      <div class={classes("bar", last && nativeWindow && !(ws && panels.value.right) && "with-controls")} data-tauri-drag-region={isLow(pane) ? undefined : ""} onPointerDown={activate}>
        {!panels.value.left && main && <Crumbs ws={ws} />}
        {ws ? <TabBar ws={ws} group={group} pane={pane} front={front} last={last} /> : <div class="grow drag" data-tauri-drag-region="" />}
      </div>
      {front && ws ? <section class="sheet" onPointerDown={activate} onFocusIn={activate}>
        {front.session && (showsView(ws.host, front.session)
          ? <Suspense fallback={<div class="body" />}><AgentView key={front.session.id} ws={ws} session={front.session}>
            <SessionStrips ws={ws} session={front.session} />{main && <Asked ws={ws} />}</AgentView></Suspense>
          : <SessionTerminal ws={ws} session={front.session}>{main && <Asked ws={ws} />}</SessionTerminal>)}
        {front.path && <FileView key={front.id} ws={ws} path={front.path} />}
        {front.kind === "review" && <Suspense fallback={<div class="body" />}><Review key={ws.key} ws={ws} /></Suspense>}
        {main && !front.session && <Asked ws={ws} />}
      </section> : ws ? <TaskStart ws={ws} /> : <Home />}
      {dock && ws && <TerminalDock key={ws.key} ws={ws} session={dock} available={available} />}
    </section>
  );
}

/** Asks git again when the files of the open task can have changed. The tabs show
 * what it says as well, so this goes on without the panel on the right. */
function useGit(ws: Workspace | null): void {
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
  }, [ws?.key]);
}

/** The least width and height that have room for two groups. */
const SPLITS = 640;
const ROWS = 520;
/** The least of each. */
const NARROW = 310;
const LOW = 180;
/** The same for one that has the terminal under it. */
const LOW_AND_DOCK = 300;

export function Workbench() {
  const ws = current.value;
  useGit(ws);
  const root = useRef<HTMLElement>(null);
  const [size, setSize] = useState({ width: 0, height: 0 });
  useEffect(() => {
    const observer = new ResizeObserver(([entry]) => setSize({ width: entry!.contentRect.width, height: entry!.contentRect.height }));
    observer.observe(root.current!);
    return () => observer.disconnect();
  }, []);
  // Asked for something new, a task shows its empty line again. The tabs stay.
  const asking = !!ws && blank.value === ws.key;
  const wide = size.width >= SPLITS;
  const tall = size.height >= ROWS;
  const shown = inRoom(panes.value, wide, tall);
  const at = (pane: Pane) => shown.find((group) => group.pane === pane);
  const split = !!at("side");
  const mainWidth = Math.max(NARROW, Math.min(size.width - NARROW, Math.round(size.width * splitRatio.value)));
  const below = { main: panes.value.dock ? LOW_AND_DOCK : LOW, side: LOW };
  const heightOf = (ratio: number, below: number) => Math.max(LOW, Math.min(size.height - below, Math.round(size.height * ratio)));
  const upper = { main: heightOf(leftRows.value, below.main), side: heightOf(rightRows.value, below.side) };
  const boxes = shown.map(({ pane }): [Pane, Box] => {
    const column = isRight(pane) ? "side" : "main";
    const above = at(lowOf(pane)) ? upper[column] : size.height;
    return [pane, {
      left: column === "side" ? mainWidth + GAP : 0, width: !split ? size.width : column === "side" ? size.width - mainWidth - GAP : mainWidth,
      top: isLow(pane) ? above : 0, height: isLow(pane) ? size.height - above : above,
    }];
  });
  const column = (pane: "main" | "side") => {
    const low = at(lowOf(pane));
    const group = (one: NonNullable<typeof low>) => {
      const under = one.pane === lowOf(pane);
      const lowest = under || !low;
      return <TabGroup key={one.pane} ws={ws} pane={one.pane} group={one.tabs} front={asking && one.pane === "main" ? undefined : one.front} last={!under && (pane === "side" || !split)}
        height={lowest ? undefined : upper[pane]} available={under ? size.height - upper[pane] : size.height} dock={pane === "main" && lowest ? panes.value.dock?.session : undefined} />;
    };
    const rows = pane === "main" ? leftRows : rightRows;
    return <div class="column" key={pane} style={pane === "main" && split ? { flex: "none", width: mainWidth + "px" } : undefined}>
      {group(at(pane)!)}
      {low && <><div class="row-divider">
        <ResizeHandle vertical label={pane === "main" ? t("Height of the group at the top left", "왼쪽 위 그룹 높이") : t("Height of the group at the top right", "오른쪽 위 그룹 높이")} min={LOW} max={size.height - below[pane]} value={upper[pane]}
          reset={size.height * 0.5} change={(v) => (rows.value = v / size.height)} /></div>
        {group(low)}</>}
    </div>;
  };
  return (
    <main class="workbench" ref={root}>
      {column("main")}
      {split && <>
        <div class="divider">
          <ResizeHandle label={t("Width of the left group", "왼쪽 그룹 너비")} min={NARROW} max={size.width - NARROW} value={mainWidth}
            reset={size.width * 0.6} change={(v) => (splitRatio.value = v / size.width)} />
        </div>
        {column("side")}
      </>}
      {ws && <DropZones ws={ws} boxes={boxes} size={size} mainWidth={mainWidth} upper={upper} wide={wide} tall={tall} />}
    </main>
  );
}
