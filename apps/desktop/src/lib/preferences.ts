import { signal } from "@preact/signals";
import type { AgentModel } from "@worky/protocol";

import { abilities, argumentsFor, fit, type Options } from "./options.ts";
import { load, save, splitCommand } from "./util.ts";

export const defaults = {
  restore: true, rememberWindow: true, compact: false, sort: "original", hidden: false, showUsage: true,
  editorSize: 14, tabWidth: 2, tabs: false, numbers: true, wrap: false, autoSave: false,
  markdown: "preview", terminalSize: 14, scrollback: 10000, cursorBlink: true,
  cursorStyle: "block", launcher: "claude", showWhitespace: false,
};

export type Preferences = typeof defaults;
export type SettingsPage = "general" | "editor" | "terminal" | "agents" | "hosts" | "projects" | "shortcuts" | "about";
export const settings = signal<SettingsPage | null>(null);
export const agentTarget = signal<{ hostId: string; provider: string } | null>(null);
export const prefs = signal<Preferences>({ ...defaults, ...load<Partial<Preferences>>("preferences", {}) });
prefs.subscribe((value) => save("preferences", value));

export function setPref<K extends keyof Preferences>(key: K, value: Preferences[K]) {
  prefs.value = { ...prefs.peek(), [key]: value };
}

export type Overrides = Record<string, string>;
const profiles = signal<Record<string, Overrides>>(load("launchProfiles", {}));
profiles.subscribe((value) => save("launchProfiles", value));

export function overrides(id: string): Overrides {
  return profiles.value[id] ?? {};
}

export function configure(id: string, field: string, value: string) {
  const next = { ...overrides(id) };
  if (value.trim()) next[field] = value.trim();
  else delete next[field];
  profiles.value = { ...profiles.peek(), [id]: next };
}

export function forgetProfile(id: string) {
  const next = { ...profiles.peek() };
  delete next[id];
  profiles.value = next;
}

export function launcherCommand(hostId: string, id: string): string[] | undefined {
  const custom = overrides(hostId)[id];
  return custom ? splitCommand(custom) : id === "shell" ? undefined : [id];
}

/** Whether to show how much of an agent's limits is used. Only what the user
 * turned off is kept. */
export function showsUsage(hostId: string, provider: string): boolean {
  return overrides(hostId)[provider + "Live"] !== "off";
}

export function setShowsUsage(hostId: string, provider: string, on: boolean) {
  configure(hostId, provider + "Live", on ? "" : "off");
}

/** What each agent was last started with, by host and agent. */
const launches = signal<Record<string, Record<string, Options>>>(load("launchOptions", {}));
launches.subscribe((value) => save("launchOptions", value));

interface Machine {
  config: { id: string };
  info?: { models?: Record<string, AgentModel[]> };
}

/** The options to start an agent with: the last ones, as far as they still fit. */
export function optionsFor(host: Machine, id: string): Options {
  const kept = launches.value[host.config.id]?.[id] ?? {};
  return fit(kept, abilities(id, host.info?.models, kept.model)).options;
}

export function rememberOptions(hostId: string, id: string, options: Options): void {
  const all = launches.peek();
  launches.value = { ...all, [hostId]: { ...all[hostId], [id]: options } };
}

/** The whole command for an agent. The default shell has none. */
export function agentCommand(host: Machine, id: string, options: Options): string[] | undefined {
  const base = launcherCommand(host.config.id, id);
  return base && [...base, ...argumentsFor(id, options)];
}

export function openSettings(page: SettingsPage = "general", target?: { hostId: string; provider: string }) {
  agentTarget.value = target ?? null;
  settings.value = page;
}

export function closeSettings() {
  settings.value = null;
  agentTarget.value = null;
}
