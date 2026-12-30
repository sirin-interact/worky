// What an agent can be started with, and the arguments that say so. An option
// that is not set is not passed, so the agent's own settings decide.

import type { AgentModel } from "@worky/protocol";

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

// The names Claude Code takes for the newest model of each kind.
const CLAUDE: AgentModel[] = [
  { id: "fable", name: "Fable", efforts: COMMON_EFFORTS, fast: true },
  { id: "opus", name: "Opus", efforts: COMMON_EFFORTS, fast: true },
  { id: "sonnet", name: "Sonnet", efforts: COMMON_EFFORTS, fast: false },
  { id: "haiku", name: "Haiku", efforts: COMMON_EFFORTS, fast: false },
];

export interface Abilities {
  models: AgentModel[];
  efforts: string[];
  fast: boolean;
  ultracode: boolean;
}

/** What can be set for an agent, given the model picked for it. */
export function abilities(agent: string, known: Record<string, AgentModel[]> = {}, model?: string): Abilities {
  const models = agent === "claude" ? CLAUDE : known[agent] ?? [];
  const picked = models.find((m) => m.id === model);
  // The id of a model of Antigravity's can end in its effort, which is then set.
  if (agent === "agy") return { models, efforts: COMMON_EFFORTS.some((e) => model?.endsWith("-" + e)) ? [] : COMMON_EFFORTS, fast: false, ultracode: false };
  if (agent !== "claude" && agent !== "codex") return { models, efforts: [], fast: false, ultracode: false };
  return {
    models,
    efforts: picked?.efforts ?? COMMON_EFFORTS,
    fast: picked?.fast ?? true,
    ultracode: agent === "claude",
  };
}

/** What the ids of an agent's models are called, for a session that names one. */
export const knownModels = (agent: string, known: Record<string, AgentModel[]> = {}): AgentModel[] => abilities(agent, known).models;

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
  const name = models.find((m) => m.id === o.model)?.name ?? o.model;
  return [name, o.ultracode ? "ultracode" : o.effort, o.fast && "fast"].filter(Boolean).join(" · ");
}
