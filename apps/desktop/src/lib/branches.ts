// What the branches of a repository say about a name that is typed for a new one.

import type { GitBranch, HostOS } from "@worky/protocol";

/** The name of a branch without the remote it is on. */
export const ownName = (branch: Pick<GitBranch, "name" | "remote">): string =>
  branch.remote ? branch.name.slice(branch.name.indexOf("/") + 1) : branch.name;

/** The branch of that name on a remote, which a new one starts from and follows.
 * When several remotes have one there is no telling which is meant. */
export function onRemote(list: Pick<GitBranch, "name" | "remote">[], name: string): string | undefined {
  const found = list.filter((branch) => branch.remote && ownName(branch) === name);
  return found.length === 1 ? found[0]!.name : undefined;
}

/** Whether the first part that differs in two names, as in feat/a and Feat/b, differs in case alone. */
function sameButForCase(a: string, b: string): boolean {
  const [left, right] = [a.split("/"), b.split("/")];
  const at = left.findIndex((part, i) => part !== right[i]);
  return at >= 0 && at < right.length && left[at]!.toLowerCase() === right[at]!.toLowerCase();
}

/** A branch whose name, or a folder in it, differs from this one only in upper and
 * lower case. Windows and macOS would keep both in one file, so the daemon refuses that. */
export function inOtherCase(list: Pick<GitBranch, "name" | "remote">[], name: string, os: HostOS): string | undefined {
  if (os === "linux") return;
  const own = list.filter((branch) => !branch.remote).map((branch) => branch.name);
  return own.includes(name) ? undefined : own.find((other) => sameButForCase(other, name));
}
