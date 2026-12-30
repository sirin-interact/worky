// The thin list over the input: the subagents, or the commands in the
// background. One of them can be opened for a look at its end, and that for the
// whole of it.

import type { AgentStep, AgentTask } from "@worky/protocol";
import { Fragment } from "preact";
import { useContext, useEffect, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";

import { Feed } from "../lib/agentFeed.ts";
import { asideOf, isRunning, rowsOf, taskWords, type Row } from "../lib/agentRows.ts";
import type { Dock } from "../lib/agentView.ts";
import { t } from "../lib/i18n.ts";
import { plain, sgrLines } from "../lib/sgr.ts";
import { clientOf, report, type Host } from "../lib/store.ts";
import { classes } from "../lib/util.ts";
import { Dotted, Spans, StageContext, TaskMark, useFollow, useNow } from "./AgentRows.tsx";
import { Icon } from "./Icons.tsx";

/** Has a conversation open for as long as this is on the screen. */
export function useFeed(host: Host, sessionId: string, agentId?: string, limit?: number): Feed {
  const client = clientOf(host.config.id);
  const feed = useMemo(() => new Feed(client, sessionId, agentId, limit), [client, sessionId, agentId, limit]);
  // Each connection has views of its own.
  useEffect(() => { if (host.ready) void feed.open(); }, [feed, host.clientId, host.ready]);
  useEffect(() => () => feed.close(), [feed]);
  return feed;
}

/** What the list has: those that run, and then the ones that ended last. */
export function listed(tasks: readonly AgentTask[], list: Dock["list"]): AgentTask[] {
  const mine = tasks.filter((task) => (list === "agents" ? task.type === "agent" : task.type !== "agent"));
  const byStart = (a: AgentTask, b: AgentTask) => a.startedAt.localeCompare(b.startedAt);
  return [...mine.filter(isRunning).sort(byStart), ...mine.filter((task) => !isRunning(task)).sort((a, b) => (b.endedAt ?? "").localeCompare(a.endedAt ?? "")).slice(0, 10)];
}

const KIND = { running: "on", done: "ok", failed: "no", waiting: "off", stopped: "off", refused: "off" } as const;
const firstLine = (step: AgentStep) => plain(step.text?.text ?? "").split("\n").map((line) => line.replace(/^[#>\s*-]+|\*\*|`/g, "").trim()).find(Boolean) ?? "";

function Did({ row }: { row: Row }) {
  const step = row.steps.at(-1);
  const now = useNow(step?.state === "running");
  if (!step) return null;
  if (step.kind === "tool") return <div><Dotted kind={KIND[step.state]} /><span>{step.tool!.name} {step.tool!.what}</span><small>{step.state === "running" ? "" : asideOf(step, now)}</small></div>;
  return <div><Dotted kind={step.kind === "thinking" ? "star" : step.kind === "error" ? "no" : "word"} /><span class="talk">{step.title || firstLine(step) || t("Thinking", "생각하는 중")}</span><small /></div>;
}

function AgentPeek({ host, sessionId, task }: { host: Host; sessionId: string; task: AgentTask }) {
  const feed = useFeed(host, sessionId, task.id, 20);
  const items = feed.items.value;
  const rows = useMemo(() => rowsOf(items).filter((row) => row.steps[0] && row.steps[0].kind !== "prompt").slice(-4), [items]);
  return <>{rows.map((row) => <Did key={row.key} row={row} />)}</>;
}

function CommandPeek({ task }: { task: AgentTask }) {
  const { feed } = useContext(StageContext);
  const follow = useFollow(feed, task.id, true, 4000);
  const lines = sgrLines((follow?.text.value ?? "").replace(/\n+$/, "")).slice(-4);
  return <>{lines.map((line, i) => <div class="raw" key={i}><span><Spans spans={line} /></span></div>)}</>;
}

function Item({ task, on, onOpen }: { task: AgentTask; on: boolean; onOpen: () => void }) {
  const now = useNow(isRunning(task));
  return <button type="button" class={classes("row", on && "on")} data-task={task.id} aria-expanded={on} title={task.title} onClick={onOpen}>
    <TaskMark task={task} /><span class="cut">{task.name && <span class="id">{task.name}</span>}{task.title}</span><small>{taskWords(task, now)}</small></button>;
}

export function DockList({ host, sessionId, tasks, dock, set, onLeave }: { host: Host; sessionId: string; tasks: readonly AgentTask[]; dock: Dock; set: (dock: Dock | undefined) => void; onLeave: () => void }) {
  const root = useRef<HTMLDivElement>(null);
  const list = listed(tasks, dock.list);
  // One that was opened can be over for long.
  const open = tasks.find((task) => task.id === dock.open);
  const rows = open && !list.includes(open) ? [...list, open] : list;
  useEffect(() => { root.current?.querySelector(".row.on")?.scrollIntoView({ block: "nearest" }); }, [dock.open]);
  return <div class="cli-dock scroll" ref={root} role="group" aria-label={dock.list === "agents" ? t("Agents", "에이전트") : t("Background commands", "백그라운드 명령")}
    onKeyDown={(e) => {
      const all = [...root.current!.querySelectorAll<HTMLElement>(".row")];
      const at = all.indexOf(document.activeElement as HTMLElement);
      if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); set(undefined); onLeave(); }
      else if (e.key === "ArrowDown" || e.key === "ArrowUp") { e.preventDefault(); all[(at + (e.key === "ArrowDown" ? 1 : all.length - 1)) % all.length]?.focus(); }
    }}>
    {rows.map((task) => {
      const on = task.id === dock.open;
      return <Fragment key={task.id}>
        <Item task={task} on={on} onOpen={() => set({ list: dock.list, open: on ? undefined : task.id })} />
        {on && !dock.whole && <div class="cli-peek">
          <div class="in"><span>{task.type === "agent" ? ">" : "$"} {plain(task.input?.text ?? task.title).split("\n")[0]}</span></div>
          {task.type === "agent" ? <AgentPeek host={host} sessionId={sessionId} task={task} /> : <CommandPeek task={task} />}
          <button type="button" class="ib" aria-label={t("Show all of it", "전체 보기")} title={t("Show all of it", "전체 보기")} onClick={() => set({ ...dock, whole: true })}><Icon name="maximize-2" size={12} /></button></div>}
      </Fragment>;
    })}
    {!rows.length && <p class="d">{dock.list === "agents" ? t("No agents", "에이전트 없음") : t("No commands", "실행한 명령 없음")}</p>}
  </div>;
}

/* ---- All of it ---- */

/** Over the conversation of a subagent, or the output of a command. */
export function WholeBar({ task, onBack }: { task: AgentTask; onBack: () => void }) {
  const now = useNow(isRunning(task));
  return <div class="cli-whole"><TaskMark task={task} /><span class="cut">{task.name && <span class="id">{task.name}</span>}{task.title}</span><span class="grow" /><span class="aside">{taskWords(task, now)}</span>
    <button type="button" class="ib s" aria-label={t("Back to the conversation", "대화로 돌아가기")} title={t("Back to the conversation (Esc)", "대화로 돌아가기 (Esc)")} onClick={onBack}><Icon name="minimize-2" size={14} /></button></div>;
}

const BLOCK = 200;
/** Some lines of a long output. The browser leaves out the ones that are not in sight. */
function Blocks({ text }: { text: string }) {
  const blocks = useMemo(() => {
    const lines = sgrLines(text.replace(/\n$/, ""));
    return Array.from({ length: Math.ceil(lines.length / BLOCK) }, (_, i) => lines.slice(i * BLOCK, (i + 1) * BLOCK));
  }, [text]);
  return <>{blocks.map((lines, i) => <pre key={i} style={{ containIntrinsicSize: `auto ${lines.length * 21}px` }}>{lines.map((line, j) => <div key={j}><Spans spans={line} /></div>)}</pre>)}</>;
}

/** The output of a command: its end as it goes on, or read from the start. */
export function WholeOutput({ task }: { task: AgentTask }) {
  const { feed, hostId, sessionId } = useContext(StageContext);
  const follow = useFollow(feed, task.id, true, 60_000);
  const box = useRef<HTMLDivElement>(null);
  const stick = useRef(true);
  const [read, setRead] = useState<{ parts: string[]; next?: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const text = follow?.text.value ?? "";
  useLayoutEffect(() => { if (stick.current && !read && box.current) box.current.scrollTop = box.current.scrollHeight; }, [text, read]);
  const load = async (ref: string) => {
    if (busy) return;
    setBusy(true);
    try {
      const got = await clientOf(hostId).request("agent.read", { sessionId, ref });
      setRead((now) => ({ parts: [...(now?.parts ?? []), got.text].slice(-4), next: got.next }));
    } catch (error) {
      report(error);
    }
    setBusy(false);
  };
  const start = follow?.more.value;
  return <div class="cli-flow out" ref={box} role="region" aria-label={task.title} tabIndex={0} onScroll={(e) => { const it = e.currentTarget; stick.current = it.scrollHeight - it.scrollTop - it.clientHeight < 24; }}>
    <p class="mono">$ {plain(task.input?.text ?? task.title)}</p>
    {read ? <><button type="button" class="cli-more" onClick={() => { stick.current = true; setRead(null); }}>{t("Back to the end", "끝으로 돌아가기")}</button>
      {read.parts.map((part, i) => <Blocks key={i} text={part} />)}
      {read.next && <button type="button" class="cli-more" disabled={busy} onClick={() => void load(read.next!)}>{t("More", "더 보기")}</button>}</>
      : <>{start && <button type="button" class="cli-more" disabled={busy} onClick={() => { stick.current = false; void load(start); }}>{t("From the start", "처음부터 보기")}</button>}
        <Blocks text={text} /></>}
  </div>;
}
