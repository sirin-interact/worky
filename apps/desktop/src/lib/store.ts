// What the app knows and shows. Sessions, projects and files live in the
// daemons: this keeps a copy of what they said, and the choices that are only
// about this window, such as which tab is open.

import { batch, computed, signal } from "@preact/signals";
import type {
  Account,
  DeviceList,
  EventMessage,
  GitStatus,
  HostOS,
  HostInfo,
  Project,
  Session,
  Worktree,
} from "@worky/protocol";

import { accountsChanged, loadAccounts } from "./accounts.ts";
import { agentChanged, agentOutput, agentsLost } from "./agentFeed.ts";
import { checkTeams, forgetTeams, loadTeams, openTeam, teamChanged, teamRemoved } from "./teams.ts";
import { agentOf, isShell, modelOf, statusOf, titleOf, worst, type Status } from "./agents.ts";
import { DaemonClient, type ConnectionState } from "./daemon.ts";
import { devices } from "./devices.ts";
import { found } from "./folders.ts";
import { t } from "./i18n.ts";
import type { Dragged } from "./drag.ts";
import { arrange, dropTab as withoutTab, frontKey, neighbor, PANES, paneOf, placeTab, splitTab, type Edge, type Pane, type PaneLayout } from "./layout.ts";
import { caughtUp, namesApart } from "./lists.ts";
import { baseName, samePath } from "./paths.ts";
import { load, save } from "./util.ts";
import { canIntegrateClaude } from "./usage.ts";
import { agentCommand, forgetProfile, launcherCommand, optionsFor, overrides, prefs, settings, showsUsage } from "./preferences.ts";
import { parallelPlan, splitRequest, type Edit } from "./planning.ts";
import { rememberOrigin, runChanged, submitPlan, watchRuns } from "./runs.ts";
import { canRequest, recordLaunch } from "./requests.ts";
import { messageFor } from "./validation.ts";
import { changed, reconnected, watchDir, type Listener } from "./watch.ts";

export interface HostConfig {
  id: string;
  label: string;
  url: string;
  token: string;
  /** The daemon on this machine. It is found, and connects this app with the others. */
  local: boolean;
  /** The id that daemon has for the device. */
  device?: string;
  /** Kept from a version that had an address and a token for it. Both lead nowhere now. */
  old?: boolean;
}

export interface Host {
  config: HostConfig;
  state: ConnectionState;
  detail: string;
  os: HostOS;
  hostname: string;
  clientId: string;
  home: string;
  roots: string[];
  info?: HostInfo;
  capabilities: string[];
  taskAgents?: string[];
  runSlots?: number;
  version: string;
  ready: boolean;
  /** When it was last connected, if ever, as Date.now() has it. */
  lastOpen?: number;
}

export interface WorkspaceRef {
  hostId: string;
  projectId: string;
  path: string;
}

export interface Workspace extends WorkspaceRef {
  key: string;
  host: Host;
  project: Project;
  tree: Worktree;
  /** The folder's own name. */
  name: string;
  branch: string;
  sessions: Session[];
  status: Status;
  /** What is being worked on: in the user's words, or its agent's, or the branch. */
  title: string;
  /** The session that says most about the workspace, if it has an agent. */
  agent?: Session;
  /** All that are in it now, asleep or not. */
  crew: Session[];
  /** When its agents last changed between working and waiting. */
  activityAt: string;
}

export interface ProjectGroup {
  name: string;
  /** The same project on each machine that has it. */
  members: { host: Host; project: Project }[];
  workspaces: Workspace[];
}

export type ThemeId = "ink" | "charcoal" | "black" | "paper";
export type RightView = "files" | "search" | "git";
export type Filter = "all" | "wait" | "run" | "remote";

export const THEMES: { id: ThemeId; name: () => string }[] = [
  { id: "ink", name: () => t("Ink", "잉크") },
  { id: "charcoal", name: () => t("Charcoal", "먹") },
  { id: "black", name: () => t("Black", "블랙") },
  { id: "paper", name: () => t("Paper", "종이") },
];

/** The theme kept from an earlier run, whatever it was called then. */
function keptTheme(): ThemeId {
  const kept = load<string>("theme", "ink");
  const now = { graphite: "ink", neutral: "charcoal", light: "paper" }[kept] ?? kept;
  return THEMES.some((theme) => theme.id === now) ? (now as ThemeId) : "ink";
}

export const OS_LABEL: Record<HostOS, string> = { windows: "Windows", linux: "Linux", darwin: "macOS" };

export function workspaceKey(ref: { hostId: string; path: string }): string {
  return ref.hostId + "\n" + ref.path;
}

export function supports(host: Host | undefined, method: string): boolean {
  return !!host?.capabilities.includes(method);
}

const clients = new Map<string, DaemonClient>();

export const hosts = signal<Host[]>([]);
/** Projects by host id. Each one carries its worktrees. */
export const projects = signal<Record<string, Project[]>>({});
/** Sessions by host id. */
export const sessions = signal<Record<string, Session[]>>({});
/** Git status by workspace key. */
export const gitErrors = signal<Record<string, string>>({});
export const gitStatus = signal<Record<string, GitStatus | null>>({});

export const selected = signal<WorkspaceRef | null>(prefs.peek().restore ? load<WorkspaceRef | null>("selected", null) : null);
/** Open files by workspace key, as absolute paths on the host. */
export const fileTabs = signal<Record<string, string[]>>(load("fileTabs", {}));
/** The tab in front by workspace key: "s:" and a session id, or "f:" and a path. */
export const activeTab = signal<Record<string, string>>(load("activeTab", {}));
/** When the user last looked at each session, by session id. */
export const seen = signal<Record<string, number>>(load("seen", {}));

/** The change under review by workspace key. It has a tab of its own. */
export interface Review {
  file: string;
  staged: boolean;
}
export const reviews = signal<Record<string, Review>>({});
export const REVIEW_TAB = "r:";

export const layouts = signal<Record<string, PaneLayout>>(load("layouts", {}));
layouts.subscribe((v) => save("layouts", v));

export const theme = signal<ThemeId>(keptTheme());
export const rightOpen = signal<boolean>(load("rightOpen", true));
export const rightView = signal<RightView>(load<RightView>("rightView", "files"));
export const closedProjects = signal<Record<string, boolean>>(load("closedProjects", {}));
type Marks = Record<string, true>;
/** What stands first in the list, and what is put away: tasks by their keys, and projects by `projectKey`. */
export const pinned = signal<Marks>(load("pinned", {}));
export const archived = signal<Marks>(load("archived", {}));
export const projectKey = (host: Host, project: Project): string => "project:" + host.config.id + project.id;
/** What a project goes by in the list, where another one of the device can have the same name. */
export const listName = (hostId: string, project: Project): string =>
  groups.peek().find((g) => g.members.some((m) => m.host.config.id === hostId && m.project.id === project.id))?.name ?? project.name;
/** Its own name, without what tells it from others there. */
export const ownName = (hostId: string, project: Project): string => projects.peek()[hostId]?.find((other) => other.id === project.id)?.name ?? project.name;
/** Opens a project in the list, where one of its tasks is about to be shown. */
export function unfoldProject(hostId: string, project: Project, path?: string): void {
  closedProjects.value = { ...closedProjects.peek(), [listName(hostId, project)]: false };
  mark(archived, ["project:" + hostId + project.id, ...(path ? [workspaceKey({ hostId, path })] : [])], false);
}
export function mark(marks: typeof pinned, keys: string[], on: boolean): void {
  const next = { ...marks.peek() };
  for (const key of keys) {
    if (on) next[key] = true;
    else delete next[key];
  }
  marks.value = next;
}
export const filter = signal<Filter>("all");
export const query = signal("");
export const now = signal(Date.now());
/** A short message about something that just happened. */
export const notice = signal<{ text: string; failed: boolean; code?: string } | null>(null);

export type Dialog =
  | { kind: "run-add"; hostId: string; runId: string }
  | { kind: "workspace"; project?: string }
  | { kind: "project"; mode?: "open" | "clone" }
  | { kind: "host"; hostId?: string }
  | { kind: "device-link" }
  | { kind: "sign-in"; hostId: string; account: Account; fresh: boolean }
  | { kind: "remote"; workspace: WorkspaceRef }
  | { kind: "team-join"; hostId: string }
  | { kind: "team-members"; hostId: string; teamId: string }
  | { kind: "team-item"; hostId: string; teamId: string; itemId?: string }
  | { kind: "save-changes"; keys: string[]; quit: boolean; resolve: (ok: boolean) => void }
  | { kind: "confirm"; message: string; detail: string; action: string; final: boolean; resolve: (ok: boolean) => void };
export const dialog = signal<Dialog | null>(null);

/** Asks the user before something happens. `final` is for what cannot be undone, and for nothing else. */
export function ask(message: string, action: string, detail = "", final = false): Promise<boolean> {
  return new Promise((resolve) => {
    dialog.value = { kind: "confirm", message, detail, action, final, resolve };
  });
}

selected.subscribe((v) => save("selected", v));
fileTabs.subscribe((v) => save("fileTabs", v));
activeTab.subscribe((v) => save("activeTab", v));
seen.subscribe((v) => save("seen", v));
theme.subscribe((v) => {
  save("theme", v);
  document.documentElement.dataset.theme = v;
});
rightOpen.subscribe((v) => save("rightOpen", v));
rightView.subscribe((v) => save("rightView", v));
closedProjects.subscribe((v) => save("closedProjects", v));
pinned.subscribe((v) => save("pinned", v));
archived.subscribe((v) => save("archived", v));

window.setInterval(() => (now.value = Date.now()), 30000);

let noticeTimer: number | undefined;
function show(text: string, failed: boolean, code?: string): void {
  notice.value = { text, failed, code };
  window.clearTimeout(noticeTimer);
  noticeTimer = window.setTimeout(() => (notice.value = null), failed ? 8000 : 3500);
}

/** Tells the user what went wrong. */
export function report(error: unknown): void {
  show(messageFor(error), true);
}

/** Tells the user that something is done, with what it is now known as. */
export function say(text: string, code?: string): void {
  show(text, false, code);
}

export function clientOf(hostId: string): DaemonClient {
  const client = clients.get(hostId);
  if (!client) throw new Error("no such host");
  return client;
}

export function hostOf(hostId: string): Host | undefined {
  return hosts.value.find((h) => h.config.id === hostId);
}

function patchHost(id: string, change: Partial<Host>): void {
  hosts.value = hosts.value.map((h) => (h.config.id === id ? { ...h, ...change } : h));
}

/** Watches a directory on a host until the returned function is called. */
export function watch(hostId: string, path: string, fn: Listener): () => void {
  return watchDir(clientOf(hostId), hostId, path, fn);
}

/** What events said while the lists of a host were still on their way. Null is what is gone. */
const projectChanges = new Map<string, Map<string, Project | null>>();
const sessionChanges = new Map<string, Map<string, Session | null>>();

export async function readPrograms(hostId: string): Promise<void> {
  const client = clientOf(hostId);
  if (!client.hello?.capabilities?.includes("host.info")) return;
  const info = await client.request("host.info");
  if (client !== clients.get(hostId) || JSON.stringify(info) === JSON.stringify(hostOf(hostId)?.info)) return;
  // hello did not know of an agent that was installed since.
  patchHost(hostId, { info, ...(info.taskAgents ? { taskAgents: info.taskAgents } : {}) });
}

/** Sets how many minutes an agent rests before it is put to sleep, or 0 for never. */
export const sleepAfter = (hostId: string, minutes: number): Promise<void> =>
  clientOf(hostId).request("session.sleepAfter", { minutes }).then(() => readPrograms(hostId)).catch(report);

// Agents get installed while the app is open, often in one of its own
// terminals. Several reasons to look again within a second count as one.
const looking = new Map<string, number>();
function lookAgain(hostId: string): void {
  if (looking.has(hostId) || !hostOf(hostId)?.ready) return;
  looking.set(hostId, window.setTimeout(() => {
    looking.delete(hostId);
    if (hostOf(hostId)?.ready) void readPrograms(hostId).catch(() => {});
  }, 1000));
}
const lookEverywhere = () => { if (!document.hidden) hosts.peek().forEach((h) => lookAgain(h.config.id)); };
window.addEventListener("focus", lookEverywhere);
window.addEventListener("focus", checkTeams);
window.setInterval(lookEverywhere, 60000);

async function loadHost(hostId: string): Promise<void> {
  const client = clientOf(hostId);
  const hello = client.hello;
  if (!hello) return;
  const live = () => client === clients.get(hostId) && client.hello === hello;
  patchHost(hostId, { os: hello.host.os, hostname: hello.host.hostname, clientId: hello.clientId,
    version: hello.daemon.version, capabilities: hello.capabilities ?? [], taskAgents: hello.taskAgents, runSlots: hello.runSlots });
  watchRuns(hostId, client, report);
  // From now on this window can show what an agent asks, also a subagent.
  if (hello.capabilities?.includes("agent.subscribe")) void client.request("agent.subscribe").catch(() => {});
  const changes = new Map<string, Project | null>();
  projectChanges.set(hostId, changes);
  const heard = new Map<string, Session | null>();
  sessionChanges.set(hostId, heard);
  void readPrograms(hostId).catch(() => {});
  void loadAccounts(hostId, client).catch(() => {});
  void loadTeams(hostId, client).catch(() => {});
  if (hostId === "local") void loadDevices(client).catch(report);
  try {
    const [roots, projectList, sessionList] = await Promise.all([
      client.request("fs.roots"), client.request("project.list"), client.request("session.list"),
    ]);
    if (!live()) return;
    batch(() => {
      patchHost(hostId, { home: roots.home, roots: roots.roots, ready: true });
      projects.value = { ...projects.value, [hostId]: caughtUp(projectList.projects, changes) };
      sessions.value = { ...sessions.peek(), [hostId]: caughtUp(sessionList.sessions, heard) };
    });
  } catch (error) {
    if (live()) {
      patchHost(hostId, { detail: messageFor(error) });
      report(error);
    }
  } finally {
    if (projectChanges.get(hostId) === changes) {
      projectChanges.delete(hostId);
      sessionChanges.delete(hostId);
    }
  }
}

function onEvent(hostId: string, message: EventMessage): void {
  const list = sessions.value[hostId] ?? [];
  switch (message.event) {
    case "run.changed": runChanged(hostId, message.data); break;
    case "agent.changed": agentChanged(clientOf(hostId), message.data); break;
    case "agent.output": agentOutput(clientOf(hostId), message.data); break;
    case "session.created":
    case "session.updated": {
      const next = message.data.session;
      sessionChanges.get(hostId)?.set(next.id, next);
      const at = list.findIndex((s) => s.id === next.id);
      const merged = at < 0 ? [...list, next] : list.map((s, i) => (i === at ? next : s));
      sessions.value = { ...sessions.value, [hostId]: merged };
      const before = at < 0 ? undefined : list[at];
      if (before?.activity === "busy" && next.activity === "idle") quietListeners.forEach((fn) => fn(hostId, next));
      break;
    }
    case "account.changed": accountsChanged(hostId, message.data); break;
    case "team.changed": teamChanged(hostId, message.data.team); break;
    case "team.removed": teamRemoved(hostId, message.data.teamId); break;
    case "device.changed": if (hostId === "local") syncDevices(message.data); break;
    case "device.joined":
      if (hostId !== "local") break;
      if (dialog.peek()?.kind === "device-link") dialog.value = null;
      say(t(`${message.data.device.name} is connected`, `${message.data.device.name} 기기를 연결했습니다`));
      break;
    case "folder.found": found.value = { hostId, ...message.data }; break;
    case "session.closed":
      sessionChanges.get(hostId)?.set(message.data.sessionId, null);
      sessions.value = {
        ...sessions.value,
        [hostId]: list.filter((s) => s.id !== message.data.sessionId),
      };
      break;
    case "project.added":
    case "project.updated": {
      // Either one carries the whole project, worktrees included.
      const next = message.data.project;
      projectChanges.get(hostId)?.set(next.id, next);
      const current = projects.value[hostId] ?? [];
      const known = current.some((p) => p.id === next.id);
      projects.value = {
        ...projects.value,
        [hostId]: known ? current.map((p) => (p.id === next.id ? next : p)) : [...current, next],
      };
      break;
    }
    case "project.removed":
      projectChanges.get(hostId)?.set(message.data.projectId, null);
      projects.value = {
        ...projects.value,
        [hostId]: (projects.value[hostId] ?? []).filter((p) => p.id !== message.data.projectId),
      };
      break;
    case "fs.changed":
      changed(hostId, message.data);
      break;
  }
}

const quietListeners = new Set<(hostId: string, session: Session) => void>();
/** Calls fn when a session stops producing output. */
export function onQuiet(fn: (hostId: string, session: Session) => void): () => void {
  quietListeners.add(fn);
  return () => quietListeners.delete(fn);
}
onQuiet((hostId, session) => { if (isShell(session)) lookAgain(hostId); });

const lastOpen = load<Record<string, number>>("lastOpen", {});

/** Adds a host. With `wait` it is only listed, until it is known where it is. */
function connect(config: HostConfig, wait = false): void {
  const client = new DaemonClient({
    url: config.url,
    token: config.token,
    onState: (state, detail) => {
      if (clients.get(config.id) !== client) return;
      if (state === "open" || hostOf(config.id)?.state === "open") {
        lastOpen[config.id] = Date.now();
        save("lastOpen", lastOpen);
      }
      patchHost(config.id, { state, detail, ready: false, lastOpen: lastOpen[config.id] });
      if (state !== "open") {
        watchRuns(config.id);
        agentsLost(client);
      }
      if (state === "open") {
        // What was known before the connection dropped may be out of date. It stays
        // until the new lists are here, or what is open would go and come back.
        void loadHost(config.id);
        reconnected(config.id, client);
      }
    },
    onEvent: (message) => onEvent(config.id, message),
  });
  clients.set(config.id, client);
  const host: Host = { config, state: "connecting", detail: "", os: "linux", hostname: "", clientId: "", home: "", roots: [], capabilities: [], version: "", ready: false, lastOpen: lastOpen[config.id] };
  hosts.value = config.local ? [host, ...hosts.value] : [...hosts.value, host];
  if (config.old) patchHost(config.id, { state: "failed", detail: "old" });
  else if (!wait) client.start();
}

function forget(hostId: string): void {
  watchRuns(hostId);
  clients.get(hostId)?.stop();
  clients.delete(hostId);
  sessionChanges.delete(hostId);
  projectChanges.delete(hostId);
  batch(() => {
    forgetTeams(hostId);
    hosts.value = hosts.value.filter((h) => h.config.id !== hostId);
    const { [hostId]: _p, ...restProjects } = projects.value;
    projects.value = restProjects;
    const { [hostId]: _s, ...restSessions } = sessions.value;
    sessions.value = restSessions;
  });
}

/** What this app keeps of a device. Its daemon has the rest, and no secret is ever kept here. */
interface SavedHost {
  id: string;
  /** Of one from an earlier version, until it is connected with a link. */
  label?: string;
  url?: string;
  /** From then on. What the app remembers about the device goes by the id it had. */
  device?: string;
}

function savedHosts(): SavedHost[] {
  const list = load<SavedHost[]>("hosts", []);
  return Array.isArray(list) ? list.filter((h) => h?.id?.startsWith("h_") && (h.device || h.url)) : [];
}

function saveHosts(list: SavedHost[]): void {
  save("hosts", list.map(({ id, label, url, device }) => (device ? { id, device } : { id, label, url })));
}

function hostIdOf(device: string): string {
  return savedHosts().find((h) => h.device === device)?.id ?? "d_" + device;
}

async function loadDevices(client: DaemonClient): Promise<void> {
  try {
    if (!client.hello?.capabilities?.includes("device.list")) {
      devices.value = null;
      return;
    }
    const list = await client.request("device.list");
    if (client === clients.get("local")) syncDevices(list);
  } finally {
    initialConnections.value = true;
  }
}

/** Has a host for each device that this machine's daemon knows, and for no other. */
function syncDevices(list: DeviceList): void {
  const local = hostOf("local")?.config;
  if (!local) return;
  batch(() => {
    devices.value = list;
    const known = new Map(list.known.map((device) => [hostIdOf(device.id), device]));
    for (const { config } of hosts.peek()) if (config.device && !known.has(config.id)) dropHost(config.id);
    for (const [id, device] of known) {
      const url = local.url.replace(/\/v1\/ws$/, `/v1/devices/${device.id}/ws`);
      const config: HostConfig = { id, label: device.name, url, token: local.token, local: false, device: device.id };
      const now = hosts.peek().find((h) => h.config.id === id)?.config;
      if (!now) connect(config);
      else if (now.url !== url || now.token !== local.token) {
        forget(id);
        connect(config);
      } else if (now.label !== device.name) patchHost(id, { config });
    }
  });
}

/** Connects a device with its link. With `hostId` it is one that was here before. */
export async function connectDevice(link: string, hostId?: string): Promise<void> {
  const client = clientOf("local");
  const { device } = await client.request("device.connect", { link });
  const old = hostId ? hostOf(hostId)?.config : undefined;
  if (old?.old) {
    if (!savedHosts().some((h) => h.device === device.id)) {
      // Its name, and what is remembered for it, go on with the device.
      forget("d_" + device.id);
      saveHosts(savedHosts().map((h) => (h.id === old.id ? { id: h.id, device: device.id } : h)));
      forget(old.id);
      await client.request("device.rename", { deviceId: device.id, side: "known", name: old.label }).catch(report);
    } else dropHost(old.id);
    await dropSecret(old).catch(report);
  }
  syncDevices(await client.request("device.list"));
  const id = hostIdOf(device.id);
  if (hostOf(id)?.state === "failed") restart(id);
}

/** Deletes the token of a device from an earlier version. */
async function dropSecret(config: HostConfig): Promise<void> {
  await tauri()?.invoke("forget_host_secret", { id: config.id });
}

function dropHost(hostId: string): void {
  saveHosts(savedHosts().filter((h) => h.id !== hostId));
  forgetProfile(hostId);
  if (selected.peek()?.hostId === hostId) select(null);
  forget(hostId);
}

export async function removeHost(hostId: string): Promise<void> {
  const config = hostOf(hostId)?.config;
  if (!config || config.local) return;
  if (config.device) {
    await clientOf("local").request("device.remove", { deviceId: config.device, side: "known" }).catch((error) => {
      if (error.code !== "not_found") throw error;
    });
  } else await dropSecret(config);
  dropHost(hostId);
}

/** True for a device that only a new link connects again. */
export function needsLink(host: Host): boolean {
  return !!host.config.old || host.detail === "permission_denied";
}

export function connectionDetail(host: Host): string {
  if (host.detail === "old") return t("Not connected", "연결되지 않음");
  if (host.detail === "permission_denied") return t("The device doesn't let this computer in any more", "기기에서 이 컴퓨터를 삭제했습니다");
  if (host.detail === "unavailable") return t("No response", "응답 없음");
  if (host.detail === "unauthorized") return t("The token isn't right.", "토큰이 맞지 않습니다.");
  if (host.detail === "unsupported_protocol") return t("This version of workyd isn't compatible.", "workyd 버전이 호환되지 않습니다.");
  if (host.detail) return host.detail;
  if (host.state === "connecting") return t("Connecting…", "연결 중…");
  if (host.state === "open") return host.ready ? t("Connected", "연결됨") : t("Loading…", "불러오는 중…");
  return host.config.local ? t("No response. Check that workyd is running.", "응답이 없습니다. workyd 실행 상태를 확인하세요.") : t("No response", "응답 없음");
}

function restart(hostId: string): void {
  const config = hostOf(hostId)?.config;
  if (!config) return;
  batch(() => {
    forget(hostId);
    connect(config);
  });
}

export function reconnectHost(hostId: string) {
  const h = hostOf(hostId);
  if (!h) return;
  if (needsLink(h)) dialog.value = { kind: "host", hostId };
  // The others are reached through the daemon here.
  else if (h.config.local || hostOf("local")?.state !== "open") void retryLocal();
  else restart(hostId);
}

export async function chooseDirectory(directory?: string): Promise<string | null> {
  return (await tauri()?.invoke("choose_directory", { directory: directory || null, title: t("Choose a folder", "폴더 선택") })) as string | null;
}

/** Connects to the local daemon again with another token. */
export function setLocal(token: string, url = LOCAL_URL): void {
  if (!tauri()) save("localToken", token);
  const known = hostOf("local")?.config;
  if (known?.url === url && known.token === token) {
    // What is on the screen stays, as after any other loss of the connection.
    const client = clientOf("local");
    client.stop();
    client.start();
    return;
  }
  batch(() => {
    forget("local");
    connect({ id: "local", label: "local", url, token, local: true });
  });
}

export const LOCAL_URL = "ws://127.0.0.1:7433/v1/ws";

interface TauriInternals {
  invoke: (command: string, args?: Record<string, unknown>) => Promise<unknown>;
}

function tauri(): TauriInternals | undefined {
  return (window as unknown as { __TAURI_INTERNALS__?: TauriInternals }).__TAURI_INTERNALS__;
}

/** Finds the local daemon and connects to every known machine. */
export async function start(): Promise<void> {
  document.documentElement.dataset.theme = theme.value;
  const shell = tauri();
  // In a plain browser, during development, the page's address says
  // where the daemon is and what its token is.
  const params = new URLSearchParams(location.search);
  const where = shell ? { url: LOCAL_URL, token: "" } : { url: params.get("daemon") ?? LOCAL_URL, token: params.get("token") ?? load("localToken", "") };
  // The daemon can take long to start. Until then there is a host that says so.
  connect({ id: "local", label: "local", ...where, local: true }, !!shell);
  // Drops the tokens that the first versions kept here.
  saveHosts(savedHosts());
  for (const { id, label, url, device } of savedHosts()) if (!device) connect({ id, label: label || "?", url: url!, token: "", local: false, old: true });
  if (shell) await retryLocal();
}

let opening: Promise<void> | undefined;

/**
 * Finds the local daemon again, and starts it when it does not run. It can have
 * another address and token than before. `first` is done while nothing here is
 * connected to it.
 */
export function retryLocal(first?: () => Promise<unknown>): Promise<void> {
  const shell = tauri();
  if (!shell) {
    const { token, url } = hostOf("local")?.config ?? { token: "", url: LOCAL_URL };
    setLocal(token, url);
    return Promise.resolve();
  }
  const open = async () => {
    clients.get("local")?.stop();
    patchHost("local", { state: "connecting", detail: "" });
    await first?.().catch(report);
    try {
      const [url, token] = await shell.invoke("local_connection") as [string, string];
      setLocal(token, url);
    } catch (error) {
      // It stays with the device for as long as it is so.
      patchHost("local", { state: "failed", detail: messageFor(error) });
      report(error);
    }
  };
  return opening ??= open().finally(() => { opening = undefined; });
}

window.addEventListener("focus", () => (now.value = Date.now()));

// ---- What is shown ----

function describe(host: Host, project: Project, tree: Worktree, all: Session[], seenAt: Record<string, number>): Workspace {
  // The daemon says which worktree a session is in, spelled as the worktree
  // itself is.
  const mine = all.filter((s) => s.worktree === tree.path);
  // An agent started by hand in a shell shows itself by what it reports.
  const agents = mine.filter((s) => !isShell(s) || s.state);
  const states = agents.map((s) => statusOf(s, seenAt[s.id] ?? 0));
  const status = worst(states);
  const latest = agents.map((s, i) => ({ s, first: states[i] === status }))
    .sort((a, b) => Number(b.first) - Number(a.first) || b.s.activityAt.localeCompare(a.s.activityAt))[0]?.s;
  const branch = tree.branch ?? t("Detached HEAD", "분리된 HEAD");
  return {
    key: workspaceKey({ hostId: host.config.id, path: tree.path }),
    hostId: host.config.id,
    projectId: project.id,
    path: tree.path,
    host,
    project,
    tree,
    name: baseName(tree.path),
    branch,
    sessions: mine,
    status,
    title: tree.title || (latest ? titleOf(latest) : tree.branch ?? baseName(tree.path)),
    agent: latest,
    crew: agents.filter((s) => s.status !== "exited" || s.asleep),
    activityAt: latest?.activityAt ?? "",
  };
}

export const groups = computed<ProjectGroup[]>(() => {
  const byName = new Map<string, ProjectGroup>();
  for (const host of hosts.value) {
    const hostSessions = sessions.value[host.config.id] ?? [];
    // Two on one device are two projects, whatever they are called.
    const names = namesApart(projects.value[host.config.id] ?? []);
    for (const known of projects.value[host.config.id] ?? []) {
      const name = names.get(known.id);
      const project = name ? { ...known, name } : known;
      let group = byName.get(project.name);
      if (!group) {
        group = { name: project.name, members: [], workspaces: [] };
        byName.set(project.name, group);
      }
      group.members.push({ host, project });
      for (const tree of project.worktrees) {
        group.workspaces.push(describe(host, project, tree, hostSessions, seen.value));
      }
    }
  }
  const result = [...byName.values()];
  // Where something runs comes first, and the main worktree after the others.
  const place = (w: Workspace) => (w.agent ? 0 : w.sessions.length ? 1 : w.tree.main ? 3 : 2);
  for (const group of result) group.workspaces.sort((a, b) => place(a) - place(b));
  if (prefs.value.sort === "name") result.sort((a, b) => a.name.localeCompare(b.name, "ko"));
  if (prefs.value.sort === "attention") {
    const rank = { wait: 0, done: 1, run: 2, idle: 3 };
    for (const group of result) group.workspaces.sort((a, b) => rank[a.status] - rank[b.status] || b.activityAt.localeCompare(a.activityAt));
    result.sort((a, b) => rank[a.workspaces[0]?.status ?? "idle"] - rank[b.workspaces[0]?.status ?? "idle"]);
  }
  const first = (keys: string[]) => (keys.some((key) => pinned.value[key]) ? 0 : 1);
  for (const group of result) group.workspaces.sort((a, b) => first([a.key]) - first([b.key]));
  return result.sort((a, b) => first(keysOf(a)) - first(keysOf(b)));
});

/** Whether a task was put away, by itself or with its project. */
export const isAway = (ws: Workspace): boolean => !!archived.value[ws.key] || !!archived.value[projectKey(ws.host, ws.project)];
export const keysOf = (group: ProjectGroup): string[] => group.members.map(({ host, project }) => projectKey(host, project));

/** Of several agents in a task, the one that was looked at last. */
export function leadOf(ws: Workspace): Session | undefined {
  if (ws.crew.length < 2) return;
  const tabs = [activeTab.value[ws.key], ...(layouts.value[ws.key]?.recent ?? [])];
  for (const tab of tabs) {
    const agent = ws.crew.find((session) => "s:" + session.id === tab);
    if (agent) return agent;
  }
  return ws.crew[0];
}

export const allWorkspaces = computed<Workspace[]>(() => groups.value.flatMap((g) => g.workspaces));

export const current = computed<Workspace | null>(() => {
  const ref = selected.value;
  if (!ref) return null;
  return (
    allWorkspaces.value.find(
      (w) => w.hostId === ref.hostId && samePath(w.path, ref.path, w.host.os),
    ) ?? null
  );
});

/** Whether a worktree is set apart from the tasks: other tools made it, and
 * nobody has worked in it here. */
export const apart = (ws: Workspace) => !!ws.tree.foreign && !pinned.value[ws.key] && !ws.sessions.length && ws.key !== current.value?.key;

// It is a task from when it is opened.
computed(() => (current.value?.tree.foreign && current.value.host.ready ? current.value.key : "")).subscribe((key) => {
  const ws = key ? current.peek() : null;
  if (ws) void clientOf(ws.hostId).request("worktree.keep", { projectId: ws.projectId, path: ws.path }).catch(report);
});

export interface Tab {
  id: string;
  kind: "session" | "file" | "review";
  session?: Session;
  path?: string;
}

export const tabs = computed<Tab[]>(() => {
  const ws = current.value;
  if (!ws) return [];
  const sessionTabs: Tab[] = ws.sessions.map((s) => ({ id: "s:" + s.id, kind: "session", session: s }));
  const files: Tab[] = (fileTabs.value[ws.key] ?? []).map((p) => ({ id: "f:" + p, kind: "file", path: p }));
  const review: Tab[] = reviews.value[ws.key] ? [{ id: REVIEW_TAB, kind: "review" }] : [];
  return [...sessionTabs, ...files, ...review];
});

export const panes = computed(() => {
  const key = current.value?.key ?? "";
  return arrange(tabs.value, layouts.value[key] ?? {}, activeTab.value[key]);
});

/** The task whose empty line is shown over its tabs, by key. */
export const blank = signal("");

export const frontTab = computed(() => (current.value && blank.value === current.value.key ? null : panes.value.front ?? null));

export const counts = computed(() => {
  const all = allWorkspaces.value;
  return {
    wait: all.filter((w) => w.status === "wait").length,
    run: all.filter((w) => w.status === "run").length,
    remote: all.filter((w) => !w.host.config.local).length,
  };
});

export { agentOf, modelOf, titleOf };

// ---- What the user does ----

export function select(ws: WorkspaceRef | null): void {
  if (ws) settings.value = openTeam.value = null;
  blank.value = reached = "";
  selected.value = ws ? { hostId: ws.hostId, projectId: ws.projectId, path: ws.path } : null;
}

export function showTab(ws: Workspace, tabId: string): void {
  blank.value = "";
  if (activeTab.peek()[ws.key] === tabId) return;
  const layout = layouts.peek()[ws.key] ?? {};
  batch(() => {
    const right = layout.right?.includes(tabId);
    const field = frontKey(layout.low?.includes(tabId) ? right ? "sideLow" : "mainLow" : right ? "side" : "main");
    const recent = [tabId, ...(layout.recent ?? []).filter((id) => id !== tabId)].slice(0, 32);
    setLayout(ws, { ...layout, [field]: tabId, recent });
    activeTab.value = { ...activeTab.peek(), [ws.key]: tabId };
  });
}

function setLayout(ws: Workspace, layout: PaneLayout): void {
  layouts.value = { ...layouts.peek(), [ws.key]: layout };
}

/** The tab of a terminal below that was just asked for. It is drawn a moment later. */
let reached = "";
/**
 * Whether a terminal that was just drawn gets the focus. Several can be drawn at
 * once, and the last one is not the one that is meant.
 */
export function takesKeys(sessionId: string): boolean {
  const id = "s:" + sessionId;
  if (reached === id) {
    reached = "";
    return true;
  }
  return frontTab.peek()?.id === id || panes.peek().dock?.id === id && document.activeElement === document.body;
}

export function moveTab(ws: Workspace, id: string, to: Pane | "dock", before?: string): void {
  if (ws.key !== current.peek()?.key || before === id) return;
  const layout = layouts.peek()[ws.key] ?? {};
  const next = placeTab(tabs.peek(), layout, id, to, before);
  if (to === "dock" && panes.peek().dock?.id !== id) reached = id;
  batch(() => {
    setLayout(ws, next);
    if (to !== "dock") showTab(ws, id);
  });
}

/**
 * Puts what was dragged into a group: among its tabs, in front of another or with
 * null at the end, or into a part of it that it then has for itself.
 */
export function dropAt(ws: Workspace, { key, tab, path }: Dragged, to: Pane, at: { before: string | null } | { edge?: Edge }): void {
  if (key !== ws.key || ws.key !== current.peek()?.key) return;
  batch(() => {
    if (path) openFile(ws, path);
    const id = tab ?? activeTab.peek()[ws.key];
    if (!id || !tabs.peek().some((tab) => tab.id === id)) return;
    if ("before" in at) moveTab(ws, id, to, at.before ?? undefined);
    else {
      setLayout(ws, splitTab(tabs.peek(), layouts.peek()[ws.key] ?? {}, id, to, at.edge));
      showTab(ws, id);
    }
  });
}

export function mergePanes(ws: Workspace): void {
  setLayout(ws, { ...layouts.peek()[ws.key], right: [], low: [] });
}

/** Hiding the terminals returns them to the tab strip without stopping them. */
export function hideDock(ws: Workspace): void {
  const { docks, dock } = panes.peek();
  setLayout(ws, { ...layouts.peek()[ws.key], docks: [], dock: undefined, parked: docks.map((tab) => tab.id).sort((id) => id === dock?.id ? -1 : 0) });
}

/** Brings back the terminals that were hidden last. False when none is left. */
export function showDock(ws: Workspace): boolean {
  const layout = layouts.peek()[ws.key];
  const docks = (layout?.parked ?? []).filter((id) => tabs.peek().some((tab) => tab.id === id));
  if (!docks.length) return false;
  reached = docks[0]!;
  setLayout(ws, { ...layout, docks, dock: docks[0], parked: [] });
  return true;
}

export function markSeen(sessionId: string): void {
  seen.value = { ...seen.value, [sessionId]: Date.now() };
}

export function openFile(ws: Workspace, path: string): void {
  const open = fileTabs.value[ws.key] ?? [];
  if (!open.some((p) => samePath(p, path, ws.host.os))) {
    fileTabs.value = { ...fileTabs.value, [ws.key]: [...open, path] };
  }
  const kept = (fileTabs.value[ws.key] ?? []).find((p) => samePath(p, path, ws.host.os)) ?? path;
  showTab(ws, "f:" + kept);
}

export function closeFile(ws: Workspace, path: string): void {
  const open = fileTabs.value[ws.key] ?? [];
  if (!open.includes(path)) return;
  dropTab(ws, "f:" + path, () => {
    fileTabs.value = { ...fileTabs.value, [ws.key]: open.filter((p) => p !== path) };
  });
}

/** Shows a changed file's difference in the review tab. */
export function reviewFile(ws: Workspace, file: string, staged: boolean): void {
  batch(() => {
    reviews.value = { ...reviews.peek(), [ws.key]: { file, staged } };
    showTab(ws, REVIEW_TAB);
  });
}

export function closeReview(ws: Workspace): void {
  if (!reviews.peek()[ws.key]) return;
  dropTab(ws, REVIEW_TAB, () => {
    const { [ws.key]: _, ...rest } = reviews.peek();
    reviews.value = rest;
  });
}

/** Takes a tab away and shows the one beside it. */
function dropTab(ws: Workspace, id: string, remove: () => void): void {
  const { groups, fronts, front } = panes.peek();
  const pane = paneOf(groups, id);
  // The last one of a group leaves its place to another group.
  const next = pane && neighbor(groups[pane], id) || PANES.map((other) => fronts[other]?.id).find((other) => other && other !== id);
  const layout = layouts.peek()[ws.key];
  batch(() => {
    if (layout) setLayout(ws, withoutTab(tabs.peek(), layout, id));
    remove();
    if (front?.id === id && next) showTab(ws, next);
  });
}

/** Runs an ended session again, in the tab it already has. An agent goes on
 * with its conversation, unless there was nothing said in it. */
export async function restartSession(hostId: string, sessionId: string, resume = false): Promise<void> {
  const start = (more = {}) => clientOf(hostId).request("session.restart", { sessionId, ...more });
  await start(resume ? { resume } : {}).catch((error) => {
    if (!resume || error.code !== "not_found" || !String(error.message).includes("not saved")) throw error;
    return start();
  });
}

/** Opens the next workspace whose agent waits for an answer. */
export function nextWaiting(): void {
  const waiting = allWorkspaces.peek().filter((w) => w.status === "wait");
  const at = waiting.findIndex((w) => w.key === current.peek()?.key);
  const next = waiting[(at + 1) % waiting.length];
  if (!next) return;
  select(next);
  if (next.agent) showTab(next, "s:" + next.agent.id);
}

export function parallelEdits(host: Host, request: string) {
  return supports(host, "run.strictPaths") && (host.runSlots ?? 0) >= 2 ? splitRequest(request) : undefined;
}

async function startParallel(ws: Workspace, command: string[], request: string, edits: Edit[], statusLine: boolean) {
  const start = performance.now();
  try {
    const client = clientOf(ws.hostId);
    const hello = client.hello;
    const status = await client.request("git.status", { path: ws.path });
    if (!hello || client.hello !== hello) throw new Error(t("Reconnect first.", "먼저 다시 연결하세요."));
    if (!status.head || status.truncated || status.files.length) {
      say(t("Keeping local changes in one session", "커밋되지 않은 변경을 포함해 한 세션에서 진행합니다"));
      return startSession(ws, command, "main", statusLine, request);
    }
    const plan = parallelPlan(ws.projectId, status.head, edits, command, hello.runSlots!, hello.capabilities?.includes("worker.inbox"));
    const receipt = await submitPlan(client, plan);
    rememberOrigin(receipt.runId, ws.key);
    runChanged(ws.hostId, receipt);
    recordLaunch(start);
    say(t("Started in separate branches", "별도 브랜치에서 작업을 시작했습니다"));
    return true;
  } catch (error) {
    report(error);
    return false;
  }
}

/** Only launches made from the agent picker can enable CLI integrations.
 * Manual commands, shell sessions and existing --settings are left intact. */
export function startLauncher(
  ws: Workspace, id: string, target: Pane | "dock" = "main", command = agentCommand(ws.host, id, optionsFor(ws.host, id)), task?: string, account?: string, split = true, files: string[] = [],
) {
  if ((task || files.length) && !canRequest(ws.host, id, command, !!overrides(ws.hostId)[id])) {
    report(new Error(t("This launcher cannot start a request.", "이 실행 설정으로 요청을 보낼 수 없습니다.")));
    return Promise.resolve(false);
  }
  const statusLine = id === "claude" && showsUsage(ws.hostId, "claude") &&
    !!ws.host.info?.claudeStatusLine && canIntegrateClaude(command);
  // A plan has no account of its own: its workers get the project's. Files are for one session.
  const edits = task && !account && split && !files.length ? parallelEdits(ws.host, task) : undefined;
  if (edits && command && task) return startParallel(ws, command, task, edits, statusLine);
  return startSession(ws, command, target, statusLine, task, account, files);
}

export async function startSession(ws: Workspace, command?: string[], target: Pane | "dock" = "main", statusLine = false, task?: string, account?: string, files: string[] = []): Promise<boolean> {
  try {
    const start = performance.now();
    const result = await clientOf(ws.hostId).request("session.create", {
      ...(task || files.length ? { task: task ?? "" } : {}),
      ...(files.length ? { files } : {}),
      cwd: ws.path,
      cols: 100,
      rows: 30,
      command: command ?? launcherCommand(ws.hostId, "shell"),
      ...(statusLine ? { claudeStatusLine: true } : {}),
      ...(account ? { account } : {}),
    });
    if (task) recordLaunch(start);
    const created = result.session;
    if (!sessions.peek()[ws.hostId]?.some((s) => s.id === created.id)) {
      onEvent(ws.hostId, { event: "session.created", data: result });
    }
    const id = "s:" + created.id;
    if (target === "main" || current.peek()?.key !== ws.key) showTab(ws, id);
    else moveTab(ws, id, target);
    return true;
  } catch (error) {
    report(error);
    return false;
  }
}

export async function closeSession(hostId: string, sessionId: string): Promise<void> {
  try {
    await clientOf(hostId).request("session.close", { sessionId });
  } catch (error) {
    report(error);
  }
}

// Git can outlast the polling interval on large worktrees. Only a real
// change can schedule a follow-up while a status request is in flight.
const gitRequests = new Map<string, Promise<void>>();
const gitInvalidated = new Set<string>();

export function refreshGit(ws: { hostId: string; path: string }, poll = false): Promise<void> {
  const key = workspaceKey(ws);
  const pending = gitRequests.get(key);
  if (pending) {
    if (!poll) gitInvalidated.add(key);
    return pending;
  }
  const request = async () => {
    do {
      gitInvalidated.delete(key);
      try {
        const status = await clientOf(ws.hostId).request("git.status", { path: ws.path });
        if (gitErrors.peek()[key]) gitErrors.value = { ...gitErrors.peek(), [key]: "" };
        gitStatus.value = { ...gitStatus.peek(), [key]: status };
      } catch (error) {
        gitErrors.value = { ...gitErrors.peek(), [key]: messageFor(error) };
        gitStatus.value = { ...gitStatus.peek(), [key]: null };
      }
    } while (gitInvalidated.has(key));
  };
  const work = request().finally(() => gitRequests.delete(key));
  gitRequests.set(key, work);
  return work;
}

// An empty or incomplete connection list during startup is not an empty daemon.
const initialConnections = signal(false);

/** Drops what is remembered about sessions that no longer exist. */
export function prune(): void {
  if (!initialConnections.value || !hosts.value.length || hosts.value.some((host) => !host.ready)) return;
  const alive = new Set(Object.values(sessions.value).flatMap((list) => list.map((s) => s.id)));
  const kept = Object.fromEntries(Object.entries(seen.value).filter(([id]) => alive.has(id)));
  if (Object.keys(kept).length !== Object.keys(seen.value).length) seen.value = kept;
}
