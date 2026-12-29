// The accounts of the agents on each host, as its daemon tells them, and how
// much of their limits is used.

import { signal } from "@preact/signals";
import type { Account, AccountList, Session } from "@worky/protocol";

import { t } from "./i18n.ts";
import { readLimits, type LimitWindow } from "./usage.ts";

/** By host id. A host whose daemon knows no accounts is not in it. */
export const accounts = signal<Record<string, AccountList>>({});

export interface AccountLimits {
  rows: LimitWindow[];
  /** When it was so, as Date.now() has it. */
  at?: number;
  /** When it was asked for. */
  read: number;
  /** Why there is nothing newer. */
  error?: string;
}
/** By host id and account id. */
export const accountLimits = signal<Record<string, Record<string, AccountLimits>>>({});

export function accountsChanged(hostId: string, list?: AccountList): void {
  const { [hostId]: _, ...rest } = accounts.peek();
  accounts.value = list ? { ...rest, [hostId]: list } : rest;
}

interface Client {
  hello?: { capabilities?: string[] } | null;
  request(method: "account.list", params: { check?: boolean }): Promise<AccountList>;
}

/** Reads the accounts of a host that has just been connected. */
export async function loadAccounts(hostId: string, client: Client): Promise<void> {
  const hello = client.hello;
  if (!hello?.capabilities?.includes("account.list")) return accountsChanged(hostId);
  const list = await client.request("account.list", {});
  if (client.hello === hello) accountsChanged(hostId, list);
}

export function accountsOf(hostId: string, agent: string): Account[] {
  return accounts.value[hostId]?.accounts.filter((a) => a.agent === agent) ?? [];
}

/** Whether there is a choice. With a single login there is nothing to say about it. */
export function several(hostId: string, agent: string): boolean {
  return accountsOf(hostId, agent).length > 1;
}

export function findAccount(hostId: string, id: string | undefined): Account | undefined {
  return id ? accounts.value[hostId]?.accounts.find((a) => a.id === id) : undefined;
}

/** What to call an account. Two with one address are told apart by their organization. */
export function accountName(account: Account, all: Account[] = []): string {
  if (account.name) return account.name;
  if (!account.email) return account.own ? t("Own login", "기본 로그인") : t("New account", "새 계정");
  const twins = all.some((a) => a.id !== account.id && a.agent === account.agent && !a.name && a.email === account.email);
  return twins && account.organization ? `${account.organization} (${account.email})` : account.email;
}

/** The account that a session gets which names none. */
export function defaultAccount(hostId: string, agent: string, projectId?: string): Account | undefined {
  const list = accounts.value[hostId];
  const id = (projectId && list?.projects[projectId]?.[agent]) || list?.defaults[agent] || agent;
  return findAccount(hostId, id);
}

/** The accounts that a session can go on with. One that has ended can start in any. */
export function destinations(hostId: string, session: Session): Account[] {
  if (!session.conversation && session.status !== "exited") return [];
  return accountsOf(hostId, "claude").filter((a) => a.id !== session.account && a.state !== "signed_out");
}

/** "max" is Max. Agents tell their plans in small letters. */
export function planName(plan: string): string {
  return plan ? plan[0]!.toUpperCase() + plan.slice(1).replaceAll("_", " ") : "";
}

/** The limits that still count, tightest first. */
export function limitsOf(hostId: string, id: string, now: number): LimitWindow[] {
  return (accountLimits.value[hostId]?.[id]?.rows ?? []).filter((row) => !row.resetsAt || row.resetsAt > now)
    .sort((a, b) => b.percent - a.percent);
}

export function limitsText(rows: LimitWindow[]): string {
  return rows.map((row) => `${row.label} ${row.percent}%`).join(" · ");
}

function putLimits(hostId: string, id: string, entry: AccountLimits): AccountLimits {
  accountLimits.value = { ...accountLimits.peek(), [hostId]: { ...accountLimits.peek()[hostId], [id]: entry } };
  return entry;
}

/** Notes that the limits could not be read, so that they are not asked for again at once. */
export function missLimits(hostId: string, id: string, error: string): AccountLimits {
  const known = accountLimits.peek()[hostId]?.[id];
  return putLimits(hostId, id, { ...known, rows: known?.rows ?? [], read: Date.now(), error });
}

/** Drops what is known, for somebody else has signed in. */
export function forgetLimits(hostId: string, id: string): void {
  putLimits(hostId, id, { rows: [], read: 0 });
}

export function rememberLimits(hostId: string, id: string, usage: { primary: unknown; secondary: unknown; at: string | null }): AccountLimits {
  return putLimits(hostId, id, { rows: readLimits(usage), at: usage.at ? Date.parse(usage.at) : undefined, read: Date.now() });
}
