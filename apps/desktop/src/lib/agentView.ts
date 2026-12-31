// What the user has set for the agent of a session, and what they do with it.
// It lasts as long as the window: how a session is shown, what is typed for its
// agent and not sent yet, and the messages that are on their way.

import { effect, signal } from "@preact/signals";
import { MAX_AGENT_MESSAGE, MAX_FILE_CHUNK, type AgentAnswerParams, type AgentCommand, type AgentContextResult, type AgentMode, type Session } from "@worky/protocol";

import { t } from "./i18n.ts";
import { sentName } from "./agentFiles.ts";
import { join } from "./paths.ts";
import { clientOf, hostOf, hosts, report, say, select, sessions, showTab, supports, type Host, type Workspace } from "./store.ts";
import { holdsUnsent } from "./unsent.ts";
import { toBase64 } from "./util.ts";

/** The thin list over the input: which one it is, the line that is open in it, and whether that has the whole view. */
export interface Dock {
  list: "agents" | "commands";
  open?: string;
  whole?: boolean;
}
export interface Attached {
  id: string;
  name: string;
  /** On the agent's device, once it is there. */
  path?: string;
  /** How much of it is there, from 0 to 1. */
  part?: number;
  /** The one of this computer, to show it. */
  file?: File;
}
export interface Outgoing {
  id: string;
  text: string;
  files: string[];
}
export interface Draft {
  text: string;
  files: Attached[];
}

const EMPTY: Draft = { text: "", files: [] };
const inTerminal = signal<Record<string, boolean>>({});
const uncovered = signal<Record<string, boolean>>({});
const unfolded = signal<Record<string, boolean>>({});
const docks = signal<Record<string, Dock | undefined>>({});
const drafts = signal<Record<string, Draft>>({});
const outgoing = signal<Record<string, Outgoing[]>>({});
/** Whether a line was opened or folded by the user, by session and then by step. */
const folds = new Map<string, Map<string, boolean>>();

/** What was sent from here, the newest last. Of a long conversation only the end is read, and this may be further up. */
const said = new Map<string, string[]>();
const MOST_SAID = 50;
export const saidFrom = (id: string): readonly string[] => said.get(id) ?? [];

/** Whether the app can draw what the agent of a session does. */
export const isReadable = (host: Host, session: Session): boolean => !!session.readable && supports(host, "agent.open");
export const showsView = (host: Host, session: Session): boolean => isReadable(host, session) && !inTerminal.value[session.id];
/** Whether it will be able to in a moment, and nobody has asked for the terminal meanwhile. */
export const opensView = (host: Host, session: Session): boolean =>
  !!session.opening && session.status === "running" && supports(host, "agent.open") && !inTerminal.value[session.id] && !uncovered.value[session.id];
/** Has the terminal shown until the view is there. */
export function uncover(session: Session): void {
  uncovered.value = { ...uncovered.peek(), [session.id]: true };
}
export const isUnfolded = (id: string): boolean => !!unfolded.value[id];
export const dockOf = (id: string): Dock | undefined => docks.value[id];
export const draftOf = (id: string): Draft => drafts.value[id] ?? EMPTY;
export const outgoingOf = (id: string): Outgoing[] => outgoing.value[id] ?? [];
export const foldsOf = (id: string): Map<string, boolean> => folds.get(id) ?? folds.set(id, new Map()).get(id)!;

export function unfoldAll(id: string, all = !unfolded.peek()[id]): void {
  unfolded.value = { ...unfolded.peek(), [id]: all };
  folds.delete(id);
}
export function setDock(id: string, dock: Dock | undefined): void {
  docks.value = { ...docks.peek(), [id]: dock };
}
export function setDraft(id: string, change: Partial<Draft>): void {
  drafts.value = { ...drafts.peek(), [id]: { ...(drafts.peek()[id] ?? EMPTY), ...change } };
}

/** Has the terminal shown in place of the view, or the view again. */
export function showTerminal(host: Host, session: Session, on = true): void {
  inTerminal.value = { ...inTerminal.peek(), [session.id]: on };
  if (on) handBack(host, session);
}

/** Leaves to the terminal what the agent asks, for who looks at that. */
export function handBack(host: Host, session: Session): void {
  if (supports(host, "agent.handBack")) clientOf(host.config.id).request("agent.handBack", { sessionId: session.id }).catch(() => {});
}

/** Goes to a session, and has one of its subagents open over the input. */
export function showAgent(ws: Workspace, session: Session, agentId: string): void {
  select(ws);
  showTab(ws, "s:" + session.id);
  inTerminal.value = { ...inTerminal.peek(), [session.id]: false };
  setDock(session.id, { list: "agents", open: agentId });
}

holdsUnsent(() => {
  const listed = new Set(Object.values(sessions.peek()).flat().map((session) => session.id));
  return Object.entries(drafts.peek()).some(([id, draft]) => listed.has(id) && (!!draft.text.trim() || draft.files.length > 0))
    || Object.values(outgoing.peek()).some((list) => list.length > 0);
});

// A session that is gone leaves nothing behind.
effect(() => {
  if (!hosts.value.length || hosts.value.some((host) => !host.ready)) return;
  const alive = new Set(Object.values(sessions.value).flat().map((session) => session.id));
  for (const kept of [inTerminal, uncovered, unfolded, docks, drafts, outgoing]) {
    const list = kept.peek() as Record<string, unknown>;
    if (Object.keys(list).every((id) => alive.has(id))) continue;
    (kept as { value: Record<string, unknown> }).value = Object.fromEntries(Object.entries(list).filter(([id]) => alive.has(id)));
  }
  for (const kept of [folds, said]) for (const id of kept.keys()) if (!alive.has(id)) kept.delete(id);
});

/** Resolves once a device has another connection than one that failed, or gives up after a minute. */
function connected(hostId: string, failed: string | undefined): Promise<boolean> {
  const again = () => { const host = hostOf(hostId); return !!host?.ready && host.clientId !== failed; };
  return new Promise((resolve) => {
    let stop = () => {};
    let done = false;
    const end = (ok: boolean) => {
      done = true;
      window.clearTimeout(timer);
      stop();
      resolve(ok);
    };
    const timer = window.setTimeout(() => end(false), 60_000);
    stop = hosts.subscribe(() => { if (!done && again()) queueMicrotask(() => end(true)); });
    if (done) stop();
  });
}

/**
 * Sends a message. It is on its way until the agent has it or says no. When the
 * answer got lost it is sent again: with the same id it counts once.
 */
export async function sendMessage(hostId: string, sessionId: string, text: string, files: string[], how: { now?: boolean; clear?: boolean } = {}): Promise<{ queued: boolean }> {
  if (new TextEncoder().encode(text).length > MAX_AGENT_MESSAGE) throw new Error(t("This message is too long. Send it as a file.", "메시지가 너무 깁니다. 파일로 보내세요."));
  const message: Outgoing = { id: crypto.randomUUID(), text, files };
  if (text) said.set(sessionId, [...(said.get(sessionId) ?? []).filter((other) => other !== text), text].slice(-MOST_SAID));
  const change = (list: (now: Outgoing[]) => Outgoing[]) => { outgoing.value = { ...outgoing.peek(), [sessionId]: list(outgoing.peek()[sessionId] ?? []) }; };
  change((now) => [...now, message]);
  try {
    for (let left = 3; ; left--) {
      const over = hostOf(hostId)?.clientId;
      try {
        return await clientOf(hostId).request("agent.send", { sessionId, id: message.id, text, ...(files.length ? { files } : {}), ...how });
      } catch (error) {
        const { code } = error as { code?: string };
        if (!left || code !== "disconnected" && code !== "timeout" || !await connected(hostId, over)) throw error;
      }
    }
  } finally {
    change((now) => now.filter((other) => other.id !== message.id));
  }
}

/** Puts a message that waits back into the input, in front of what is there. */
export async function takeBack(hostId: string, sessionId: string, id: string): Promise<void> {
  const back = await recall(hostId, sessionId, id);
  if (!back) return;
  const draft = drafts.peek()[sessionId] ?? EMPTY;
  setDraft(sessionId, { text: [back.text, draft.text].filter(Boolean).join("\n"), files: [...back.files, ...draft.files] });
}

/** The messages that were taken out of a queue, which the status may still have for a moment. */
const recalled = signal<ReadonlySet<string>>(new Set());
export const isRecalled = (id: string): boolean => recalled.value.has(id);

/** Takes a message that waits out of the queue, and returns it if the agent has not read it yet. */
export async function recall(hostId: string, sessionId: string, id: string): Promise<Draft | undefined> {
  if (recalled.peek().has(id)) return undefined;
  recalled.value = new Set([...recalled.peek(), id]);
  try {
    const { text, files } = await clientOf(hostId).request("agent.takeBack", { sessionId, id });
    return { text, files: files.map((path) => ({ id: path, name: sentName(path), path })) };
  } catch (error) {
    recalled.value = new Set([...recalled.peek()].filter((other) => other !== id));
    // The agent has just read it.
    if (!["conflict", "not_found"].includes((error as { code?: string }).code ?? "")) report(error);
  }
}

export async function answerAsk(hostId: string, params: AgentAnswerParams): Promise<void> {
  await clientOf(hostId).request("agent.answer", params);
}

export async function interrupt(hostId: string, sessionId: string, turn: string): Promise<void> {
  try {
    await clientOf(hostId).request("agent.interrupt", { sessionId, turn });
  } catch (error) {
    // The turn was over already.
    if ((error as { code?: string }).code !== "conflict") report(error);
  }
}

export const setMode = async (hostId: string, sessionId: string, mode: AgentMode): Promise<void> => void await clientOf(hostId).request("agent.setMode", { sessionId, mode });
export const setModel = async (hostId: string, sessionId: string, model: string, effort?: string): Promise<void> =>
  void await clientOf(hostId).request("agent.setModel", { sessionId, model, ...(effort ? { effort } : {}) });

/** Up to here the daemon keeps a file until all of it has come. A larger one is written piece by piece. */
const AT_ONCE = 8 * 1024 * 1024;
const MOST_UPLOAD = 100 * 1024 * 1024;
/** The upload that each device has to do last. */
const before = new Map<string, Promise<unknown>>();

/**
 * Brings a file from this computer to the agent's device. Those for one device go one
 * after the other, since a daemon takes only a few at a time. `more` hears how far it is,
 * and says whether it is still wanted.
 */
export function upload(host: Host, folder: string, file: File, more: (part: number) => boolean): Promise<string> {
  const mine = (before.get(host.config.id) ?? Promise.resolve()).then(() => bring(host, folder, file, more));
  before.set(host.config.id, mine.catch(() => {}));
  return mine;
}

async function bring(host: Host, folder: string, file: File, more: (part: number) => boolean): Promise<string> {
  if (file.size > MOST_UPLOAD) throw new Error(t(`${file.name} is over 100 MB.`, `${file.name} 파일이 100MB를 넘습니다.`));
  const client = clientOf(host.config.id);
  // A Mac takes the syllables of Korean names apart. Others would not find the file by the whole ones.
  const name = file.name.normalize("NFC").replace(/[^\p{L}\p{N}._ -]+/gu, "_").replace(/^\.+|[. ]+$/g, "").slice(-80) || "file";
  const path = join(folder, Date.now().toString(36) + Math.random().toString(36).slice(2, 6).padEnd(4, "0") + "-" + name, host.os);
  const id = crypto.randomUUID();
  const large = file.size > AT_ONCE;
  if (!file.size) await client.request("fs.write", { path, data: "", exclusive: true });
  let begun = false;
  try {
    for (let offset = 0; offset < file.size && more(offset / file.size); offset += MAX_FILE_CHUNK) {
      const data = toBase64(new Uint8Array(await file.slice(offset, offset + MAX_FILE_CHUNK).arrayBuffer()));
      if (large) await client.request("fs.write", { path, data, ...(offset ? { append: true } : { exclusive: true }) });
      else await client.request("fs.save", { path, upload: id, data, offset, size: file.size, exclusive: true });
      begun = true;
    }
  } catch (error) {
    if (large && begun) client.request("fs.remove", { path }).catch(() => {});
    throw error;
  }
  return path;
}

/** The files that were dropped or pasted. A folder would come as an empty file. */
export function filesIn(from: DataTransfer | null): File[] {
  const folders = [...from?.items ?? []].filter((item) => item.kind === "file").map((item) => !!item.webkitGetAsEntry?.()?.isDirectory);
  if (folders.includes(true)) say(t("Folders can't be attached.", "폴더는 첨부할 수 없습니다."));
  return [...from?.files ?? []].filter((_, i) => !folders[i]);
}

const known = new Map<string, Promise<AgentCommand[]>>();
/** What a message to the agent can begin with. Asked for once while the view is there. */
export function commandsOf(hostId: string, sessionId: string): Promise<AgentCommand[]> {
  const kept = known.get(sessionId);
  if (kept) return kept;
  const asked = clientOf(hostId).request("agent.commands", { sessionId }).then((result) => result.commands).catch(() => {
    known.delete(sessionId);
    return [];
  });
  known.set(sessionId, asked);
  return asked;
}

const read = new Map<string, { of: string; result: Promise<AgentContextResult> }>();
/** What fills the context of the agent. It takes a moment, so it is asked for again only when `of`, which tells one state from another, has changed. */
export function contextOf(hostId: string, sessionId: string, of: string): Promise<AgentContextResult> {
  const kept = read.get(sessionId);
  if (kept?.of === of) return kept.result;
  const result = clientOf(hostId).request("agent.context", { sessionId });
  read.set(sessionId, { of, result });
  result.catch(() => { if (read.get(sessionId)?.result === result) read.delete(sessionId); });
  return result;
}

/** Forgets what was asked for the view of a session. */
export function forgetAsked(sessionId: string): void {
  known.delete(sessionId);
  read.delete(sessionId);
}
