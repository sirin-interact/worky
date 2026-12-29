// What the app can say about a session from its command line and activity.
// Nothing here is special to one agent: an agent is any program that is not a
// shell, and the known names only add a nicer label and mark.

import type { Session } from "@worky/protocol";

import { t } from "./i18n.ts";

export type Status = "wait" | "run" | "done" | "idle";

export const STATUS_LABEL: Record<Status, () => string> = {
  wait: () => t("Needs input", "입력 대기"),
  run: () => t("Running", "실행 중"),
  done: () => t("Done", "완료"),
  idle: () => t("Idle", "쉬는 중"),
};

export interface AgentKind {
  id: string;
  name: string;
}

const TERMINAL: AgentKind = { id: "shell", get name() { return t("Terminal", "터미널"); } };

const KNOWN: AgentKind[] = [
  { id: "claude", name: "Claude Code" },
  { id: "codex", name: "Codex CLI" },
  { id: "agy", name: "Antigravity CLI" },
  { id: "gemini", name: "Gemini CLI" },
];

const SHELLS = new Set([
  "sh", "bash", "zsh", "fish", "dash", "ksh", "nu", "pwsh", "powershell", "cmd", "xonsh", "elvish",
]);

function programName(arg: string): string {
  const base = arg.slice(Math.max(arg.lastIndexOf("/"), arg.lastIndexOf("\\")) + 1);
  return base.replace(/\.(exe|cmd|bat|ps1|js|mjs)$/i, "").toLowerCase();
}

export function isShell(session: Session): boolean {
  return SHELLS.has(programName(session.command[0] ?? ""));
}

export function agentOf(session: Session): AgentKind {
  if (isShell(session)) return TERMINAL;
  // The first word can be a launcher such as npx, so look a little further.
  for (const arg of session.command.slice(0, 3)) {
    const name = programName(arg);
    const known = KNOWN.find((k) => name === k.id || name.startsWith(k.id + "-"));
    if (known) return known;
  }
  return { id: "agent", name: programName(session.command[0] ?? "") || t("Agent", "에이전트") };
}

/** The model named on the command line, or "". */
export function modelOf(session: Session): string {
  if (session.model) return session.model;
  const args = session.command;
  for (let i = 1; i < args.length; i++) {
    const arg = args[i]!;
    if ((arg === "--model" || arg === "-m") && i + 1 < args.length) return args[i + 1]!;
    if (arg.startsWith("--model=")) return arg.slice("--model=".length);
  }
  return "";
}

/**
 * A model's id the way people say it: "claude-fable-5-2" is Fable 5.2. One
 * the host knows has a name of its own.
 */
export function modelName(id: string, known: { id: string; name: string }[] = []): string {
  const name = known.find((model) => model.id === id)?.name;
  if (name) return name;
  if (id.includes("/") || !/^[a-z]+-/i.test(id)) return id;
  if (/^gpt-/i.test(id)) return "GPT" + id.slice(3).replace(/-[a-z]/g, (part) => part.toUpperCase());
  return id.replace(/-\d{8}$/, "").replace(/^claude-/, "").replace(/(\d)-(?=\d)/g, "$1.").split("-")
    .map((word) => word[0]!.toUpperCase() + word.slice(1)).join(" ");
}

/**
 * What to call a session. Agents put a summary of their task in the window
 * title, often behind a symbol that animates while they work.
 */
export function titleOf(session: Session): string {
  // A path says where a program is, not what it does: Windows titles a new
  // console with one.
  if ((!isShell(session) || session.state) && !/^(?:[a-z]:)?[\\/]/i.test(session.title)) {
    const title = session.title.replace(/^[^\p{L}\p{N}]+/u, "").trim();
    if (title) return title;
  }
  return session.name;
}

const SHELL_NAMES: Record<string, () => string> = {
  powershell: () => "PowerShell", pwsh: () => "PowerShell 7", cmd: () => t("Command Prompt", "명령 프롬프트"),
  bash: () => "Bash", zsh: () => "Zsh", fish: () => "Fish", nu: () => "Nushell",
};

/** What a program is called where only its name is known. */
export function shellName(program: string): string {
  return SHELL_NAMES[program]?.() ?? program;
}

/**
 * What a session's tab says: the name the user gave it, or else what its
 * agent works on, or else which program it is.
 */
export function labelOf(session: Session): string {
  const program = programName(session.command[0] ?? "");
  if (session.name && session.name.toLowerCase() !== program) return session.name;
  const title = titleOf(session);
  if (title !== session.name) return title;
  return isShell(session) ? shellName(program) : agentOf(session).name;
}

/**
 * The state of one session. seenAt is when the user last looked at it: an
 * agent that went quiet after that is waiting to be answered, unless it says
 * itself what it is doing.
 */
export function statusOf(session: Session, seenAt: number): Status {
  const shell = isShell(session);
  if (session.status === "exited") {
    // One that sleeps still says when it was done.
    return !shell && Date.parse(session.stateAt ?? session.activityAt) > seenAt ? "done" : "idle";
  }
  if (session.question) return "wait";
  if (session.state === "working") return "run";
  if (session.state === "waiting") return "wait";
  if (session.state === "done") return Date.parse(session.stateAt ?? "") > seenAt ? "done" : "idle";
  if (session.activity === "busy") return shell ? "idle" : "run";
  if (shell) return "idle";
  return Date.parse(session.activityAt) > seenAt ? "wait" : "idle";
}

const RANK: Record<Status, number> = { wait: 3, run: 2, done: 1, idle: 0 };

/** The state that matters most among several. */
export function worst(states: Status[]): Status {
  return states.reduce<Status>((a, b) => (RANK[b] > RANK[a] ? b : a), "idle");
}

export interface Launcher {
  id: string;
  label: string;
  /** Undefined runs the user's default shell. */
  command?: string[];
  kind: AgentKind;
}

export const LAUNCHERS: Launcher[] = [
  ...KNOWN.map((k) => ({ id: k.id, label: k.name, command: [k.id], kind: k })),
  { id: "shell", get label() { return TERMINAL.name; }, kind: TERMINAL },
];
