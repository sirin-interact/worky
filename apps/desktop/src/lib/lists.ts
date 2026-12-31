// What the store does with the lists that daemons give, apart from keeping them.

/** A list with what was heard meanwhile: null is one that is gone. */
export function caughtUp<T extends { id: string }>(list: readonly T[], heard: ReadonlyMap<string, T | null>): T[] {
  const merged = new Map(list.map((item) => [item.id, item]));
  heard.forEach((item, id) => item ? merged.set(id, item) : merged.delete(id));
  return [...merged.values()];
}

/**
 * Names for the projects of one device that share theirs, by id: a project goes
 * by its folder, and web is the name of many. Each gets the folder it is in
 * behind its name, or as much of its path as it takes to tell them apart.
 */
export function namesApart(projects: readonly { id: string; name: string; path: string }[]): Map<string, string> {
  const names = new Map<string, string>();
  const byName = new Map<string, { id: string; parts: string[] }[]>();
  for (const { id, name, path } of projects) {
    const same = byName.get(name) ?? byName.set(name, []).get(name)!;
    same.push({ id, parts: path.split(/[\\/]/).filter(Boolean) });
  }
  for (const [name, same] of byName) {
    if (same.length < 2) continue;
    const deepest = Math.max(...same.map(({ parts }) => parts.length));
    // Its own folder only says something when the project was renamed.
    const ways: ((parts: string[]) => string)[] = [(parts) => parts.at(-2) ?? "/", (parts) => parts.at(-1) ?? ""];
    for (let n = 2; n <= deepest; n++) ways.push((parts) => parts.slice(0, -1).slice(-n).join("/"));
    ways.push((parts) => parts.join("/"));
    const way = ways.find((way) => new Set(same.map(({ parts }) => way(parts))).size === same.length) ?? ways.at(-1)!;
    for (const { id, parts } of same) names.set(id, `${name} (${way(parts)})`);
  }
  return names;
}
