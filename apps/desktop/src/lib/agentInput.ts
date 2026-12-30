// What is typed for an agent: whether it is the start of a command.

import type { AgentCommand } from "@worky/protocol";

/** The commands that fit what is typed so far. Those that begin with it come first. */
export function commandsFor(text: string, all: readonly AgentCommand[]): AgentCommand[] {
  const typed = /^\/(\S*)$/.exec(text)?.[1]?.toLowerCase();
  if (typed === undefined) return [];
  const starts = all.filter((command) => command.name.toLowerCase().startsWith(typed));
  return [...starts, ...all.filter((command) => !starts.includes(command) && command.name.toLowerCase().includes(typed))];
}

/** The command that a message is, if it is one. */
export function commandOf(text: string, all: readonly AgentCommand[]): AgentCommand | undefined {
  const name = /^\/(\S+)/.exec(text)?.[1];
  return name ? all.find((command) => command.name === name) : undefined;
}
