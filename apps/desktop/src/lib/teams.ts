// The teams each host's daemon is in, and the lists that are looked at.

import { batch, signal } from "@preact/signals";
import type { Team, TeamDelta } from "@worky/protocol";

import { applyDelta, EMPTY, type TeamList } from "./teamList.ts";

export interface TeamRef {
  hostId: string;
  teamId: string;
}

/** By host id. A host whose daemon knows no teams is not in it. */
export const teams = signal<Record<string, Team[]>>({});
/** Only of teams that were opened: the others cost nothing. */
export const lists = signal<Record<string, TeamList>>({});
/** The team in the middle of the window, in place of a task. */
export const openTeam = signal<TeamRef | null>(null);

export const teamKey = (at: TeamRef) => at.hostId + "\n" + at.teamId;

export function teamOf(at: TeamRef): Team | undefined {
  return teams.value[at.hostId]?.find((team) => team.id === at.teamId);
}

interface Client {
  hello?: { capabilities?: string[] } | null;
  request(method: "team.list", params: { check?: boolean }): Promise<{ teams: Team[] }>;
  request(method: "team.get", params: { teamId: string; epoch: number; since: number }): Promise<TeamDelta>;
}
const clients = new Map<string, Client>();
/** What was told about teams while the list of them was on its way, by host id. */
const newer = new Map<string, Map<string, Team | null>>();

/** Reads the teams of a host that has just been connected. */
export async function loadTeams(hostId: string, client: Client, check = false): Promise<void> {
  const hello = client.hello;
  if (!hello?.capabilities?.includes("team.list")) return forgetTeams(hostId);
  clients.set(hostId, client);
  const told = new Map<string, Team | null>();
  newer.set(hostId, told);
  const result = await client.request("team.list", check ? { check } : {});
  if (client.hello !== hello || newer.get(hostId) !== told) return;
  newer.delete(hostId);
  const found = new Map<string, Team | null>([...result.teams.map((team) => [team.id, team] as const), ...told]);
  const list = [...found.values()].filter((team) => team !== null);
  // Some can have been left while this window was not connected.
  for (const team of teams.peek()[hostId] ?? []) if (!found.get(team.id)) teamRemoved(hostId, team.id);
  teams.value = { ...teams.peek(), [hostId]: list };
  for (const team of list) follow({ hostId, teamId: team.id });
}

/** Has teams whose host did not answer try again. */
export function checkTeams(): void {
  for (const [hostId, client] of clients) {
    if (teams.peek()[hostId]?.some((team) => team.status !== "open" && team.status !== "damaged")) void loadTeams(hostId, client, true).catch(() => {});
  }
}

export function teamChanged(hostId: string, team: Team): void {
  newer.get(hostId)?.set(team.id, team);
  const list = teams.peek()[hostId] ?? [];
  const known = list.some((other) => other.id === team.id);
  teams.value = { ...teams.peek(), [hostId]: known ? list.map((other) => (other.id === team.id ? team : other)) : [...list, team] };
  follow({ hostId, teamId: team.id });
}

export function teamRemoved(hostId: string, teamId: string): void {
  newer.get(hostId)?.set(teamId, null);
  const { [teamKey({ hostId, teamId })]: _, ...rest } = lists.peek();
  batch(() => {
    teams.value = { ...teams.peek(), [hostId]: (teams.peek()[hostId] ?? []).filter((team) => team.id !== teamId) };
    lists.value = rest;
    if (openTeam.peek()?.hostId === hostId && openTeam.peek()?.teamId === teamId) openTeam.value = null;
  });
}

export function forgetTeams(hostId: string): void {
  clients.delete(hostId);
  newer.delete(hostId);
  for (const team of teams.peek()[hostId] ?? []) teamRemoved(hostId, team.id);
  const { [hostId]: _, ...rest } = teams.peek();
  teams.value = rest;
}

export function showTeam(at: TeamRef): void {
  openTeam.value = at;
  void read(at);
}

/** Catches up with a list that is on this window already. */
function follow(at: TeamRef): void {
  const list = lists.peek()[teamKey(at)];
  const team = teamOf(at);
  if (list && team && (list.epoch !== team.epoch || list.rev !== team.rev)) void read(at);
}

// One request at a time for a list. What changes meanwhile is in the next one.
const reading = new Set<string>();

async function read(at: TeamRef): Promise<void> {
  const key = teamKey(at);
  const client = clients.get(at.hostId);
  if (!client || reading.has(key)) return;
  reading.add(key);
  const before = teamOf(at);
  let ok = false;
  try {
    const { epoch, rev } = lists.peek()[key] ?? EMPTY;
    const delta = await client.request("team.get", { teamId: at.teamId, epoch, since: rev });
    if (teams.peek()[at.hostId]?.some((team) => team.id === at.teamId)) {
      lists.value = { ...lists.peek(), [key]: applyDelta(lists.peek()[key] ?? EMPTY, delta) };
      ok = true;
    }
  } catch {
    // The next change or connection asks again.
  } finally {
    reading.delete(key);
  }
  // Only for what changed meanwhile. What is known of the team can also be
  // older than the list, and asking again would not change that.
  const after = teamOf(at);
  if (ok && (after?.epoch !== before?.epoch || after?.rev !== before?.rev)) follow(at);
}
