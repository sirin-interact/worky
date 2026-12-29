import type { HelloResult } from "@worky/protocol";

// Older daemons may silently ignore "task". A custom launcher can be a shell
// wrapper, so never attach a request to one or discard the user's options.
export function canRequest(hello: Pick<HelloResult, "taskAgents" | "capabilities"> | null | undefined, agent: string,
  command: string[] | undefined, custom: boolean): boolean {
  return !custom && !!hello?.taskAgents?.includes(agent) && command?.[0] === agent &&
    (command.length === 1 || !!hello.capabilities?.includes("task.options.v1"));
}

// Local timing only. No request text, host, path, or agent identifier.
export function recordLaunch(start: number) {
  const name = "worky.task.start";
  performance.clearMeasures(name);
  performance.measure(name, { start });
}
