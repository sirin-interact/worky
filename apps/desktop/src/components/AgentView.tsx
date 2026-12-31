// What the agent of a session does, drawn by the app: its conversation, and at
// the bottom the place to answer it. The agent itself runs in its terminal as
// always, which is one button away.

import type { AgentCommand, AgentNow, AgentStatus, Session } from "@worky/protocol";
import type { ComponentChildren, RefObject } from "preact";
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";

import { agentOf } from "../lib/agents.ts";
import { askToShow, holdsUp } from "../lib/agentAsks.ts";
import type { Feed } from "../lib/agentFeed.ts";
import { saidOf, type Place } from "../lib/agentFiles.ts";
import { commandOf, commandsFor, mentionAt, stepBack, takesFiles, withMention } from "../lib/agentInput.ts";
import { Guard } from "../lib/agentKeys.ts";
import { isGap, isRunning } from "../lib/agentRows.ts";
import { commandWords, span, tokens } from "../lib/agentWords.ts";
import {
  answerAsk, commandsOf, dockOf, draftOf, filesIn, foldsOf, forgetAsked, interrupt, isRecalled, isUnfolded, outgoingOf, recall, saidFrom, sendMessage, setDock, setDraft, setMode, setModel, showTerminal, takeBack, unfoldAll, upload,
  type Attached,
} from "../lib/agentView.ts";
import { terminals } from "../lib/docViews.ts";
import { docKey, reveal } from "../lib/docs.ts";
import { many, t } from "../lib/i18n.ts";
import { baseName, dirName, isWithin, relative } from "../lib/paths.ts";
import { clientOf, dialog, fileTabs, frontTab, markSeen, openFile, report, say, supports, type Workspace } from "../lib/store.ts";
import { canShowFolder, changeMode, showFolder } from "../lib/ui.ts";
import { classes } from "../lib/util.ts";
import { viewerOf } from "../lib/viewers.ts";
import { SessionAccount } from "./Accounts.tsx";
import { AskPanel, type Answer } from "./AgentAsk.tsx";
import { Carried } from "./AgentCarried.tsx";
import { DockList, useFeed, WholeBar, WholeOutput } from "./AgentDock.tsx";
import { FilesContext, type Files } from "./AgentFiles.tsx";
import { AgentFlow, type FlowControl } from "./AgentFlow.tsx";
import { ContextButton } from "./AgentContext.tsx";
import { ModeButton, ModelButton } from "./AgentLine.tsx";
import { Greeting } from "./Greeting.tsx";
import { Ring, StageContext, useNow, type Stage } from "./AgentRows.tsx";
import { FileMark, Icon } from "./Icons.tsx";

const codeOf = (error: unknown) => (error as { code?: string }).code ?? "";

export function AgentView({ ws, session, children }: { ws: Workspace; session: Session; children?: ComponentChildren }) {
  const { host, hostId } = ws;
  const { id } = session;
  const root = useRef<HTMLDivElement>(null);
  const flow = useRef<FlowControl | null>(null);
  const feed = useFeed(host, id);
  const failed = feed.state.value === "failed";
  const all = isUnfolded(id);
  const [over, setOver] = useState(false);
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
  // The task changes with everything that happens in it, and what is drawn only with this.
  const wsNow = useRef(ws);
  wsNow.current = ws;
  const { os, home } = host;
  const shows = canShowFolder(host);
  const conversation = feed.status.value?.conversation ?? "";
  const files = useMemo((): Files => ({
    hostId, sessionId: id, conversation, ground: { cwd: session.cwd, os, home }, ...(shows ? { show: showFolder } : {}),
    open: ({ path, line }: Place) => {
      openFile(wsNow.current, path);
      if (!line) return;
      // A line number means something in the source, not in a rendered page.
      if (viewerOf(path)?.text) changeMode(docKey(hostId, path), "source");
      reveal(docKey(hostId, path), line);
    },
  }), [hostId, id, conversation, session.cwd, os, home, shows]);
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
  // Nothing was said yet, and nothing is on its way or asked.
  const status = feed.status.value;
  const fresh = session.status === "running" && feed.state.value === "open" && !feed.items.value.length && !!status && !status.now && !status.asks.length && !status.queue.length && !outgoingOf(id).length;
  return (
    <FilesContext.Provider value={files}><StageContext.Provider value={stage}>
      <div class="cli" ref={root} onKeyDown={(e) => {
        if (e.key !== "Escape" || e.defaultPrevented || e.isComposing || e.repeat) return;
        const status = feed.status.peek();
        if (task) back();
        else if (status?.now?.turn && status.can.includes("interrupt") && !status.asks.some(holdsUp)) void interrupt(hostId, id, status.now.turn);
        else return;
        e.preventDefault();
      }}>
        {task && <WholeBar task={task} onBack={back} />}
        {task?.type === "agent" ? <Helper key={task.id} ws={ws} stage={stage} agentId={task.id} label={[task.name, task.title].join(", ")} flow={flow} onType={focus} />
          : task ? <WholeOutput key={task.id} task={task} />
          : <AgentFlow stage={stage} label={t("Conversation", "대화")} control={flow} onType={focus} />}
        {!task && fresh && <div class="cli-fresh"><Greeting /></div>}
        {children}
        {feed.status.value && <Bottom ws={ws} session={session} feed={feed} status={feed.status.value} flow={flow} root={root} setOver={setOver} />}
        {over && <div class="cli-drop" aria-hidden="true"><Icon name="paperclip" size={18} />{t("Attach", "첨부")}</div>}
      </div>
    </StageContext.Provider></FilesContext.Provider>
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

interface WaitingProps {
  sessionId: string;
  status: AgentStatus;
  /** Has the agent read one while it still works. Not every agent can. */
  onNow?: (id: string) => void;
  onEdit: (id: string) => void;
  onDrop: (id: string) => void;
}

/** What the agent gets once it is through with what it does. */
function Waiting({ sessionId, status, onNow, onEdit, onDrop }: WaitingProps) {
  const queue = status.queue.filter((message) => !isRecalled(message.id));
  const known = new Set(queue.map((message) => message.id));
  const sending = outgoingOf(sessionId).filter((message) => !known.has(message.id));
  const next = queue.find((message) => !message.fixed)?.id;
  if (!queue.length && !sending.length) return null;
  return <section class="cli-waiting scroll" aria-label={t("Messages that wait", "대기 중인 메시지")}>
    {queue.map((message) => {
      const text = saidOf(message.text, sessionId).text;
      const when = message.fixed ? t("Read soon", "곧 읽습니다") : message.id === next ? t("Sent when this is done", "지금 작업이 끝나면 보냅니다") : t("Sent after the one before", "앞 메시지 다음에 보냅니다");
      return <div class="cli-queue" key={message.id}>
        <div class="grow"><p title={text}>{text}</p><span class="d">{[when, !!message.files && many(message.files, "file", "files", "파일 #개")].filter(Boolean).join(" · ")}</span></div>
        {!message.fixed && <>
          {onNow && <button type="button" class="btn s" title={t("The agent reads it in the middle of its work", "작업을 멈추지 않고 중간에 바로 읽게 합니다")} onClick={() => onNow(message.id)}><Icon name="arrow-up" size={14} />{t("Send now", "바로 보내기")}</button>}
          <button type="button" class="ib s" aria-label={t("Edit", "고치기")} title={t("Edit it in the input", "입력창에서 고치기")} onClick={() => onEdit(message.id)}><Icon name="pencil" size={14} /></button>
          <button type="button" class="ib s" aria-label={t("Don't send", "보내지 않기")} title={t("Don't send", "보내지 않기")} onClick={() => onDrop(message.id)}><Icon name="x" size={14} /></button></>}
      </div>;
    })}
    {sending.map((message) => <div class="cli-queue" key={message.id}><div class="grow"><p title={message.text}>{message.text}</p><span class="d" role="status">{t("Sending…", "보내는 중…")}</span></div></div>)}
  </section>;
}

interface BottomProps {
  ws: Workspace;
  session: Session;
  feed: Feed;
  status: AgentStatus;
  flow: RefObject<FlowControl | null>;
  root: RefObject<HTMLDivElement | null>;
  /** Tells whether files are held over the view. */
  setOver: (over: boolean) => void;
}

/** How long an agent may take to be ready before somebody has to look. */
const SLOW = 4000;
/** A text with more bytes goes along as a file, as it would not fit into a message with much else. */
const LONG_PASTE = 40_000;

/** Says that an agent is not ready, and leads to its terminal when that takes long: it may ask something there that only it knows. */
function NotYet({ name, toTerminal }: { name: string; toTerminal: () => void }) {
  const [slow, setSlow] = useState(false);
  useEffect(() => {
    const timer = window.setTimeout(() => setSlow(true), SLOW);
    return () => window.clearTimeout(timer);
  }, []);
  if (!slow) return <div class="cli-work"><Icon name="asterisk" size={20} /><span class="cut" role="status">{t(`${name} is starting…`, `${name} 시작하는 중…`)}</span></div>;
  return <div class="strip in-sheet" role="alert"><span class="grow">{t(`${name} is not ready. It may ask something in the terminal`, `${name}가 아직 준비되지 않았습니다. 터미널에서 묻고 있을 수 있습니다`)}</span>
    <button type="button" class="btn s" onClick={toTerminal}>{t("Show the terminal", "터미널로 보기")}</button></div>;
}

/** Why nothing went to the terminal. "held" is a conflict that no message has met. */
type Stuck = "conflict" | "busy" | "held" | null;

function Bottom({ ws, session, feed, status, flow, root, setOver }: BottomProps) {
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
  const blocks = !!ask && holdsUp(ask);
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
    if (frontTab.peek()?.session?.id === id && !dialog.peek() && !(now?.matches("input, textarea, .cm-content") && !now.closest(".xterm"))) field.current?.focus({ preventScroll: true });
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

  /* Files named in the text */
  const [cursor, setCursor] = useState(0);
  /** Where the user is in what they sent before. The text tells whether they have changed it since. */
  const went = useRef<{ at: number; text: string } | null>(null);
  const goes = !!went.current && went.current.text === draft.text;
  const mention = blocks || goes ? undefined : mentionAt(draft.text, cursor);
  const asked = mention?.query;
  const [found, setFound] = useState<{ of: string; names: string[] }>({ of: "", names: [] });
  useEffect(() => {
    if (!asked) return;
    let live = true;
    const timer = window.setTimeout(() => {
      clientOf(hostId).request("fs.search", { root: session.cwd, query: asked, kind: "name", limit: 20 })
        .then(({ files }) => { if (live) setFound({ of: asked, names: files ?? [] }); }).catch(() => { if (live) setFound({ of: asked, names: [] }); });
    }, 100);
    return () => { live = false; window.clearTimeout(timer); };
  }, [asked, hostId, session.cwd]);
  // Without a word yet, the files that are open. What was found for the last word serves until there is more.
  const names = asked === undefined ? [] : !asked ? (fileTabs.value[ws.key] ?? []).filter((path) => isWithin(path, session.cwd, host.os)).map((path) => relative(path, session.cwd, host.os))
    // With the whole name there, nothing is left to choose.
    : found.names.includes(asked) ? [] : found.of === asked ? found.names : found.names.filter((name) => name.toLowerCase().includes(asked.toLowerCase()));

  /* Commands */
  const [commands, setCommands] = useState<AgentCommand[]>([]);
  const [closed, setClosed] = useState("");
  const [at, setAt] = useState(0);
  const slash = can.has("commands") && draft.text.startsWith("/") && !goes;
  const needed = slash || can.has("commands") && !!status.context;
  useEffect(() => { if (needed) void commandsOf(hostId, id).then(setCommands); }, [needed, slash, hostId, id]); // again with a slash, if it failed
  const list = slash && closed !== draft.text && !blocks ? commandsFor(draft.text, commands) : [];
  const offered = list.length || closed === draft.text ? [] : names.slice(0, 20);
  const count = list.length || offered.length;
  const chosen = Math.min(at, count - 1);
  useEffect(() => setAt(0), [draft.text]);
  useEffect(() => { root.current?.querySelector(".cli-list .on")?.scrollIntoView({ block: "nearest" }); }, [at, count]);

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
  /** Takes one that waits out of the queue, and has it read right away. */
  const hurry = async (message: string) => {
    field.current?.focus({ preventScroll: true });
    const back = await recall(hostId, id, message);
    if (back) await deliver(back.text, back.files, { now: true });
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
    went.current = null;
    setDraft(id, { text: "", files: [] });
    // What was typed is on its way. An ask that comes now meets nobody who types.
    typed.current = -Infinity;
    void deliver(text, draft.files, how);
  };
  const write = (text: string) => { setDraft(id, { text }); if (stuck === "busy" || !text) setStuck(null); };
  /** Puts a text into the input, with the cursor at some place in it. */
  const put = (text: string, cursor = text.length) => {
    write(text);
    setCursor(cursor);
    requestAnimationFrame(() => { field.current?.focus({ preventScroll: true }); field.current?.setSelectionRange(cursor, cursor); });
  };
  const name = (path: string) => { const next = withMention(draft.text, mention!, cursor, path); put(next.text, next.cursor); };

  /* What was sent before */
  const goBack = (by: 1 | -1): boolean => {
    const from = went.current?.text === draft.text ? went.current.at : -1;
    if (from < 0 && (draft.text || by < 0)) return false;
    const mine = saidFrom(id);
    const read = feed.items.peek().flatMap((item) => (!isGap(item) && item.kind === "prompt" && item.text && !item.text.more ? [saidOf(item.text.text, id).text.trim()] : !isGap(item) && item.kind === "command" && item.title?.startsWith("/") ? [item.title.trim()] : []));
    const said = [...read.filter((text) => !mine.includes(text)), ...mine].filter(Boolean).reverse().filter((text, i, all) => text !== all[i - 1]);
    // The end of a long turn has none. Those before it are there with the next key.
    if (!said.length) void feed.readOlder();
    const at = stepBack(said.length, from, by);
    if (at === from) return from >= 0;
    const text = said[at] ?? "";
    went.current = at < 0 ? null : { at, text };
    put(text);
    return true;
  };
  const complete = (command: AgentCommand) => write("/" + command.name + (command.hint ? " " : ""));

  /** Takes files along, or says why not. */
  const attach = (files: readonly File[]): void => {
    const folder = feed.files;
    if (!files.length) return;
    // They would go along with the next message, out of sight.
    if (blocks) return say(t("Answer first. Then files can be attached.", "먼저 답한 뒤에 첨부하세요."));
    if (!folder || !can.has("send_files")) return say(t("No files can be sent here now.", "지금은 파일을 보낼 수 없습니다."));
    const change = (mine: string, to: (file: Attached) => Attached[]) => setDraft(id, { files: draftOf(id).files.flatMap((other) => (other.id === mine ? to(other) : [other])) });
    for (const file of files) {
      const mine = crypto.randomUUID();
      setDraft(id, { files: [...draftOf(id).files, { id: mine, name: file.name || t("Picture", "사진"), file, part: 0 }] });
      upload(host, folder, file, (part) => {
        change(mine, (now) => [{ ...now, part }]);
        return draftOf(id).files.some((other) => other.id === mine);
      }).then((path) => change(mine, (now) => [{ ...now, path }]), (error) => { change(mine, () => []); report(error); });
    }
    field.current?.focus({ preventScroll: true });
  };
  const picker = useRef<HTMLInputElement>(null);
  const canAttach = can.has("send_files") && !!feed.files;

  const onPaste = (event: ClipboardEvent) => {
    const at = event.target as Element;
    // Elsewhere in the window others take it. Where nothing has the focus, it is for what is in front.
    if (event.defaultPrevented || dialog.peek() || !root.current?.contains(at) && !(at === document.body && frontTab.peek()?.session?.id === id)) return;
    const text = event.clipboardData?.getData("text/plain") ?? "";
    const files = filesIn(event.clipboardData);
    if (takesFiles(files, text)) {
      event.preventDefault();
      return attach(files);
    }
    const mine = at === field.current;
    if (mine && canAttach && new TextEncoder().encode(text).length > LONG_PASTE) {
      event.preventDefault();
      return attach([new File([text], "pasted.txt", { type: "text/plain" })]);
    }
    if (mine || !text || blocks || at.matches("input, textarea")) return;
    event.preventDefault();
    field.current?.focus({ preventScroll: true });
    document.execCommand("insertText", false, text);
  };
  const onDrop = (event: DragEvent) => {
    setOver(false);
    if (!event.dataTransfer?.types.includes("Files")) return;
    event.preventDefault();
    attach(filesIn(event.dataTransfer));
  };
  const latest = useRef({ onPaste, onDrop });
  latest.current = { onPaste, onDrop };
  useEffect(() => {
    const view = root.current!;
    const paste = (event: ClipboardEvent) => latest.current.onPaste(event);
    const drop = (event: DragEvent) => latest.current.onDrop(event);
    const hover = (event: DragEvent) => {
      if (!event.dataTransfer?.types.includes("Files")) return;
      event.preventDefault();
      event.dataTransfer.dropEffect = "copy";
      setOver(true);
    };
    const leave = (event: DragEvent) => { if (!view.contains(event.relatedTarget as Node | null)) setOver(false); };
    window.addEventListener("paste", paste);
    view.addEventListener("dragover", hover);
    view.addEventListener("dragleave", leave);
    view.addEventListener("drop", drop);
    return () => {
      window.removeEventListener("paste", paste);
      view.removeEventListener("dragover", hover);
      view.removeEventListener("dragleave", leave);
      view.removeEventListener("drop", drop);
    };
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
    if (count) {
      if (e.key === "ArrowDown" || e.key === "ArrowUp") { e.preventDefault(); return setAt((chosen + (e.key === "ArrowDown" ? 1 : count - 1)) % count); }
      if (e.key === "Tab" && !e.shiftKey) { e.preventDefault(); return list.length ? complete(list[chosen]!) : name(offered[chosen]!); }
      if (e.key === "Escape") { e.preventDefault(); return setClosed(draft.text); }
      if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); if (!e.repeat) list.length ? send({}, "/" + list[chosen]!.name) : name(offered[chosen]!); return; }
    }
    if ((e.key === "ArrowUp" || e.key === "ArrowDown") && !e.shiftKey && !e.altKey && !e.ctrlKey && !e.metaKey && goBack(e.key === "ArrowUp" ? 1 : -1)) return e.preventDefault();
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
    <div class="cli-low">
      {session.status === "running" && host.ready && !can.has("send") && !ask && !status.now && <NotYet name={agentOf(session).name} toTerminal={toTerminal} />}
      {status.now && !blocks && <Work now={status.now} all={all} />}
      {dock && (!blocks || !dock.whole) && <DockList host={host} sessionId={id} tasks={tasks} dock={dock} set={(next) => setDock(id, next)} onLeave={() => field.current?.focus()} />}
      {!blocks && <Waiting sessionId={id} status={status} onNow={status.now && can.has("send_now") && host.ready ? (message) => void hurry(message) : undefined}
        onEdit={(message) => { void takeBack(hostId, id, message); field.current?.focus(); }} onDrop={(message) => { void recall(hostId, id, message); field.current?.focus(); }} />}
      {stuck && <div class="strip in-sheet" role="alert"><span class="grow">{stuck === "conflict" || stuck === "held" ? t("The terminal has text that was not sent", "터미널에 보내지 않은 글이 있습니다") : t("The terminal waits for something", "터미널이 입력을 기다리고 있습니다")}</span>
        <button type="button" class="btn quiet s" onClick={() => { setStuck(null); toTerminal(); }}>{t("Show the terminal", "터미널로 보기")}</button>
        {stuck === "conflict" && <button type="button" class="btn s" onClick={() => send({ clear: true })}>{t("Clear it and send", "지우고 보내기")}</button>}</div>}
      {ask && <AskPanel key={ask.id} session={id} ask={ask} tasks={tasks} guard={guard} answer={answer} toTerminal={toTerminal} />}
      {!!list.length && <div class="cli-list scroll" id={"commands-" + id} role="listbox" aria-label={t("Commands", "명령")}>
        {list.map((command, i) => <div key={command.name} id={"command-" + command.name} class={classes("row", i === chosen && "on")} role="option" aria-selected={i === chosen} title={command.hint}
          onMouseDown={(e) => { e.preventDefault(); if (!e.button) send({}, "/" + command.name); }}><span>/{command.name}</span><span class="cut">{commandWords(command.text)}</span></div>)}</div>}
      {!!offered.length && <div class="cli-list files scroll" id={"names-" + id} role="listbox" aria-label={t("Files", "파일")}>
        {offered.map((path, i) => <div key={path} id={`name-${i}-${id}`} class={classes("row", i === chosen && "on")} role="option" aria-selected={i === chosen} title={path}
          onMouseDown={(e) => { e.preventDefault(); if (!e.button) name(path); }}><FileMark path={path} /><span class="cut">{baseName(path)}</span><span class="cut d">{dirName(path)}</span></div>)}</div>}
      {!!draft.files.length && !blocks && <div class="cli-files">{draft.files.map((file) => <Carried key={file.id} hostId={hostId} file={file} onOpen={(path) => openFile(ws, path)}
        onLeave={() => { setDraft(id, { files: draft.files.filter((other) => other.id !== file.id) }); field.current?.focus({ preventScroll: true }); }} />)}</div>}
      {/* While something is asked it is out of sight, but what is being typed still goes there. */}
      <label class={classes("cli-type", blocks && "away")}><span aria-hidden="true">&gt;</span>
        <textarea ref={field} class="scroll" rows={1} aria-label={t("Message", "메시지")} value={draft.text} spellcheck={false} tabIndex={blocks ? -1 : undefined}
          aria-autocomplete={slash || mention ? "list" : undefined} aria-controls={list.length ? "commands-" + id : offered.length ? "names-" + id : undefined} aria-activedescendant={list.length ? "command-" + list[chosen]!.name : offered.length ? `name-${chosen}-${id}` : undefined}
          onInput={(e) => { write(e.currentTarget.value); setCursor(e.currentTarget.selectionStart); }} onSelect={(e) => setCursor(e.currentTarget.selectionStart)} onKeyUp={(e) => setCursor(e.currentTarget.selectionStart)} onClick={(e) => setCursor(e.currentTarget.selectionStart)} onKeyDown={onKeyDown} />
        {canAttach && !blocks && <button type="button" class="ib s" aria-label={t("Attach files", "파일 첨부")} title={t("Attach files", "파일 첨부")} onClick={(e) => { e.preventDefault(); picker.current?.click(); }}><Icon name="paperclip" size={15} /></button>}
        {!!turn && can.has("interrupt") && <button type="button" class="ib s" aria-label={t("Stop", "멈추기")} title={t("Stop (Esc)", "멈추기 (Esc)")} onClick={() => void interrupt(hostId, id, turn)}><Icon name="circle-stop" size={15} /></button>}
        <button type="button" class="ib s" aria-label={t("Send", "보내기")} title={t("Send (Enter)", "보내기 (Enter)") + (turn && can.has("send_now") ? "\n" + t("Read right away (Ctrl+Enter)", "바로 읽게 하기 (Ctrl+Enter)") : "")} disabled={!ready} onClick={() => { send(); field.current?.focus(); }}><Icon name="arrow-up" size={15} /></button></label>
      <input ref={picker} type="file" multiple hidden tabIndex={-1} aria-hidden="true" onChange={(e) => { attach([...e.currentTarget.files ?? []]); e.currentTarget.value = ""; }} />
      <div class="cli-status">
        <ModeButton agent={kind} status={status} waits={waits} set={(mode) => void change(setMode(hostId, id, mode), t("This mode is not available here.", "여기서는 쓸 수 없는 권한입니다."))} />
        {lists.map(({ list, n, label }) => (n > 0 || dock?.list === list) && <button key={list} type="button" class={dock?.list === list ? "on" : undefined} aria-expanded={dock?.list === list} onClick={() => setDock(id, dock?.list === list ? undefined : { list })}>{n > 0 && <Ring />}{label}</button>)}
        <span class="grow" />
        <SessionAccount ws={ws} session={session} />
        <ContextButton hostId={hostId} id={id} status={status} live={() => feed.status.value} commands={new Set(commands.map((command) => command.name))} send={(command) => { flow.current?.toEnd(); void change(sendMessage(hostId, id, command, []), t("This command is not available here.", "여기서는 쓸 수 없는 명령입니다.")); }} />
        <ModelButton agent={kind} status={status} waits={waits} told={host.info ?? {}} versions={supports(host, "agent.modelVersions")} set={(model, effort) => void change(setModel(hostId, id, model, effort), t("This model is not available here.", "여기서는 쓸 수 없는 모델입니다."))} />
      </div>
    </div>
  );
}
