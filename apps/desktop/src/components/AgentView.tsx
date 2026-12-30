// What the agent of a session does, drawn by the app: its conversation, and at
// the bottom the place to answer it. The agent itself runs in its terminal as
// always, which is one button away.

import type { AgentCommand, AgentNow, AgentStatus, Session } from "@worky/protocol";
import type { ComponentChildren, RefObject } from "preact";
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";

import { agentOf } from "../lib/agents.ts";
import { askToShow } from "../lib/agentAsks.ts";
import type { Feed } from "../lib/agentFeed.ts";
import { commandOf, commandsFor } from "../lib/agentInput.ts";
import { Guard } from "../lib/agentKeys.ts";
import { isRunning } from "../lib/agentRows.ts";
import { commandWords, span, tokens } from "../lib/agentWords.ts";
import {
  answerAsk, commandsOf, dockOf, draftOf, foldsOf, forgetAsked, interrupt, isUnfolded, outgoingOf, sendMessage, setDock, setDraft, setMode, setModel, showTerminal, takeBack, unfoldAll, upload,
  type Attached,
} from "../lib/agentView.ts";
import { terminals } from "../lib/docViews.ts";
import { many, t } from "../lib/i18n.ts";
import { dialog, frontTab, markSeen, report, say, type Workspace } from "../lib/store.ts";
import { classes } from "../lib/util.ts";
import { SessionAccount } from "./Accounts.tsx";
import { AskPanel, type Answer } from "./AgentAsk.tsx";
import { DockList, useFeed, WholeBar, WholeOutput } from "./AgentDock.tsx";
import { AgentFlow, type FlowControl } from "./AgentFlow.tsx";
import { ContextButton } from "./AgentContext.tsx";
import { ModeButton, ModelButton } from "./AgentLine.tsx";
import { Ring, StageContext, useNow, type Stage } from "./AgentRows.tsx";
import { Icon } from "./Icons.tsx";

const codeOf = (error: unknown) => (error as { code?: string }).code ?? "";

export function AgentView({ ws, session, children }: { ws: Workspace; session: Session; children?: ComponentChildren }) {
  const { host, hostId } = ws;
  const { id } = session;
  const root = useRef<HTMLDivElement>(null);
  const flow = useRef<FlowControl | null>(null);
  const feed = useFeed(host, id);
  const failed = feed.state.value === "failed";
  const all = isUnfolded(id);
  const dock = dockOf(id);
  const task = dock?.whole ? feed.tasks.value.find((task) => task.id === dock.open) : undefined;

  // Then there is only the terminal, as with an agent that nobody understands.
  useEffect(() => { if (failed) showTerminal(host, session); }, [failed]);
  useEffect(() => () => forgetAsked(id), [id]);

  // The user is looking at this session, so what it does is seen at once.
  useEffect(() => {
    const seen = () => markSeen(id);
    seen();
    window.addEventListener("focus", seen);
    return () => window.removeEventListener("focus", seen);
  }, [id]);
  useEffect(() => { if (document.hasFocus()) markSeen(id); }, [session.activityAt, session.stateAt]);

  // Everywhere else in the window the same keys add a project.
  useEffect(() => {
    const key = (event: KeyboardEvent) => {
      if (event.code !== "KeyO" || !(event.ctrlKey || event.metaKey) || event.shiftKey || event.altKey || dialog.peek()) return;
      const at = document.activeElement;
      if (at === document.body ? frontTab.peek()?.session?.id !== id : !root.current?.closest(".group")?.contains(at)) return;
      event.preventDefault();
      if (!event.repeat) unfoldAll(id);
    };
    window.addEventListener("keydown", key, true);
    return () => window.removeEventListener("keydown", key, true);
  }, [id]);

  const stage = useMemo((): Stage => ({ hostId, sessionId: id, feed, all, folds: foldsOf(id), hold: () => {}, reads: () => false, openAgent: (open) => setDock(id, { list: "agents", open }) }), [hostId, id, feed, all]);
  const back = () => {
    setDock(id, dock && { ...dock, whole: false });
    terminals.get(id)?.focus();
  };
  const focus = (event?: KeyboardEvent) => {
    // What is typed over the conversation is meant for the input.
    if (event && (event.key.length !== 1 && event.key !== "Process" || event.key === " " || event.ctrlKey || event.metaKey || event.altKey)) return;
    terminals.get(id)?.focus();
  };
  if (failed) return null;
  return (
    <StageContext.Provider value={stage}>
      <div class="cli" ref={root} onKeyDown={(e) => {
        if (e.key !== "Escape" || e.defaultPrevented || e.isComposing || e.repeat) return;
        const status = feed.status.peek();
        if (task) back();
        else if (status?.now?.turn && status.can.includes("interrupt") && !status.asks.some((ask) => !ask.optional)) void interrupt(hostId, id, status.now.turn);
        else return;
        e.preventDefault();
      }}>
        {task && <WholeBar task={task} onBack={back} />}
        {task?.type === "agent" ? <Helper key={task.id} ws={ws} stage={stage} agentId={task.id} label={[task.name, task.title].join(", ")} flow={flow} onType={focus} />
          : task ? <WholeOutput key={task.id} task={task} />
          : <AgentFlow stage={stage} label={t("Conversation", "대화")} control={flow} onType={focus} />}
        {children}
        {feed.status.value && <Bottom ws={ws} session={session} feed={feed} status={feed.status.value} flow={flow} root={root} />}
      </div>
    </StageContext.Provider>
  );
}

/** The conversation of one subagent, in place of the one it belongs to. */
function Helper({ ws, stage, agentId, label, flow, onType }: { ws: Workspace; stage: Stage; agentId: string; label: string; flow: RefObject<FlowControl | null>; onType: (event: KeyboardEvent) => void }) {
  const feed = useFeed(ws.host, stage.sessionId, agentId);
  const own = useMemo(() => ({ ...stage, feed }), [stage, feed]);
  return <AgentFlow stage={own} label={label} control={flow} onType={onType} />;
}

/* ---- The bottom ---- */

const DOING: Record<string, () => string> = {
  thinking: () => t("Thinking…", "생각하는 중…"),
  writing: () => t("Writing…", "답하는 중…"),
  tool: () => t("Using a tool…", "도구를 쓰는 중…"),
  agents: () => t("Waiting for its agents…", "하위 에이전트를 기다리는 중…"),
  compacting: () => t("Making the conversation shorter…", "대화를 줄이는 중…"),
};

function Work({ now, all }: { now: AgentNow; all: boolean }) {
  const time = useNow(true) - Date.parse(now.startedAt);
  const used = [all && now.tokensIn > 0 && `↑ ${tokens(now.tokensIn)}`, now.tokensOut > 0 && `↓ ${tokens(now.tokensOut)}`].filter(Boolean).join(" ");
  const text = now.text ? now.text.replace(/(?:\.{3}|…)?$/, "…") : (DOING[now.doing] ?? (() => t("Working…", "작업하는 중…")))();
  return <div class="cli-work"><Icon name="asterisk" size={20} /><span class="cut" role="status">{text}</span>
    <span class="d num">{[span(Math.max(0, time)), used && t(`${used} tokens`, `${used} 토큰`)].filter(Boolean).join(" · ")}</span></div>;
}

function Waiting({ ws, session, status }: { ws: Workspace; session: Session; status: AgentStatus }) {
  const known = new Set(status.queue.map((message) => message.id));
  const next = status.queue.find((message) => !message.fixed)?.id;
  return <>
    {status.queue.map((message) => <div class="cli-queue" key={message.id}><span class="mono" aria-hidden="true">&gt;</span><span class="cut grow" title={message.text}>{message.text}{!!message.files && ` (${many(message.files, "file", "files", "파일 #개")})`}</span>
      <span>{message.fixed ? t("Read soon", "곧 읽음") : message.id === next ? t("Next", "다음 차례") : t("Waiting", "대기 중")}</span>
      {!message.fixed && <button type="button" class="ib s" aria-label={t("Don't send", "보내지 않기")} title={t("Don't send", "보내지 않기")} onClick={() => { void takeBack(ws.hostId, session.id, message.id); terminals.get(session.id)?.focus(); }}><Icon name="x" size={13} /></button>}</div>)}
    {outgoingOf(session.id).filter((message) => !known.has(message.id)).map((message) => <div class="cli-queue" key={message.id}><span class="mono" aria-hidden="true">&gt;</span><span class="cut grow">{message.text}</span><span role="status">{t("Sending", "보내는 중")}</span></div>)}
  </>;
}

interface BottomProps {
  ws: Workspace;
  session: Session;
  feed: Feed;
  status: AgentStatus;
  flow: RefObject<FlowControl | null>;
  root: RefObject<HTMLDivElement | null>;
}

/** Why the terminal did not take the message, which is back in the input. */
/** Why nothing went to the terminal. "held" is a conflict that no message has met. */
type Stuck = "conflict" | "busy" | "held" | null;

function Bottom({ ws, session, feed, status, flow, root }: BottomProps) {
  const { host, hostId } = ws;
  const { id } = session;
  const field = useRef<HTMLTextAreaElement>(null);
  const typed = useRef(-Infinity);
  const shown = useRef<string | undefined>(undefined);
  const [stuck, setStuck] = useState<Stuck>(null);
  const draft = draftOf(id);
  const can = new Set(status.can);
  const tasks = feed.tasks.value;
  const dock = dockOf(id);
  const all = isUnfolded(id);

  const ask = askToShow(status.asks, shown.current);
  shown.current = ask?.id;
  const blocks = !!ask && !ask.optional;
  const guard = useMemo(() => new Guard(performance.now(), typed.current), [ask?.id]);
  const row = () => root.current?.querySelector<HTMLElement>(".cli-pick .row[tabindex='0'], .cli-pick textarea");

  const quiet = useRef<number | undefined>(undefined);
  /** Has the ask take the keys, once no more of them can be meant for the message. */
  const hand = () => {
    window.clearTimeout(quiet.current);
    const left = guard.left(performance.now());
    if (left > 0) { quiet.current = window.setTimeout(hand, left + 5); return; }
    const now = document.activeElement;
    if (now === field.current || now === document.body) row()?.focus({ preventScroll: true });
  };
  useEffect(() => {
    if (blocks) hand();
    // Where the ask was there is nothing now that could have the focus.
    else if (document.activeElement === document.body) field.current?.focus({ preventScroll: true });
    return () => window.clearTimeout(quiet.current);
  }, [ask?.id, blocks]);

  const blocksNow = useRef(blocks);
  blocksNow.current = blocks;
  useLayoutEffect(() => {
    const view = { prepare: () => {}, focus: () => (row() && blocksNow.current ? row() : field.current)?.focus({ preventScroll: true }) };
    terminals.set(id, view);
    // As with a terminal, the keys go to what was just opened. Nobody is interrupted who writes elsewhere.
    const now = document.activeElement as HTMLElement | null;
    if (!dialog.peek() && !(now?.matches("input, textarea, .cm-content") && !now.closest(".xterm"))) field.current?.focus({ preventScroll: true });
    return () => { if (terminals.get(id) === view) terminals.delete(id); };
  }, [id]);

  const toTerminal = () => {
    showTerminal(host, session);
  };
  const answer = async (what: Answer) => {
    try {
      await answerAsk(hostId, { sessionId: id, askId: ask!.id, ...what });
    } catch (error) {
      // Somebody was faster, in the terminal or in another window.
      if (codeOf(error) === "conflict" || codeOf(error) === "not_found") say(t("This was answered already.", "이미 답한 질문입니다."));
      else throw error;
    }
  };

  /* Commands */
  const [commands, setCommands] = useState<AgentCommand[]>([]);
  const [closed, setClosed] = useState("");
  const [at, setAt] = useState(0);
  const slash = can.has("commands") && draft.text.startsWith("/");
  const needed = slash || can.has("commands") && !!status.context;
  useEffect(() => { if (needed) void commandsOf(hostId, id).then(setCommands); }, [needed, slash, hostId, id]); // again with a slash, if it failed
  const list = slash && closed !== draft.text && !blocks ? commandsFor(draft.text, commands) : [];
  const chosen = list[Math.min(at, list.length - 1)];
  useEffect(() => setAt(0), [draft.text]);
  useEffect(() => { root.current?.querySelector(".cli-list .on")?.scrollIntoView({ block: "nearest" }); }, [at, list.length]);

  /* Sending */
  const uploading = draft.files.some((file) => !file.path);
  const ready = can.has("send") && host.ready && !uploading;
  const deliver = async (text: string, files: Attached[], how: { now?: boolean; clear?: boolean } = {}) => {
    const command = commandOf(text, commands);
    setStuck(null);
    flow.current?.toEnd();
    try {
      await sendMessage(hostId, id, text, files.map((file) => file.path!), how);
      if (command?.terminal) toTerminal();
    } catch (error) {
      const code = codeOf(error);
      // It goes back to where it was written, in front of what came since.
      const now = draftOf(id);
      setDraft(id, { text: [text, now.text].filter(Boolean).join("\n"), files: [...files, ...now.files] });
      if (code === "busy" || code === "conflict") setStuck(code);
      else report(error);
    }
  };
  /* What the agent is set to */
  const [waits, setWaits] = useState(false);
  const change = async (call: Promise<unknown>, missing: string) => {
    setWaits(true);
    setStuck(null);
    try {
      await call;
    } catch (error) {
      const code = codeOf(error);
      if (code === "busy") setStuck("busy");
      else if (code === "conflict") setStuck("held");
      else if (code === "not_found") say(missing);
      else report(error);
    } finally {
      setWaits(false);
    }
  };
  const send = (how: { now?: boolean; clear?: boolean } = {}, text = draft.text.trim()) => {
    if (!ready || blocks || !text && !draft.files.length) return;
    setDraft(id, { text: "", files: [] });
    // What was typed is on its way. An ask that comes now meets nobody who types.
    typed.current = -Infinity;
    void deliver(text, draft.files, how);
  };
  const write = (text: string) => { setDraft(id, { text }); if (stuck === "busy" || !text) setStuck(null); };
  const complete = (command: AgentCommand) => write("/" + command.name + (command.hint ? " " : ""));

  const attach = (files: FileList | undefined | null): boolean => {
    const folder = feed.files;
    if (!files?.length || !folder || !can.has("send_files")) return false;
    for (const file of files) {
      const mine: Attached = { name: file.name || t("Picture", "사진") };
      setDraft(id, { files: [...draftOf(id).files, mine] });
      upload(host, folder, file).then((path) => setDraft(id, { files: draftOf(id).files.map((other) => (other === mine ? { ...mine, path } : other)) }),
        (error) => { setDraft(id, { files: draftOf(id).files.filter((other) => other !== mine) }); report(error); });
    }
    return true;
  };

  const attachNow = useRef(attach);
  attachNow.current = attach;
  useEffect(() => {
    const view = root.current!;
    const over = (event: DragEvent) => { if (event.dataTransfer?.types.includes("Files")) event.preventDefault(); };
    const drop = (event: DragEvent) => { if (attachNow.current(event.dataTransfer?.files) || event.dataTransfer?.types.includes("Files")) event.preventDefault(); };
    view.addEventListener("dragover", over);
    view.addEventListener("drop", drop);
    return () => { view.removeEventListener("dragover", over); view.removeEventListener("drop", drop); };
  }, []);

  const onKeyDown = (e: KeyboardEvent) => {
    const composing = e.isComposing || e.keyCode === 229;
    typed.current = performance.now();
    if (blocks) {
      // The ask came while this was being typed. It goes on into the message, and nothing is sent.
      guard.key(performance.now(), e.repeat);
      hand();
      if (e.key === "Enter" || e.key === "Escape") { e.preventDefault(); e.stopPropagation(); }
      return;
    }
    if (composing) return;
    if (list.length) {
      if (e.key === "ArrowDown" || e.key === "ArrowUp") { e.preventDefault(); return setAt((Math.min(at, list.length - 1) + (e.key === "ArrowDown" ? 1 : list.length - 1)) % list.length); }
      if (e.key === "Tab" && !e.shiftKey) { e.preventDefault(); return complete(chosen!); }
      if (e.key === "Escape") { e.preventDefault(); return setClosed(draft.text); }
      if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); if (!e.repeat) send({}, "/" + chosen!.name); return; }
    }
    if (e.key === "Enter" && !e.shiftKey) {
      e.preventDefault();
      if (!e.repeat) send((e.ctrlKey || e.metaKey) && can.has("send_now") ? { now: true } : {});
    } else if (e.key === "PageUp" || e.key === "PageDown") {
      e.preventDefault();
      flow.current?.page(e.key === "PageUp" ? -1 : 1);
    } else if (e.key === "End" && (e.ctrlKey || !draft.text)) flow.current?.toEnd();
  };

  const running = tasks.filter(isRunning);
  const agents = running.filter((task) => task.type === "agent").length;
  const others = running.length - agents;
  const lists = [
    { list: "agents" as const, n: agents, label: many(agents, "agent", "agents", "에이전트 #") },
    { list: "commands" as const, n: others, label: t(`${others} in the background`, `백그라운드 ${others}`) },
  ];
  const turn = status.now?.turn;
  const kind = agentOf(session).id;
  return (
    <div class="cli-low" onPaste={(e) => { if (attach(e.clipboardData?.files)) e.preventDefault(); }}>
      {status.now && !blocks && <Work now={status.now} all={all} />}
      {dock && (!blocks || !dock.whole) && <DockList host={host} sessionId={id} tasks={tasks} dock={dock} set={(next) => setDock(id, next)} onLeave={() => field.current?.focus()} />}
      {!blocks && <Waiting ws={ws} session={session} status={status} />}
      {stuck && <div class="strip in-sheet" role="alert"><span class="grow">{stuck === "conflict" || stuck === "held" ? t("The terminal has text that was not sent", "터미널에 보내지 않은 글이 있습니다") : t("The terminal waits for something", "터미널이 입력을 기다리고 있습니다")}</span>
        <button type="button" class="btn quiet s" onClick={() => { setStuck(null); toTerminal(); }}>{t("Show the terminal", "터미널로 보기")}</button>
        {stuck === "conflict" && <button type="button" class="btn s" onClick={() => send({ clear: true })}>{t("Clear it and send", "지우고 보내기")}</button>}</div>}
      {ask && <AskPanel key={ask.id} ask={ask} tasks={tasks} guard={guard} answer={answer} toTerminal={toTerminal} />}
      {!!list.length && <div class="cli-list scroll" id={"commands-" + id} role="listbox" aria-label={t("Commands", "명령")}>
        {list.map((command) => <div key={command.name} id={"command-" + command.name} class={classes("row", command === chosen && "on")} role="option" aria-selected={command === chosen} title={command.hint}
          onMouseDown={(e) => { e.preventDefault(); send({}, "/" + command.name); }}><span>/{command.name}</span><span class="cut">{commandWords(command.text)}</span></div>)}</div>}
      {!!draft.files.length && !blocks && draft.files.map((file, i) => <div class="cli-queue" key={i}><Icon name={/\.(png|jpe?g|gif|webp)$/i.test(file.name) ? "image" : "file"} size={14} /><span class="cut grow">{file.name}</span>
        {!file.path && <span role="status">{t("Uploading", "올리는 중")}</span>}
        <button type="button" class="ib s" aria-label={t(`Leave out ${file.name}`, `${file.name} 빼기`)} title={t("Leave out", "빼기")} onClick={() => setDraft(id, { files: draft.files.filter((other) => other !== file) })}><Icon name="x" size={13} /></button></div>)}
      {/* While something is asked it is out of sight, but what is being typed still goes there. */}
      <label class={classes("cli-type", blocks && "away")}><span aria-hidden="true">&gt;</span>
        <textarea ref={field} class="scroll" rows={1} aria-label={t("Message", "메시지")} value={draft.text} spellcheck={false} tabIndex={blocks ? -1 : undefined}
          aria-autocomplete={slash ? "list" : undefined} aria-controls={list.length ? "commands-" + id : undefined} aria-activedescendant={chosen ? "command-" + chosen.name : undefined}
          onInput={(e) => write(e.currentTarget.value)} onKeyDown={onKeyDown} />
        {!!turn && can.has("interrupt") && <button type="button" class="ib s" aria-label={t("Stop", "멈추기")} title={t("Stop (Esc)", "멈추기 (Esc)")} onClick={() => void interrupt(hostId, id, turn)}><Icon name="circle-stop" size={15} /></button>}
        <button type="button" class="ib s" aria-label={t("Send", "보내기")} title={t("Send (Enter)", "보내기 (Enter)") + (turn && can.has("send_now") ? "\n" + t("Read right away (Ctrl+Enter)", "바로 읽게 하기 (Ctrl+Enter)") : "")} disabled={!ready} onClick={() => { send(); field.current?.focus(); }}><Icon name="arrow-up" size={15} /></button></label>
      <div class="cli-status">
        <ModeButton agent={kind} status={status} waits={waits} set={(mode) => void change(setMode(hostId, id, mode), t("This mode is not available here.", "여기서는 쓸 수 없는 권한입니다."))} />
        {lists.map(({ list, n, label }) => (n > 0 || dock?.list === list) && <button key={list} type="button" class={dock?.list === list ? "on" : undefined} aria-expanded={dock?.list === list} onClick={() => setDock(id, dock?.list === list ? undefined : { list })}>{n > 0 && <Ring />}{label}</button>)}
        <span class="grow" />
        <SessionAccount ws={ws} session={session} />
        <ContextButton hostId={hostId} id={id} status={status} live={() => feed.status.value} commands={new Set(commands.map((command) => command.name))} send={(command) => { flow.current?.toEnd(); void change(sendMessage(hostId, id, command, []), t("This command is not available here.", "여기서는 쓸 수 없는 명령입니다.")); }} />
        <ModelButton agent={kind} status={status} waits={waits} told={host.info ?? {}} set={(model, effort) => void change(setModel(hostId, id, model, effort), t("This model is not available here.", "여기서는 쓸 수 없는 모델입니다."))} />
      </div>
    </div>
  );
}
