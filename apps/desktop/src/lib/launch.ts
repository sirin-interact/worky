import { signal } from "@preact/signals";

import { LAUNCHERS, shellName } from "./agents.ts";
import { describeOptions, inEffect, knownModels, type Options } from "./options.ts";
import { agentCommand, optionsFor, overrides, prefs, rememberOptions, setPref } from "./preferences.ts";
import { canRequest } from "./requests.ts";
import type { Host } from "./store.ts";
import { joinCommand, splitCommand } from "./util.ts";

/** Whether an agent is on the device, as far as the device has told. */
export function detected(host: Host, id: string) {
  return !!(overrides(host.config.id)[id] || host.info?.programs[id]);
}

export function installed(host: Host, id: string) {
  if (host.state !== "open") return false;
  return id === "shell" || !host.info || detected(host, id);
}

/** The agents to choose from. Google ended Gemini CLI for most of its users, so
 * it is only there for those who have it. */
export function offered(host?: Host) {
  return LAUNCHERS.filter((l) => l.id !== "gemini" || host && detected(host, l.id));
}

/** The options that will hold for an agent, in a few words. */
const described = (host: Host, id: string, options: Options) => describeOptions(inEffect(id, options, host.info), knownModels(id, host.info?.models));

/** What starting an agent here will use: its last options, or the shell's name. */
export function startsWith(host: Host, id: string): string {
  if (id !== "shell") return described(host, id, optionsFor(host, id));
  const shell = overrides(host.config.id).shell ?? host.info?.shell ?? "";
  return shellName(shell.split(/[\\/]/).at(-1)!.replace(/\.exe$/i, "").toLowerCase());
}

/** What is to be started, as it is picked in the menu of options. */
export interface Start {
  agent: string;
  options: Options;
  /** Of the terminal: another shell than the one it has by default. */
  shell?: string;
  /** Another account than the one the project has. */
  account?: string;
  /** The whole command as the user wrote it. Then nothing else counts. */
  written?: string;
}

/** The name of an agent where there is little room. */
export const shortName = (label: string) => label.replace(/ (Code|CLI)$/, "");

/** What was started last, as far as it is there. */
export function lastStart(host: Host): Start {
  const agent = [prefs.peek().launcher, ...LAUNCHERS.map((l) => l.id)].find((id) => installed(host, id)) ?? "shell";
  return { agent, options: optionsFor(host, agent) };
}

/** Another agent, with the options it had last. */
export const startOf = (host: Host, agent: string): Start => ({ agent, options: optionsFor(host, agent) });

/** The command, or undefined for the default shell. */
export function commandOf(host: Host, start: Start): string[] | undefined {
  if (start.written !== undefined) return splitCommand(start.written);
  if (start.agent === "shell") return start.shell ? [start.shell] : agentCommand(host, "shell", {});
  return agentCommand(host, start.agent, start.options);
}

/** The command as a line, or the name of the shell. */
export function lineOf(host: Host, start: Start): string {
  const command = commandOf(host, start);
  return start.written ?? (command ? joinCommand(command) : startsWith(host, "shell"));
}

/** What will be started, in a few words. */
export function describeStart(host: Host, start: Start): string {
  if (start.written !== undefined) return start.written;
  const label = LAUNCHERS.find((l) => l.id === start.agent)!.label;
  if (start.agent === "shell") return start.shell ? shellName(start.shell) : label;
  return [shortName(label), described(host, start.agent, start.options)].filter(Boolean).join(" · ");
}

/** Whether it can be started with something to do. */
export function takesRequest(host: Host, start: Start): boolean {
  return start.written === undefined && canRequest(host, start.agent, commandOf(host, start), !!overrides(host.config.id)[start.agent]);
}

/** Keeps what is picked for the next time. A command that was written is for once. */
export function rememberStart(host: Host, start: Start): void {
  setPref("launcher", start.agent);
  if (start.agent !== "shell" && start.written === undefined) rememberOptions(host.config.id, start.agent, start.options);
}

/** What was picked for a task in which nothing runs yet, by its key. */
export const starts = signal<Record<string, Start>>({});
/** A task that was just made, whose empty line is to have the focus. */
export const fresh = signal("");
