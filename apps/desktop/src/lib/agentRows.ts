// How the steps of a conversation are laid out: which of them share a line,
// which are left out, and what stands behind a name. Nothing here draws.

import type { AgentStep, AgentTask, AgentText, AgentTool } from "@worky/protocol";

import { many, t } from "./i18n.ts";
import { clockTime, span, tokens } from "./agentWords.ts";

/** Steps that were read once and dropped again. They keep their place. */
export interface Gap {
  gap: string;
  height: number;
}

export type Row =
  | { key: string; kind: "step"; steps: [AgentStep]; /** The newest list, or a change of a file that nothing was said about yet. */ latest?: boolean }
  | { key: string; kind: "reads" | "agents"; steps: AgentStep[] }
  | { key: string; kind: "gap"; gap: Gap; steps: [] };

export const isGap = (item: AgentStep | Gap): item is Gap => "gap" in item;
export const isRunning = (task: AgentTask): boolean => task.state === "running" || task.state === "waiting";
export const empty = (text: AgentText | undefined): boolean => !text?.text.trim();

/** Whether a step says anything while not everything is shown. */
function hidden(step: AgentStep): boolean {
  if (step.quiet) return true;
  // The line over the input says that the agent thinks. A moment of it is no news later.
  return step.kind === "thinking" && empty(step.text) && (step.state === "running" || !((step.ms ?? 0) >= 1000));
}

/** What a step can share its line with, or "". Whoever waits for the user or failed has a line of its own. */
function family(step: AgentStep): "reads" | "agents" | "" {
  // What it saw is there to be seen.
  if (step.kind !== "tool" || step.state !== "done" && step.state !== "running" || step.tool?.pictures?.length) return "";
  return step.tool?.type === "read" ? "reads" : step.tool?.type === "agent" ? "agents" : "";
}

/** The lines of a conversation. With `all` each step has its own. */
export function rowsOf(items: readonly (AgentStep | Gap)[], all = false): Row[] {
  const rows: Row[] = [];
  let latest: Row | undefined;
  let edits: Row[] = [];
  for (const item of items) {
    if (isGap(item)) {
      rows.push({ key: item.gap, kind: "gap", gap: item, steps: [] });
      continue;
    }
    if (!all && hidden(item) || all && item.kind === "thinking" && empty(item.text) && item.ms === undefined) continue;
    const kind = all ? "" : family(item);
    const last = rows.at(-1);
    if (kind && last) {
      if (last.kind === kind) { last.steps.push(item); continue; }
      const before = last.kind === "step" ? last.steps[0] : undefined;
      if (before && family(before) === kind) {
        rows[rows.length - 1] = { key: last.key, kind, steps: [before, item] };
        continue;
      }
    }
    const row: Row = { key: item.id, kind: "step", steps: [item] };
    if (item.tool?.todos?.length) latest = row;
    else if (item.tool?.type === "edit") edits.push(row);
    else if (item.kind === "text" || item.kind === "prompt") edits = [];
    rows.push(row);
  }
  // Only the newest list says how things stand.
  for (const row of [latest, ...edits]) if (row?.kind === "step") row.latest = true;
  return rows;
}

/** What a line is, for the room it has around it: words of the user, words of the agent, or something it did. */
export function lineOf(row: Row): "mine" | "says" | "does" | undefined {
  if (row.kind === "gap") return undefined;
  const { kind } = row.steps[0]!;
  return kind === "prompt" || kind === "command" ? "mine" : kind === "text" ? "says" : kind === "tool" ? "does" : undefined;
}

/** Whether a text stands in columns, such as a table or a listing, and needs letters of one width for that. */
export function inColumns(text: string): boolean {
  if (/[\t\u2500-\u259f]|^ *[\^~]+ *$/m.test(text)) return true;
  // One such line may be a slip, and two spaces after a sentence are a habit.
  return text.split("\n").filter((line) => /[^\s.!?:] {2,}\S|: {3,}\S|^ *[|+].*[|+] *$|^[ |]*[|`+\\]--/.test(line)).length > 1;
}

/** Whether two rows look the same. Steps are never changed in place. */
export const sameRow = (a: Row, b: Row): boolean => a.kind === b.kind && a.key === b.key && a.steps.length === b.steps.length
  && a.steps.every((step, i) => step === b.steps[i]) && (a.kind !== "step" || b.kind !== "step" || a.latest === b.latest)
  && (a.kind !== "gap" || b.kind !== "gap" || a.gap.height === b.gap.height);

export const taskOf = (step: AgentStep, tasks: readonly AgentTask[]): AgentTask | undefined =>
  tasks.find((task) => task.stepId === step.id || !!step.tool?.taskId && task.id === step.tool.taskId);

export const took = (task: AgentTask, now: number): number => (task.endedAt ? Date.parse(task.endedAt) : now) - Date.parse(task.startedAt);

/** What a subagent or a command has done so far, at the end of its line. */
export function taskWords(task: AgentTask, now: number): string {
  if (task.state === "waiting") return t("Asks", "확인 대기");
  const time = span(took(task, now));
  if (task.type === "agent") return [
    task.state === "failed" && t("Failed", "실패"), task.state === "stopped" && t("Stopped", "멈춤"),
    task.tools !== undefined && many(task.tools, "tool", "tools", "도구 #"), task.tokens !== undefined && tokens(task.tokens), time,
  ].filter(Boolean).join(" · ");
  if (isRunning(task)) return time;
  return [task.state === "stopped" ? t("Stopped", "멈춤") : task.exitCode !== undefined ? t(`exit code ${task.exitCode}`, `종료 코드 ${task.exitCode}`) : task.state === "failed" && t("Failed", "실패"), time].filter(Boolean).join(" · ");
}

/** How several subagents of one line are doing. */
export function agentsWords(steps: readonly AgentStep[], tasks: readonly AgentTask[], now: number): { running: boolean; words: string } {
  const known = steps.map((step) => taskOf(step, tasks));
  const over = steps.filter((step, i) => (known[i] ? !isRunning(known[i]) : step.state !== "running")).length;
  const running = over < steps.length;
  const found = known.filter((task) => !!task);
  const begun = Math.min(...found.map((task) => Date.parse(task.startedAt)));
  const ended = running ? now : Math.max(...found.map((task) => Date.parse(task.endedAt ?? task.startedAt)));
  const time = found.length === steps.length ? span(ended - begun) : "";
  const done = !running ? t("all done", "모두 끝남") : over ? t(`${over} done`, `${over}개 끝남`) : "";
  return { running, words: [done, time].filter(Boolean).join(" · ") };
}

const LEFT: Partial<Record<AgentStep["state"], () => string>> = {
  stopped: () => t("Stopped", "멈춤"),
  refused: () => t("Declined", "거절함"),
};

/** What stands at the end of a tool's line, but for the changed lines of an edit. */
export function asideOf(step: AgentStep, now: number, all = false): string {
  const tool = step.tool!;
  if (step.state === "waiting") return tool.type === "question" ? t("Waits for you", "답변 대기") : t("Waits for you", "확인 대기");
  const ms = step.state === "running" ? now - Date.parse(step.at) : step.ms;
  const time = ms === undefined ? "" : span(ms);
  const words: (string | false | undefined)[] = [LEFT[step.state]?.()];
  if (tool.exitCode) words.push(t(`exit code ${tool.exitCode}`, `종료 코드 ${tool.exitCode}`));
  if (all) return [...words, clockTime(step.at), time].filter(Boolean).join(" · ");
  if (tool.taskId && tool.type === "command") return t("background", "백그라운드");
  if (tool.type === "read") words.push(!!tool.output?.lines && !tool.pictures?.length && many(tool.output.lines, "line", "lines", "#줄"));
  else if (tool.type === "todos") words.push(!!tool.todos?.length && `${tool.todos.filter((todo) => todo.state === "done").length}/${tool.todos.length}`);
  else {
    if (tool.count !== undefined) words.push(tool.type === "search" ? many(tool.count, "match", "matches", "#곳") : many(tool.count, "result", "results", "결과 #개"));
    if (tool.type === "mcp") words.push("MCP");
    // What took no time worth a word says none.
    if (tool.type !== "edit" && tool.type !== "question" && tool.type !== "plan" && ms !== undefined && (ms >= 950 || step.state === "running")) words.push(time);
  }
  return words.filter(Boolean).join(" · ");
}

/** The kinds of one line of subagents, or none when they differ. */
export function commonName(steps: readonly AgentStep[]): string {
  const [first, ...rest] = steps.map((step) => step.tool!.name);
  return rest.every((name) => name === first) ? first! : "";
}

/** Whether a tool's line has something under it that can be folded away. */
export function hasMore(tool: AgentTool): boolean {
  return !empty(tool.input) || !empty(tool.output) || !empty(tool.patch) || !!tool.todos?.length;
}

/** The lines of a text to show at first, and how many are left. */
export function headOf<T>(lines: readonly T[], total: number, limit: number): { shown: readonly T[]; left: number } {
  // One line more says as much as a word about it.
  const shown = lines.length > limit + 1 ? lines.slice(0, limit) : lines;
  return { shown, left: Math.max(total, lines.length) - shown.length };
}
