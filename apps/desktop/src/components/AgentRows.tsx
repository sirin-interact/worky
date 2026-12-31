// The lines of a conversation, in the manner of the agent's own program: what
// was said, and each tool with what went in and what came out.

import { signal } from "@preact/signals";
import type { AgentState, AgentStep, AgentTask, AgentText, AgentTool } from "@worky/protocol";
import { createContext, type ComponentChildren } from "preact";
import { memo } from "preact/compat";
import { useContext, useEffect, useMemo, useRef, useState } from "preact/hooks";

import type { Feed, Follow } from "../lib/agentFeed.ts";
import { saidOf, withoutPictures } from "../lib/agentFiles.ts";
import { agentsWords, asideOf, commonName, empty, hasMore, headOf, inColumns, isRunning, sameRow, taskOf, taskWords, took, type Row } from "../lib/agentRows.ts";
import { clockTime, span, tokens } from "../lib/agentWords.ts";
import { many, t } from "../lib/i18n.ts";
import { readPatch, signOf } from "../lib/patch.ts";
import { plain, sgrLines, type Span } from "../lib/sgr.ts";
import { clientOf, report } from "../lib/store.ts";
import { classes } from "../lib/util.ts";
import { FileChip, FilesContext, Pictures } from "./AgentFiles.tsx";
import { CopyButton } from "./Copy.tsx";
import { Icon } from "./Icons.tsx";
import { Talk, Words } from "./Talk.tsx";

/** What the lines of one conversation have in common. */
export interface Stage {
  hostId: string;
  sessionId: string;
  feed: Feed;
  /** Everything is shown, with times. */
  all: boolean;
  /** Which lines the user opened or folded. */
  folds: Map<string, boolean>;
  /** Keeps a line where it is while it is opened or folded. */
  hold: (element: Element) => void;
  /** Whether the user has gone up to read. Then nothing closes by itself. */
  reads: () => boolean;
  openAgent: (id: string) => void;
}
export const StageContext = createContext<Stage>(null!);

/* ---- Time that goes on ---- */

const clock = signal(Date.now());
let watching = 0;
let timer: number | undefined;
/** The time now. It moves on each second for as long as something on the screen is `active`. */
export function useNow(active: boolean): number {
  useEffect(() => {
    if (!active) return;
    if (!watching++) {
      clock.value = Date.now();
      timer = window.setInterval(() => (clock.value = Date.now()), 1000);
    }
    return () => { if (!--watching) window.clearInterval(timer); };
  }, [active]);
  return active ? Math.max(clock.value, Date.now() - 1000) : Date.now();
}

/* ---- Marks ---- */

type MarkKind = "word" | "ok" | "no" | "on" | "off" | "star";
const markOf = (state: AgentState): MarkKind => (state === "running" ? "on" : state === "done" ? "ok" : state === "failed" ? "no" : "off");
const MARK_LABEL: Partial<Record<MarkKind, () => string>> = { ok: () => t("Done", "완료"), no: () => t("Failed", "실패"), on: () => t("Running", "실행 중") };

export function Ring({ size = 11 }: { size?: number }) {
  return (
    <svg class="mark" width={size} height={size} viewBox="0 0 16 16" fill="none" role="img" aria-label={t("Running", "실행 중")}>
      <circle cx="8" cy="8" r="5.6" stroke="var(--run)" stroke-opacity=".28" stroke-width="2.4" />
      <path class="turn" d="M8 2.4a5.6 5.6 0 0 1 5.6 5.6" stroke="var(--run)" stroke-width="2.4" stroke-linecap="round" />
    </svg>
  );
}

export function Dotted({ kind }: { kind: MarkKind }) {
  const label = MARK_LABEL[kind]?.();
  return <span class={classes("dotted", kind)} {...(label && kind !== "on" ? { role: "img", "aria-label": label } : {})}>{kind === "on" ? <Ring /> : kind === "star" ? "✻" : "●"}</span>;
}

/** The mark of a subagent or a command in a list. */
export function TaskMark({ task }: { task: AgentTask }) {
  if (task.state === "running") return <Ring />;
  if (task.state === "done") return <span class="g mono" role="img" aria-label={t("Done", "완료")}>✓</span>;
  if (task.state === "failed") return <span class="r mono" role="img" aria-label={t("Failed", "실패")}>✕</span>;
  return <span class={task.state === "waiting" ? "y mono" : "d mono"} role="img" aria-label={task.state === "waiting" ? t("Needs input", "입력 대기") : t("Stopped", "멈춤")}>●</span>;
}

/* ---- Texts ---- */

export function Spans({ spans }: { spans: readonly Span[] }) {
  return <>{spans.map((one, i) => (one.tint || one.bold ? <span key={i} class={classes(one.tint, one.bold && "strong")}>{one.text}</span> : one.text))}</>;
}

/** The lines of an output. The numbers that some tools put in front of a file's lines stand back. */
function Lines({ lines, numbered }: { lines: readonly Span[][]; numbered?: boolean }) {
  return <>{lines.map((spans, i) => {
    const number = numbered && /^(\s*\d+)\t(.*)$/s.exec(spans[0]?.text ?? "");
    return <div key={i}>{number ? <><span class="d">{number[1]!.trim()}</span>{"  " + number[2]}<Spans spans={spans.slice(1)} /></> : <Spans spans={spans} />}</div>;
  })}</>;
}

/** A text that may have been cut, and what brings the rest of it. */
export function useWhole(text: AgentText | undefined): { text: string; rest: boolean; busy: boolean; load: () => Promise<void> } {
  const { hostId, sessionId } = useContext(StageContext);
  const [whole, setWhole] = useState<{ of: string; text: string; next?: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const mine = whole && whole.of === text?.more ? whole : null;
  const next = mine ? mine.next : text?.more;
  const load = async () => {
    if (!next || busy) return;
    setBusy(true);
    try {
      const got = await clientOf(hostId).request("agent.read", { sessionId, ref: next });
      setWhole({ of: text!.more!, text: (mine?.text ?? "") + got.text, next: got.next });
    } catch (error) {
      report(error);
    }
    setBusy(false);
  };
  return { text: mine?.text ?? text?.text ?? "", rest: !!next, busy, load };
}

function More({ left, busy, onClick }: { left: number; busy?: boolean; onClick: (event: MouseEvent) => void }) {
  return <button type="button" class="cli-more" disabled={busy} onClick={onClick}>{left > 0 ? many(left, "more line", "more lines", "#줄 더 보기") : t("More", "더 보기")}</button>;
}

/** An output or an input: its first lines, and all of it when asked for. */
export function Output({ text, limit, numbered }: { text: AgentText; limit: number; numbered?: boolean }) {
  const { hold } = useContext(StageContext);
  const [open, setOpen] = useState(false);
  const whole = useWhole(text);
  const lines = useMemo(() => sgrLines(whole.text.replace(/\n$/, "")), [whole.text]);
  const { shown, left } = headOf(lines, text.lines, open ? Infinity : limit);
  const more = shown.length < lines.length || whole.rest;
  return <><Lines lines={shown} numbered={numbered} />
    {more && <More left={left} busy={whole.busy} onClick={(e) => { hold(e.currentTarget as Element); setOpen(true); if (open || shown.length === lines.length || whole.rest) void whole.load(); }} />}</>;
}

/** What went in and what came out, side by side with their names. */
function InOut({ input, children }: { input?: AgentText; children?: ComponentChildren }) {
  const { all } = useContext(StageContext);
  return (
    <div class="cli-io">
      {!empty(input) && <><span>Input</span><pre><Output text={input!} limit={all ? 4 : 10} /></pre></>}
      {children && <><span class={empty(input) ? undefined : "cut-in"}>Output</span><pre class={empty(input) ? undefined : "cut-in"}>{children}</pre></>}
    </div>
  );
}

export const Under = ({ children, first = true }: { children: ComponentChildren; first?: boolean }) =>
  <div class="cli-under"><span class="hook" aria-hidden="true">{first && "⎿"}</span><div>{children}</div></div>;

/** What an edit changes in its files. */
export function Diff({ patch, limit = Infinity }: { patch: AgentText; limit?: number }) {
  const { hold } = useContext(StageContext);
  const [open, setOpen] = useState(false);
  const whole = useWhole(patch);
  const rows = useMemo(() => {
    const hunks = readPatch(whole.text);
    const several = new Set(hunks.map((hunk) => hunk.file)).size > 1;
    return hunks.flatMap((hunk, i) => [
      ...(several && hunk.file !== hunks[i - 1]?.file ? [{ file: hunk.file ?? "" }] : i ? [{ cut: true }] : []), ...hunk.rows,
    ] as ({ file: string } | { cut: true } | (typeof hunk.rows)[number])[]);
  }, [whole.text]);
  const { shown, left } = headOf(rows, rows.length, open ? Infinity : limit);
  const wide = Math.max(2, ...rows.map((row) => ("text" in row ? String(row.after ?? row.before).length : 0)));
  return (
    <div class="cli-diff" style={{ "--digits": wide }}>
      {shown.map((row, i) => {
        if ("file" in row) return <div key={i} class="d">{row.file}</div>;
        if ("cut" in row) return <div key={i} class="d" aria-hidden="true">⋯</div>;
        const sign = signOf(row);
        return <div key={i} class={sign === "+" ? "in" : sign ? "out" : undefined}><span class="n">{row.after ?? row.before}</span>{sign === "−" ? "-" : sign || " "} {row.text}</div>;
      })}
      {(left > 0 || whole.rest) && <More left={left} busy={whole.busy} onClick={(e) => { hold(e.currentTarget as Element); setOpen(true); if (whole.rest) void whole.load(); }} />}
    </div>
  );
}

/* ---- Tools ---- */

/** Follows what a command puts out for as long as this is on the screen. */
export function useFollow(feed: Feed, id: string, active: boolean, most: number): Follow | undefined {
  const [follow, setFollow] = useState<Follow>();
  useEffect(() => {
    if (!active) return setFollow(undefined);
    const mine = feed.follow(id, most);
    setFollow(mine);
    return () => feed.unfollow(mine);
  }, [feed, id, active, most]);
  return follow;
}

const lastLines = (text: string, count: number): Span[][] => sgrLines(text.replace(/\n+$/, "")).slice(-count);

interface HeadProps {
  name: string;
  what: string;
  aside?: ComponentChildren;
  /** Whether it is open, for one that can be folded. */
  open?: boolean;
  onToggle?: () => void;
  /** The file it is about, which a button behind it opens. */
  path?: string;
}
function Head({ path, ...head }: HeadProps) {
  const files = useContext(FilesContext);
  if (!path || !files) return <Line {...head} />;
  return <div class="cli-headed"><Line {...head} /><button type="button" class="ib s cli-open" aria-label={t(`Open ${head.what}`, `${head.what} 열기`)} title={t("Open the file", "파일 열기")} onClick={() => files.open({ path })}><Icon name="square-arrow-out" size={13} /></button></div>;
}

function Line({ name, what, aside, open, onToggle }: Omit<HeadProps, "path">) {
  const { hold } = useContext(StageContext);
  const text = <><b>{name}</b><span class={classes("what cut", /[가-힣]/.test(what) && "said")} title={what}>{what}</span><span class="grow" /><span class="aside">{aside}</span></>;
  if (!onToggle) return <div class="cli-head">{text}</div>;
  return <button type="button" class="cli-head" aria-expanded={open} onClick={(e) => { hold(e.currentTarget); onToggle(); }}>{text}<Icon name={open ? "chevron-down" : "chevron-right"} size={13} color="var(--dim)" /></button>;
}

/** Whether a line is open: as the user left it, or else as fits what it is. */
function useFold(id: string, usual: boolean): [boolean, () => void] {
  const { folds, reads } = useContext(StageContext);
  const [, redraw] = useState(0);
  // What the user may be reading does not close by itself.
  const was = useRef(usual);
  if (was.current && !usual && !folds.has(id) && reads()) folds.set(id, true);
  was.current = usual;
  const open = folds.get(id) ?? usual;
  return [open, () => { folds.set(id, !open); redraw((n) => n + 1); }];
}

const delta = (tool: AgentTool) => (tool.added || tool.removed) ? <>{!!tool.added && <span class="plus">+{tool.added}</span>}{!!tool.added && !!tool.removed && " "}{!!tool.removed && <span class="minus">−{tool.removed}</span>}</> : null;

function Todos({ tool }: { tool: AgentTool }) {
  return <>{tool.todos!.map((todo, i) => <Under key={i} first={!i}>
    <span class={classes("cli-tick", todo.state === "done" && "did", todo.state === "doing" && "next")} role="img" aria-label={todo.state === "done" ? t("Done", "완료") : todo.state === "doing" ? t("Working on it", "진행 중") : t("Open", "남음")}>{todo.state === "done" && "✓"}</span>
    {todo.state === "done" ? <s class="d">{todo.text}</s> : todo.state === "doing" ? <b>{todo.text}</b> : todo.text}</Under>)}</>;
}

/** A command while it runs: the end of what it puts out. Folded, that is its last line. */
function Live({ step, open }: { step: AgentStep; open: boolean }) {
  const { feed } = useContext(StageContext);
  const follow = useFollow(feed, step.id, true, 8000);
  const lines = lastLines(follow?.text.value ?? "", open ? 8 : 1);
  const some = lines.some((line) => line.length);
  if (!open) return some ? <Under><span class="mono d cut">{plain(lines[0]!.map((one) => one.text).join(""))}</span></Under> : null;
  return <InOut input={step.tool!.input}>{some && <Lines lines={lines} />}</InOut>;
}

/** How a command goes on after its step is done. */
function Behind({ task }: { task: AgentTask }) {
  const now = useNow(isRunning(task));
  const time = span(took(task, now));
  return <Under><span class="d">{isRunning(task) ? t(`running for ${time}`, `실행 중, ${time}째`) : taskWords(task, now)}</span></Under>;
}

/** One subagent, in the line of several. It leads to what that one does. */
function Helper({ step, task }: { step: AgentStep; task?: AgentTask }) {
  const { openAgent } = useContext(StageContext);
  const now = useNow(!!task && isRunning(task));
  const line = <>{task ? <TaskMark task={task} /> : <span />}<span class="cut">{task && <span class="id">{task.name}</span>}{step.tool!.what || task?.title}</span><small>{task && taskWords(task, now)}</small></>;
  return task ? <button type="button" class="cli-helper" onClick={() => openAgent(task.id)}>{line}</button> : <div class="cli-helper">{line}</div>;
}

function Tool({ step, latest }: { step: AgentStep; latest?: boolean }) {
  const { feed, all } = useContext(StageContext);
  const tool = step.tool!;
  const running = step.state === "running";
  const task = tool.taskId || tool.type === "agent" ? taskOf(step, feed.tasks.value) : undefined;
  const goes = tool.type === "agent" && !!task && isRunning(task);
  const now = useNow(running || goes);
  // A command that is done at once would only flicker.
  const slow = running && now - Date.parse(step.at) >= 1000;
  const usual = tool.type === "todos" ? !!latest : all || step.state === "failed" || tool.type === "question" && step.state !== "waiting" || tool.type === "edit" && !!latest && (step.state === "done" || running) || tool.type === "command" && slow;
  const [open, toggle] = useFold(step.id, usual);
  const { input, patch, pictures } = tool;
  // Where a picture stood there is a word, and the picture is under it.
  const words = pictures?.length && tool.output ? { ...tool.output, text: withoutPictures(tool.output.text) } : tool.output;
  const output = empty(words) ? undefined : words;
  const fold = hasMore({ ...tool, output }) && !(tool.type === "todos" && latest);
  const limit = all ? 4 : 10;
  const kind = goes ? "on" : markOf(step.state);
  const aside = tool.type === "agent" && task && !all ? taskWords(task, now) : asideOf(step, now, all);
  const changed = tool.type === "edit" && delta(tool);
  const live = running && tool.type === "command";
  const body = !open || live ? null
    : tool.todos?.length ? <Todos tool={tool} />
    : tool.type === "edit" ? <>{!empty(patch) && <Diff patch={patch!} limit={all ? 40 : 16} />}{empty(patch) && !empty(input) && <InOut input={input}>{!empty(output) && <Output text={output!} limit={limit} />}</InOut>}{(!empty(patch) || empty(input)) && !empty(output) && <Under><div class="as-is mono"><Output text={output!} limit={limit} /></div></Under>}</>
    : tool.type === "question" || tool.type === "hook" ? <Under><div class={tool.type === "hook" ? "mono d" : undefined}><Output text={empty(output) ? input! : output!} limit={limit} /></div></Under>
    : tool.type === "plan" ? <div class="cli-given"><Talk text={input!.text} /></div>
    : <>{task && tool.type === "agent" && <Helper step={step} task={task} />}<InOut input={input}>{!empty(output) && <Output text={output!} limit={limit} numbered={tool.type === "read"} />}</InOut></>;
  return (
    <div class="cli-row"><Dotted kind={kind} />
      <div><Head name={tool.name} what={tool.what} aside={changed ? <>{changed}{aside && " · " + aside}</> : aside} path={step.state === "refused" || goes ? undefined : tool.path} {...(fold ? { open, onToggle: toggle } : {})} />
        {body}
        <Pictures list={pictures} />
        {live && <Live step={step} open={open} />}
        {task && tool.type === "command" && <Behind task={task} />}</div></div>
  );
}

/** Several reads, or several subagents, that were started one after the other. */
function Several({ row }: { row: Row & { kind: "reads" | "agents" } }) {
  const { feed } = useContext(StageContext);
  const { steps, kind } = row;
  const [open, toggle] = useFold(row.key, false);
  const list = kind === "agents" ? feed.tasks.value : [];
  const goes = kind === "agents" ? agentsWords(steps, list, 0).running : steps.some((step) => step.state === "running");
  const now = useNow(goes);
  const { words } = kind === "agents" ? agentsWords(steps, list, now) : { words: "" };
  const lines = steps.reduce((sum, step) => sum + (step.tool!.output?.lines ?? 0), 0);
  const n = steps.length;
  return (
    <div class="cli-row"><Dotted kind={goes ? "on" : "ok"} />
      <div>{kind === "reads" ? <Head name={commonName(steps) || "Read"} what={many(n, "file", "files", "파일 #개")} aside={!!lines && many(lines, "line", "lines", "#줄")} open={open} onToggle={toggle} />
        : <Head name={commonName(steps) || t("Agents", "에이전트")} what={commonName(steps) ? many(n, "agent", "agents", "에이전트 #개") : many(n, "of them", "of them", "#개")} aside={words} open={open} onToggle={toggle} />}
        {open && <div class="cli-several">{steps.map((step) => (kind === "agents" ? <Helper key={step.id} step={step} task={taskOf(step, list)} /> : <Tool key={step.id} step={step} />))}</div>}</div></div>
  );
}

/* ---- Everything else ---- */

/** A text that is not laid out: only its line breaks count. Of a long one the start is shown. */
function Plain({ text, limit = 12 }: { text: AgentText; limit?: number }) {
  return <div class={classes("as-is", inColumns(text.text) && "mono")}><Output text={text} limit={limit} /></div>;
}

function Said({ text, done }: { text: AgentText; done: boolean }) {
  const { hostId, sessionId } = useContext(StageContext);
  const whole = useWhole(text);
  /** All of it, also what is not on the screen. */
  const all = async () => {
    let out = text.more ? "" : text.text;
    for (let ref = text.more; ref;) {
      const got = await clientOf(hostId).request("agent.read", { sessionId, ref });
      out += got.text;
      ref = got.next;
    }
    return out;
  };
  return <><Talk text={whole.text} told={done} />{whole.rest && <More left={0} busy={whole.busy} onClick={() => void whole.load()} />}
    {done && <CopyButton text={text.more ? all : text.text} name="cli-copy" />}</>;
}

/** What the user said, with the pictures and files that went along. */
function Mine({ step }: { step: AgentStep }) {
  const { sessionId } = useContext(StageContext);
  const { text, pictures, images } = step;
  const said = useMemo(() => (text ? saidOf(text.text, sessionId) : undefined), [text, sessionId]);
  const left = (images ?? 0) - (pictures?.length ?? 0);
  return <div class="grow">{!!said?.text.trim() && <Plain text={{ ...text!, text: said.text, lines: text!.lines - (text!.text.split("\n").length - said.text.split("\n").length) }} limit={20} />}
    <Pictures list={pictures} />
    {!!said?.files.length && <div class="shots">{said.files.map((file) => <FileChip key={file.path} path={file.path} name={file.name} />)}</div>}
    {left > 0 && <span class="d">{many(left, "picture", "pictures", "사진 #장")}</span>}</div>;
}

function Thinking({ step }: { step: AgentStep }) {
  const { all, hold } = useContext(StageContext);
  const [open, setOpen] = useState(false);
  const text = step.text?.text.trim() ?? "";
  const long = !all && !open && text.length > 500;
  const time = step.ms === undefined ? "" : t(`Thought for ${span(step.ms)}`, `${span(step.ms)} 동안 생각함`);
  return <div class="cli-think">{(all || !text) && time}{(all || !text) && time && text && " · "}<Words text={long ? text.slice(0, 400).trimEnd() + "…" : text} />
    {long && <> <More left={0} onClick={(e) => { hold(e.currentTarget as Element); setOpen(true); }} /></>}</div>;
}

const row = (kind: MarkKind, body: ComponentChildren) => <div class="cli-row"><Dotted kind={kind} /><div>{body}</div></div>;

function Step({ step, latest }: { step: AgentStep; latest?: boolean }) {
  const { all } = useContext(StageContext);
  const time = all && step.kind !== "tool" && <span class="aside at">{clockTime(step.at)}</span>;
  switch (step.kind) {
    case "prompt": return <div class="cli-me"><span aria-hidden="true">&gt;</span><Mine step={step} />{time}</div>;
    case "text": return row("word", step.text && <Said text={step.text} done={step.state !== "running"} />);
    case "thinking": return row("star", <Thinking step={step} />);
    case "tool": return step.tool ? <Tool step={step} latest={latest} /> : null;
    case "command": return <div><div class="cli-me"><span aria-hidden="true">&gt;</span><div class="grow">{step.title}</div>{time}</div>{!empty(step.text) && <div class="cli-told"><Under><div class="mono"><Output text={step.text!} limit={all ? 40 : 12} /></div></Under></div>}</div>;
    case "compaction": return <div class="cli-between">{[step.state === "running" ? t("Making the conversation shorter", "대화를 줄이는 중") : t("The conversation was made shorter", "대화를 줄였습니다"),
      step.tokensBefore && step.tokensAfter && t(`${tokens(step.tokensBefore)} → ${tokens(step.tokensAfter)} tokens`, `${tokens(step.tokensBefore)} → ${tokens(step.tokensAfter)} 토큰`), all && clockTime(step.at)].filter(Boolean).join(" · ")}</div>;
    case "error": return row("no", <>{step.title && <b>{step.title}</b>}{step.text && <Plain text={step.text} />}</>);
    case "notice": return row(step.state === "done" ? "off" : markOf(step.state), <div class="d">{step.title}{step.text && <Plain text={step.text} />}</div>);
    // A kind that came later than this app.
    default: return row(markOf(step.state), <>{step.title && <b>{step.title}</b>}{step.text && <Plain text={step.text} />}</>);
  }
}

/** One line of the conversation. It is drawn again only when its own steps change. */
export const RowView = memo(function RowView({ row }: { row: Row }) {
  if (row.kind === "gap") return null;
  return row.kind === "step" ? <Step step={row.steps[0]} latest={row.latest} /> : <Several row={row} />;
}, (a, b) => sameRow(a.row, b.row));
