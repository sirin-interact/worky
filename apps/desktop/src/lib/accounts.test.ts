import assert from "node:assert/strict";
import { test } from "node:test";

import type { Account, Session } from "@worky/protocol";

import { accountLimits, accountName, accounts, accountsChanged, defaultAccount, destinations, forgetLimits, limitsOf, limitsText, loadAccounts, missLimits, planName, rememberLimits, several } from "./accounts.ts";
import { setLang } from "./i18n.ts";

setLang("ko");

const account = (id: string, more: Partial<Account> = {}): Account => ({
  id, agent: "claude", name: "", own: id === "claude" || id === "codex", state: "signed_in", email: "", organization: "", plan: "", signIn: [], ...more,
});
const list = [account("claude", { email: "me@example.com" }), account("a_1", { name: "회사" }), account("a_2", { state: "signed_out" }), account("codex", { agent: "codex" })];

test("an account goes by its name, then its address", () => {
  assert.equal(accountName(list[0]!), "me@example.com");
  assert.equal(accountName(list[1]!), "회사");
  assert.equal(accountName(list[2]!), "새 계정");
  assert.equal(accountName(list[3]!), "기본 로그인");
  const twins = [account("a_1", { email: "x@y.z", organization: "One" }), account("a_2", { email: "x@y.z", organization: "Two" })];
  assert.equal(accountName(twins[0]!, twins), "One (x@y.z)");
  assert.equal(accountName(twins[0]!, [twins[0]!]), "x@y.z");
});

test("a session without an account gets the project's, then the host's, then the own login", () => {
  accountsChanged("h", { accounts: list, defaults: { claude: "a_1" }, projects: { p_1: { claude: "claude" }, p_2: { claude: "gone" } } });
  assert.equal(defaultAccount("h", "claude")?.id, "a_1");
  assert.equal(defaultAccount("h", "claude", "p_1")?.id, "claude");
  assert.equal(defaultAccount("h", "claude", "p_3")?.id, "a_1");
  assert.equal(defaultAccount("h", "claude", "p_2"), undefined);
  assert.equal(defaultAccount("h", "codex", "p_1")?.id, "codex");
  assert.equal(defaultAccount("elsewhere", "claude"), undefined);
  assert.equal(several("h", "claude"), true);
  assert.equal(several("h", "codex"), false);
});

test("a conversation goes on where somebody is signed in", () => {
  accountsChanged("h", { accounts: list, defaults: {}, projects: {} });
  const session = { account: "a_1", conversation: "c" } as Session;
  assert.deepEqual(destinations("h", session).map((a) => a.id), ["claude"]);
  assert.deepEqual(destinations("h", { ...session, conversation: undefined }), []);
  // One that has ended starts anew, also when its account is gone.
  assert.deepEqual(destinations("h", { ...session, conversation: undefined, account: "a_9", status: "exited" }).map((a) => a.id), ["claude", "a_1"]);
});

test("limits are the ones that still count, the tightest first", () => {
  const soon = Math.floor(Date.now() / 1000) + 600;
  rememberLimits("h", "a_1", { primary: { usedPercent: 12, windowDurationMins: 300, resetsAt: soon }, secondary: { usedPercent: 80, windowDurationMins: 10080, resetsAt: soon }, at: "2026-12-29T00:00:00Z" });
  assert.deepEqual(limitsOf("h", "a_1", Date.now()).map((row) => row.percent), [80, 12]);
  assert.equal(limitsText([{ label: "주간", percent: 80 }, { label: "5h", percent: 12 }]), "주간 80% · 5h 12%");
  assert.deepEqual(limitsOf("h", "a_1", Date.now() + 700000), []);
  assert.deepEqual(limitsOf("h", "a_2", 0), []);
  assert.equal(accountLimits.value.h!.a_1!.at, Date.UTC(2026, 11, 29));
  assert.deepEqual(rememberLimits("h", "a_2", { primary: null, secondary: null, at: null }).rows, []);
  // A failure keeps what was known, and when it was so.
  const missed = missLimits("h", "a_1", "no answer");
  assert.equal(missed.rows.length, 2);
  assert.equal(missed.at, Date.UTC(2026, 11, 29));
  forgetLimits("h", "a_1");
  assert.deepEqual(limitsOf("h", "a_1", 0), []);
});

test("a daemon without accounts is not asked for them", async () => {
  accountsChanged("old", { accounts: list, defaults: {}, projects: {} });
  await loadAccounts("old", { hello: { capabilities: [] }, request: () => assert.fail("asked") });
  assert.equal(accounts.value.old, undefined);
  const answer = { accounts: list, defaults: {}, projects: {} };
  await loadAccounts("new", { hello: { capabilities: ["account.list"] }, request: async () => answer });
  assert.equal(accounts.value.new, answer);
});

test("plans read like names", () => {
  assert.deepEqual(["max", "pro_plus", ""].map(planName), ["Max", "Pro plus", ""]);
});
