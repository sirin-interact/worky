// What an agent can be started with, and the arguments that say so. An option
// that is not set is not passed, so the agent's own settings decide.

import type { AgentDefaults, AgentModel } from "@worky/protocol";

import { modelName } from "./agents.ts";

export interface Options {
  model?: string;
  effort?: string;
  fast?: boolean;
  /** Claude Code's way to plan work and split it. It sets the effort itself. */
  ultracode?: boolean;
}

/** Every step there is, from the least to the most. */
const STEPS = ["low", "medium", "high", "xhigh", "max", "ultra", "persistent"];
export const COMMON_EFFORTS = STEPS.slice(0, 5);

// The names Claude Code takes for the newest model of each kind, and the effort
// that its documentation gives for each.
const CLAUDE: AgentModel[] = [
  { id: "fable", name: "Fable", efforts: COMMON_EFFORTS, effort: "medium", fast: true },
  { id: "opus", name: "Opus", efforts: COMMON_EFFORTS, effort: "medium", fast: true },
  { id: "sonnet", name: "Sonnet", efforts: COMMON_EFFORTS, effort: "medium", fast: false },
  { id: "haiku", name: "Haiku", efforts: COMMON_EFFORTS, effort: "medium", fast: false },
];

/** One version of a model. Those before Opus 4.7 have no xhigh, and Haiku 4.5 has no effort to set. */
const version = (id: string, effort?: string, fast = false, efforts = COMMON_EFFORTS): AgentModel =>
  ({ id, name: modelName(id), efforts, ...(effort ? { effort } : {}), fast });
const WITHOUT_XHIGH = COMMON_EFFORTS.filter((step) => step !== "xhigh");

/** The versions there are by their whole names, as Claude Code's documentation has them. */
export const CLAUDE_VERSIONS: AgentModel[] = [
  version("claude-opus-5-6", "medium"),
  version("claude-opus-5-5", "medium", true),
  version("claude-opus-5", "high", true),
  version("claude-opus-4-8", "high"),
  version("claude-opus-4-7", "xhigh"),
  version("claude-opus-4-6", "high", false, WITHOUT_XHIGH),
  version("claude-sonnet-5-6", "medium"),
  version("claude-sonnet-5-5", "medium"),
  version("claude-sonnet-5", "high"),
  version("claude-sonnet-4-6", "high", false, WITHOUT_XHIGH),
  version("claude-fable-5-2", "medium", true),
  version("claude-fable-5-1", "high"),
  version("claude-fable-5", "high"),
  version("claude-haiku-5-5", "medium"),
  version("claude-haiku-4-5", undefined, false, []),
];

// What those names stood for when this was written. Settings that know only older
// models say nothing of the one that runs.
export const NEWEST = ["claude-fable-5-2", "claude-opus-5-6", "claude-sonnet-5-6", "claude-haiku-5-5"];

export interface Abilities {
  models: AgentModel[];
  efforts: string[];
  fast: boolean;
  ultracode: boolean;
}

/** What can be set for an agent, given the model picked for it. */
export function abilities(agent: string, known: Record<string, AgentModel[]> = {}, model?: string): Abilities {
  const models = agent === "claude" ? [...CLAUDE, ...CLAUDE_VERSIONS] : known[agent] ?? [];
  const picked = models.find((m) => m.id === model);
  // The id of a model of Antigravity's can end in its effort, which is then set.
  if (agent === "agy") return { models, efforts: COMMON_EFFORTS.some((e) => model?.endsWith("-" + e)) ? [] : COMMON_EFFORTS, fast: false, ultracode: false };
  if (agent !== "claude" && agent !== "codex") return { models, efforts: [], fast: false, ultracode: false };
  return {
    models,
    efforts: picked?.efforts ?? COMMON_EFFORTS,
    fast: picked?.fast ?? true,
    // It works at xhigh.
    ultracode: agent === "claude" && (picked?.efforts ?? COMMON_EFFORTS).includes("xhigh"),
  };
}

/** What the ids of an agent's models are called, for a session that names one. */
export const knownModels = (agent: string, known: Record<string, AgentModel[]> = {}): AgentModel[] => abilities(agent, known).models;

/** What a device tells about its agents. */
export interface Told {
  models?: Record<string, AgentModel[]>;
  defaults?: Record<string, AgentDefaults>;
}

/** The effort that an agent's settings keep for a model. */
function savedEffort(model: string | undefined, own: AgentDefaults = {}): string | undefined {
  const { effort, efforts = {} } = own;
  if (effort || !model) return effort;
  const id = model.replace(/\[1m\]$/, "").replace(/-\d{8}$/, "");
  // A name without a version stands for the newest one of its kind.
  const versions = [...NEWEST, ...Object.keys(efforts)].filter((key) => key.startsWith(`claude-${id}-`));
  const newest = versions.sort((a, b) => a.localeCompare(b, "en", { numeric: true })).at(-1);
  return efforts[id] || newest && efforts[newest] || undefined;
}

/** The options that hold for an agent: the picked ones, and for the others what
 * it uses by itself, as far as the device has told. */
export function inEffect(agent: string, picked: Options, told: Told = {}): Options {
  const own = told.defaults?.[agent];
  const model = picked.model ?? own?.model;
  const able = abilities(agent, told.models, model);
  return fit({ ...picked, model, effort: picked.effort ?? savedEffort(model, own) ?? able.models.find((m) => m.id === model)?.effort }, able).options;
}

/** Takes back what the picked model cannot do. A step too high becomes its highest. */
export function fit(options: Options, able: Abilities): { options: Options; lowered?: { from: string; to: string } } {
  const next = { ...options };
  if (!able.fast) delete next.fast;
  if (!able.ultracode) delete next.ultracode;
  const from = next.effort;
  if (!from || able.efforts.includes(from)) return { options: next };
  const below = able.efforts.filter((e) => STEPS.indexOf(e) <= STEPS.indexOf(from)).at(-1);
  if (!below) {
    delete next.effort;
    return { options: next };
  }
  next.effort = below;
  return { options: next, lowered: { from, to: below } };
}

export function argumentsFor(agent: string, o: Options): string[] {
  const args: string[] = [];
  if (agent === "claude") {
    if (o.model) args.push("--model", o.model);
    if (o.ultracode) args.push("--effort", "ultracode");
    else if (o.effort) args.push("--effort", o.effort);
    if (o.fast) args.push("--settings", '{"fastMode":true}');
  } else if (agent === "codex") {
    if (o.model) args.push("-m", o.model);
    if (o.effort) args.push("-c", `model_reasoning_effort=${o.effort}`);
    if (o.fast) args.push("-c", "service_tier=fast");
  } else {
    if (o.model) args.push("--model", o.model);
    if (o.effort && agent === "agy") args.push("--effort", o.effort);
  }
  return args;
}

/** The options in a few words, for a menu. */
export function describeOptions(o: Options, models: AgentModel[]): string {
  return [o.model && modelName(o.model, models), o.ultracode ? "ultracode" : o.effort, o.fast && "fast"].filter(Boolean).join(" · ");
}
