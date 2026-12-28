import { shellName } from "./agents.ts";
import { abilities, describeOptions } from "./options.ts";
import { optionsFor, overrides } from "./preferences.ts";
import type { Host } from "./store.ts";

/** Whether an agent is on the device, as far as the device has told. */
export function detected(host: Host, id: string) {
  return !!(overrides(host.config.id)[id] || host.info?.programs[id]);
}

export function installed(host: Host, id: string) {
  if (host.state !== "open") return false;
  return id === "shell" || !host.info || detected(host, id);
}

/** What starting an agent here will use: its last options, or the shell's name. */
export function startsWith(host: Host, id: string): string {
  if (id !== "shell") return describeOptions(optionsFor(host, id), abilities(id, host.info?.models).models);
  const shell = overrides(host.config.id).shell ?? host.info?.shell ?? "";
  return shellName(shell.split(/[\\/]/).at(-1)!.replace(/\.exe$/i, "").toLowerCase());
}
