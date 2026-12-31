// JSON messages. See ../README.md for the meaning of each one.
// The Go side lives in daemon/internal/protocol. Change both together.
import type { AccountList, AccountMethods } from "./accounts.ts";
import type { DeviceEvents, DeviceMethods } from "./devices.ts";
import type { AgentChanged, AgentMethods, AgentOutput, SessionAgent } from "./agent.ts";
import type { FolderEvents, FolderMethods } from "./folders.ts";
import type { ManagedSession, RunCommands, RunQueries, RunReceipt } from "./runs.ts";
import type { Team, TeamMethods } from "./team.ts";

/** Newest protocol version this package speaks. */
export const PROTOCOL_VERSION = 1;
/** Oldest protocol version this package speaks. */
export const MIN_PROTOCOL_VERSION = 1;

/** An inclusive range of protocol versions. */
export interface VersionRange {
  min: number;
  max: number;
}

/** Response of `GET /v1/health`. */
export interface Health {
  name: string;
  version: string;
  protocol: VersionRange;
}

export type ErrorCode =
  | "unauthorized"
  | "unsupported_protocol"
  | "invalid_request"
  | "unknown_method"
  | "not_found"
  | "spawn_failed"
  | "already_exists"
  | "not_empty"
  | "permission_denied"
  | "conflict"
  | "io_error"
  | "not_a_repository"
  | "git_failed"
  | "in_use"
  | "busy"
  | "unavailable"
  | "limit_reached"
  | "internal";

export interface ProtocolError {
  code: ErrorCode;
  message: string;
  /** For `unsupported_protocol`, the daemon's own VersionRange. */
  data?: unknown;
}

export type HostOS = "windows" | "linux" | "darwin";

export type SessionStatus = "running" | "exited";

/** Whether a session's process is producing output. */
export type Activity = "busy" | "idle";

/** What a session's program says about itself. */
export type SessionState = "working" | "waiting" | "done";

export interface Session {
  managed?: ManagedSession;
  /** An unanswered question from this process, never a shell command. */
  question?: { id: string; message: string; waiting: boolean };
  id: string;
  name: string;
  cwd: string;
  command: string[];
  status: SessionStatus;
  /** Null while it runs, and when the daemon went down before it ended. */
  exitCode: number | null;
  cols: number;
  rows: number;
  /** Client id of the size owner, or null when nobody owns the size. */
  sizeOwner: string | null;
  /** `path` of the worktree that `cwd` is in, or null when it is in none. */
  worktree: string | null;
  /** RFC 3339, UTC. */
  createdAt: string;
  /** The window title the program last set, or "". */
  title: string;
  activity: Activity;
  /** When `activity` last changed. RFC 3339, UTC. */
  activityAt: string;
  /** Null while the program has not reported one. */
  state: SessionState | null;
  /** When the program last reported a state. RFC 3339, UTC. */
  stateAt: string | null;
  /** The model the program says it uses, or "". */
  model: string;
  /** Id of the account the session's agent runs with. */
  account?: string;
  /** Id of the conversation the agent is in, when it can go on with it. */
  conversation?: string;
  /** The agent's last turn ended because its account had reached a limit. */
  limited?: boolean;
  /** `agent.open` can show the conversation of the agent. */
  readable?: boolean;
  /** It will be able to, once the agent has started. Until then only the terminal
   * shows what the agent may ask. */
  opening?: boolean;
  /** The subagents that run now. */
  agents?: SessionAgent[];
  /** The daemon ended the agent because it had nothing to do. The session is
   * exited, and goes on with `session.restart` and `resume`. */
  asleep?: boolean;
}

/** Body of `POST /v1/report/<key>`. What is left out stays as it was. */
export interface Report {
  /** "none" takes back the state and the model. */
  state?: SessionState | "none";
  model?: string;
  /** Id of the conversation the agent is in. */
  conversation?: string;
  /** Whether the last turn ended because the account had reached a limit. */
  limited?: boolean;
  /** Goes with the state: nothing is left in the background or scheduled. */
  settled?: boolean;
}

/** A git repository the daemon has been told about. */
export interface Project {
  id: string;
  name: string;
  /** The main worktree, or the repository itself when it is bare. */
  path: string;
  /** The worktrees whose directory exists, the main one first. */
  worktrees: Worktree[];
}

export interface Worktree {
  path: string;
  /** Null when no branch is checked out. */
  branch: string | null;
  main: boolean;
  /** What is being worked on there, or "". */
  title: string;
  /** Made without Worky, and nobody has worked in it here. */
  foreign?: boolean;
}

export interface WorktreeCreateParams {
  projectId: string;
  branch: string;
  /** The commit a new branch starts from. */
  base?: string;
  /** Where to put the worktree. The daemon picks a place without it. */
  path?: string;
}

export interface WorktreeRemoveParams {
  projectId: string;
  path: string;
  /** Remove it even if it holds changes that are not committed. */
  force?: boolean;
}

/** The most file content one `fs.read` or `fs.write` carries, in bytes. */
export const MAX_FILE_CHUNK = 512 * 1024;

export type FileType = "file" | "dir" | "other";

export interface FsEntry {
  name: string;
  /** For a link, what it leads to. */
  type: FileType;
  link: boolean;
  /** True for a directory that holds a Git checkout. */
  repo?: boolean;
  /** The branch that checkout is on. Absent when it is on none. */
  branch?: string;
}

export interface FsListResult {
  path: string;
  entries: FsEntry[];
  /** True when the directory has more entries than fit in one message. */
  truncated: boolean;
}

export interface FsStatResult {
  path: string;
  type: FileType;
  link: boolean;
  size: number;
  /** RFC 3339, UTC. */
  mtime: string;
  version: string;
}

export interface FsReadParams {
  path: string;
  offset?: number;
  length?: number;
}

export interface FsReadResult {
  /** Base64 of the bytes read. */
  data: string;
  /** Size of the whole file. */
  size: number;
  version: string;
}

export interface FsWriteParams {
  path: string;
  /** Base64 of the bytes to write. */
  data: string;
  /** Write only if the file is at this version. */
  expect?: string;
  /** Write only if nothing is at `path`. */
  exclusive?: boolean;
  /** Add to the end instead of replacing the contents. */
  append?: boolean;
}

export type SearchKind = "name" | "content";

export interface FsSearchParams {
  root: string;
  query: string;
  kind: SearchKind;
  caseSensitive?: boolean;
  limit?: number;
}

/** One line that matched a content search. */
export interface SearchMatch {
  /** Relative to the root, with forward slashes. */
  path: string;
  /** Counted from 1. */
  line: number;
  /** The line, cut short when it is long. */
  text: string;
  /** Where the match is in `text`, as string indexes. */
  start: number;
  end: number;
}

export interface FsSearchResult {
  /** What a name search found, if anything. Relative to the root, with forward slashes. */
  files?: string[];
  /** What a content search found, if anything. */
  matches?: SearchMatch[];
  truncated: boolean;
}

/**
 * One changed file. `index` and `worktree` are git's status letters: "." for
 * a side that is unchanged and "?" for a file git does not track.
 */
export interface GitFile {
  /** Relative to the worktree's root, with forward slashes. */
  path: string;
  origPath?: string;
  index: string;
  worktree: string;
  /** Lines added and removed against HEAD. Both 0 for a binary file. */
  added: number;
  removed: number;
}

export interface GitStatus {
  /** The worktree the path belongs to. */
  root: string;
  /** Null when no branch is checked out. */
  branch: string | null;
  head: string;
  upstream: string | null;
  ahead: number;
  behind: number;
  files: GitFile[];
  /** True when there are more files than fit in one message. */
  truncated: boolean;
}

export interface GitFilesParams {
  path: string;
  /** Relative to the worktree's root. */
  files: string[];
}

/** One side of one changed file, named as `git.status` names it. */
export interface GitDiffParams {
  path: string;
  file: string;
  origPath?: string;
  /** What is staged, instead of what is not. */
  staged?: boolean;
}

export interface GitDiffResult {
  /** Base64 of the patch. Empty when this side has no change. */
  patch: string;
  binary: boolean;
  /** True when the patch was cut short. */
  truncated: boolean;
}

export interface GitBranch {
  /** With the remote's name in front for a remote's branch. */
  name: string;
  remote: boolean;
  /** Time of its last commit. RFC 3339. */
  committedAt: string;
  /** The worktree that has it checked out, or null. */
  worktree: string | null;
}

export interface GitBranchesResult {
  /** The one committed to last first. */
  branches: GitBranch[];
  truncated: boolean;
}

export interface FsChanged {
  watch: number;
  /** The entries that changed. Absent when too much happened to tell. */
  names?: string[];
  /** True when the directory is gone and the watch is over. */
  ended?: boolean;
}

export interface HelloParams {
  /** The versions the client speaks. The daemon picks the highest it shares. */
  protocol: VersionRange;
  token: string;
  client: { name: string; version: string };
}

export interface HelloResult {
  /** Installed agents accepting a direct task through session.create. */
  taskAgents?: string[];
  storeId?: string;
  capabilities?: string[];
  runSlots?: number;
  /** The version the daemon picked for this connection. */
  protocol: number;
  clientId: string;
  daemon: { name: string; version: string };
  host: { hostname: string; os: HostOS };
}

export interface SessionCreateParams {
  /** Only the explicit Claude launcher can request a per-session status line. */
  claudeStatusLine?: boolean;
  cwd: string;
  cols: number;
  rows: number;
  /** Argument vector. Omit to run the user's default shell. */
  command?: string[];
  /** Only with a hello.taskAgents launcher. task.options.v1 accepts the built-in launch options. */
  task?: string;
  /** Files that go along with `task`, which can be empty then. They are in
   * `HostInfo.uploads`, and are moved to the session. With `task.files.v1`. */
  files?: string[];
  env?: Record<string, string>;
  name?: string;
  /** Id of the account to use. Omit for the one set for `cwd`. */
  account?: string;
}

export interface SessionRestartParams {
  sessionId: string;
  /** Runs this in place of the session's command. */
  command?: string[];
  /** Id of the account to use from now on. Omit to keep the one there is. */
  account?: string;
  /** Goes on with the session's `conversation`. */
  resume?: boolean;
}

export interface TerminalAttachParams {
  sessionId: string;
  /** Offset just past the last byte the client processed. Resumes there. */
  fromOffset?: number;
  /** Most history wanted, in bytes, when the stream starts with a reset. */
  backlog?: number;
}

export interface TerminalAttachResult {
  channel: number;
  /** End of the log at the moment of attaching. */
  head: number;
}

export interface TerminalResizeParams {
  channel: number;
  cols: number;
  rows: number;
}

type Empty = Record<string, never>;

/** A model one of the host's agents says it can use. */
export interface AgentModel {
  id: string;
  name: string;
  /** The efforts it takes, the least first. */
  efforts: string[];
  /** The one it uses when none is set. */
  effort?: string;
  /** Whether it has a faster tier. */
  fast: boolean;
}

/** What an agent uses for what it is not started with, as far as the settings
 * that its user keeps for all projects say. */
export interface AgentDefaults {
  model?: string;
  effort?: string;
  /** By the id of a model, for an agent that keeps one for each. It is "" for a
   * model that the settings know without one. */
  efforts?: Record<string, string>;
}

export interface HostInfo {
  /** By program name. */
  defaults?: Record<string, AgentDefaults>;
  /** By program name. Only agents that keep such a list are in it. */
  models?: Record<string, AgentModel[]>;
  claudeStatusLine?: string;
  programs: Record<string, string>;
  shell: string;
  /** What hello says, as it is now. A daemon that has only told it there has no such field. */
  taskAgents?: string[];
  /** Minutes an agent rests before it is put to sleep, or 0 for never. */
  sleepAfter?: number;
  /** The directory for files that go along with the task of a new session. */
  uploads?: string;
}

export interface Repository {
  root: string;
  worktree: string;
  branch: string | null;
  count: number;
}

export interface GitRemote {
  remotes: string[];
  remote: string;
  fetchUrl: string;
  pushUrl: string;
  head: string;
  branch: string;
  target: string;
  tracking: string;
  dirty: boolean;
  known: boolean;
  ahead: number;
  behind: number;
  outgoing: string[];
  incoming: string[];
}

export interface GitSyncParams {
  path: string;
  remote: string;
  action: "fetch" | "pull" | "push";
  address: string;
  branch: string;
  target: string;
  head: string;
}

export interface RateWindow {
  usedPercent: number | null;
  windowDurationMins?: number;
  resetsAt?: number;
}

/** Every method, with its params and result. */
export interface Methods extends RunCommands, RunQueries, AccountMethods, AgentMethods, TeamMethods, DeviceMethods, FolderMethods {
  "host.info": { params: Empty; result: HostInfo };
  "project.inspect": { params: { path: string }; result: Repository };
  "project.init": { params: { path: string; branch: string; existing: boolean }; result: { project: Project } };
  "project.clone": { params: { source: string; path: string }; result: { project: Project } };
  "usage.codex": { params: Empty; result: { primary: RateWindow | null; secondary: RateWindow | null } };
  "usage.agy": { params: Empty; result: { primary: RateWindow | null; secondary: RateWindow | null } };
  hello: { params: HelloParams; result: HelloResult };
  "daemon.stop": { params: Empty; result: Empty };
  "session.list": { params: Empty; result: { sessions: Session[] } };
  "session.create": { params: SessionCreateParams; result: { session: Session } };
  "session.answer": { params: { sessionId: string; decisionId: string; choice: string }; result: Empty };
  "session.rename": { params: { sessionId: string; name: string }; result: Empty };
  "session.restart": { params: SessionRestartParams; result: { session: Session } };
  "session.close": { params: { sessionId: string }; result: Empty };
  "session.sleepAfter": { params: { minutes: number }; result: Empty };
  "terminal.attach": { params: TerminalAttachParams; result: TerminalAttachResult };
  "terminal.detach": { params: { channel: number }; result: Empty };
  "terminal.resize": { params: TerminalResizeParams; result: Empty };
  "project.list": { params: Empty; result: { projects: Project[] } };
  "project.add": { params: { path: string }; result: { project: Project } };
  "project.rename": { params: { projectId: string; name: string }; result: Empty };
  "project.remove": { params: { projectId: string }; result: Empty };
  "worktree.create": { params: WorktreeCreateParams; result: { worktree: Worktree } };
  "worktree.keep": { params: { projectId: string; path: string }; result: Empty };
  "worktree.rename": { params: { projectId: string; path: string; title: string }; result: Empty };
  "worktree.remove": { params: WorktreeRemoveParams; result: Empty };
  "fs.roots": { params: Empty; result: { roots: string[]; home: string } };
  "fs.list": { params: { path: string }; result: FsListResult };
  "fs.stat": { params: { path: string }; result: FsStatResult };
  "fs.read": { params: FsReadParams; result: FsReadResult };
  "fs.save": {
    params: { path: string; upload: string; data: string; offset: number; size: number; expect?: string; exclusive?: boolean };
    result: { size: number; version: string };
  };
  "fs.write": { params: FsWriteParams; result: { size: number; version: string } };
  "fs.mkdir": { params: { path: string }; result: Empty };
  "fs.rename": { params: { from: string; to: string }; result: Empty };
  "fs.remove": { params: { path: string; recursive?: boolean }; result: Empty };
  "fs.watch": { params: { path: string }; result: { watch: number } };
  "fs.unwatch": { params: { watch: number }; result: Empty };
  "fs.search": { params: FsSearchParams; result: FsSearchResult };
  "git.remote": { params: { path: string; remote?: string }; result: GitRemote };
  "git.remoteAdd": { params: { path: string; remote: string; address: string }; result: Empty };
  "git.sync": { params: GitSyncParams; result: { changed: boolean; trackingFailed: boolean } };
  "git.status": { params: { path: string }; result: GitStatus };
  "git.stage": { params: GitFilesParams; result: Empty };
  "git.unstage": { params: GitFilesParams; result: Empty };
  "git.commit": { params: { path: string; message: string }; result: { head: string } };
  "git.diff": { params: GitDiffParams; result: GitDiffResult };
  "git.discard": { params: GitFilesParams; result: Empty };
  "git.branches": { params: { path: string }; result: GitBranchesResult };
  "git.fetch": { params: { path: string }; result: Empty };
  "git.pull": { params: { path: string }; result: Empty };
  "git.push": { params: { path: string }; result: Empty };
  "git.watch": { params: { path: string }; result: { watch: number } };
  "git.unwatch": { params: { watch: number }; result: Empty };
}

export type Method = keyof Methods;

/** Every event, with its data. */
export interface Events extends DeviceEvents, FolderEvents {
  "run.changed": RunReceipt;
  "account.changed": AccountList;
  "agent.changed": AgentChanged;
  "agent.output": AgentOutput;
  "team.changed": { team: Team };
  "team.removed": { teamId: string };
  "session.created": { session: Session };
  "session.updated": { session: Session };
  "session.closed": { sessionId: string };
  "project.added": { project: Project };
  "project.updated": { project: Project };
  "project.removed": { projectId: string };
  "fs.changed": FsChanged;
  "git.changed": { watch: number };
}

export type EventName = keyof Events;

/** `params` may be left out for a method that takes none. */
export type Request<M extends Method = Method> = {
  [K in M]: Methods[K]["params"] extends Empty
    ? { id: number; method: K; params?: Empty }
    : { id: number; method: K; params: Methods[K]["params"] };
}[M];

export type Response<M extends Method = Method> =
  | { id: number; result: Methods[M]["result"] }
  | { id: number; error: ProtocolError };

export type EventMessage<E extends EventName = EventName> = {
  [K in E]: { event: K; data: Events[K] };
}[E];

/** Any JSON message the daemon can send. */
export type ServerMessage = Response | EventMessage;
