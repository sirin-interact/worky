// What is typed for an agent: whether it is the start of a command or of the name
// of a file, and what comes in from the clipboard.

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

/** The name of a file that is being typed after an @, up to the cursor. */
export interface Mention {
  /** Where its @ is. */
  from: number;
  query: string;
}
export function mentionAt(text: string, cursor: number): Mention | undefined {
  const query = /(?:^|[\s(])@([^\s@"]*)$/.exec(text.slice(0, cursor))?.[1];
  return query === undefined ? undefined : { from: cursor - query.length - 1, query };
}

/** The text with a file named in it, and where the cursor is then. */
export function withMention(text: string, { from }: Mention, cursor: number, path: string): { text: string; cursor: number } {
  const name = (/\s/.test(path) ? `@"${path}"` : "@" + path) + (/^\s/.test(text.slice(cursor)) ? "" : " ");
  return { text: text.slice(0, from) + name + text.slice(cursor), cursor: from + name.length };
}

/**
 * Whether the files of a clipboard are what the user copied. Spreadsheets and the
 * like put a picture of the text beside it, which nobody means to send.
 */
export const takesFiles = (files: readonly { name: string; type: string }[], text: string): boolean =>
  files.length > 0 && !(text.trim() && files.every((file) => file.type.startsWith("image/") && /^image\.\w+$/i.test(file.name)));

/** The message before or after the one at `at`, for who goes through what they sent. -1 is what is being written. */
export function stepBack(count: number, at: number, by: 1 | -1): number {
  return Math.max(-1, Math.min(count - 1, at + by));
}
