import assert from "node:assert/strict";
import test from "node:test";
import type { Team, TeamDelta } from "@worky/protocol";

import { lists, loadTeams, openTeam, showTeam, teamChanged, teamKey, teams } from "./teams.ts";

const team = (id: string, rev: number): Team => ({
  id, name: id, repo: "", projectId: "", host: true, status: "open", me: "a", online: [], pending: [], epoch: 1, rev, size: 0, limit: 1,
});
const at = { hostId: "h", teamId: "t" };
const settle = () => new Promise((resolve) => setTimeout(resolve, 20));

/** A daemon whose list is at a revision, and that answers team.list when it is told to. */
function daemon(rev: number, answer: Promise<Team[]>) {
  const client = {
    hello: { capabilities: ["team.list"] }, gets: 0,
    request: async (method: string): Promise<never> => {
      if (method === "team.list") return { teams: await answer } as never;
      client.gets++;
      return { epoch: 1, rev, reset: true, items: [], removed: [], members: [], left: [] } satisfies TeamDelta as never;
    },
  };
  return client;
}

test("a list of teams that comes late does not undo what was told meanwhile", async () => {
  let answer = (_: Team[]) => {};
  const client = daemon(5, new Promise((resolve) => (answer = resolve)));
  const loading = loadTeams("h", client);
  teamChanged("h", team("t", 5));
  answer([team("t", 4), team("other", 1)]);
  await loading;
  assert.deepEqual(teams.value.h!.map((t) => [t.id, t.rev]), [["t", 5], ["other", 1]]);
});

test("a list ahead of its team is not asked for again and again", async () => {
  const client = daemon(9, Promise.resolve([team("t", 5)]));
  await loadTeams("h", client);
  showTeam(at);
  await settle();
  assert.equal(lists.value[teamKey(at)]!.rev, 9);
  assert.ok(client.gets <= 2, client.gets + " requests");
});

test("a team that is gone after connecting again is closed", async () => {
  openTeam.value = at;
  await loadTeams("h", daemon(1, Promise.resolve([team("other", 1)])));
  assert.equal(openTeam.value, null);
  assert.equal(lists.value[teamKey(at)], undefined);
});
