// What a user can do with the accounts of the agents.

import type { Account, Agent, Project, Session } from "@worky/protocol";

import { accountName, accounts, accountsOf, limitsOf, missLimits, rememberLimits, accountLimits, type AccountLimits } from "./accounts.ts";
import { RequestError } from "./daemon.ts";
import { terminals } from "./docViews.ts";
import { t } from "./i18n.ts";
import { ask, clientOf, dialog, hostOf, report, say, sessions, supports, type Host } from "./store.ts";
import { messageFor } from "./validation.ts";

/** How old what a provider was asked for may be. Claude's is only read from a file. */
const FRESH = { claude: 15000, codex: 300000 };

export async function readAccountLimits(hostId: string, account: Account, anyway = false): Promise<AccountLimits | undefined> {
  const known = accountLimits.peek()[hostId]?.[account.id];
  if (!supports(hostOf(hostId), "account.usage") || account.state === "signed_out") return known;
  if (known && !anyway && Date.now() - known.read < FRESH[account.agent]) return known;
  try {
    return rememberLimits(hostId, account.id, await clientOf(hostId).request("account.usage", { accountId: account.id }));
  } catch (error) { return missLimits(hostId, account.id, messageFor(error)); }
}

/** Reads the limits of an agent's accounts. */
export async function readAllLimits(hostId: string, agent: Agent, anyway = false): Promise<void> {
  await Promise.all(accountsOf(hostId, agent).map((a) => readAccountLimits(hostId, a, anyway)));
}

/** Has the agents say again who is signed in. The answers come with an event. */
export async function checkAccounts(hostId: string): Promise<void> {
  if (supports(hostOf(hostId), "account.list")) await clientOf(hostId).request("account.list", { check: true });
}

export async function addAccount(host: Host, agent: Agent): Promise<void> {
  try {
    const { account } = await clientOf(host.config.id).request("account.add", { agent });
    signIn(host, account, true);
  } catch (error) { report(error); }
}

/** Ends sign-ins that nobody sees any more, after a lost connection or a closed window. */
async function endSignIns(hostId: string, account: Account): Promise<void> {
  const left = (sessions.peek()[hostId] ?? []).filter((s) => s.account === account.id && s.command.join(" ") === account.signIn.join(" "));
  await Promise.all(left.map((s) => clientOf(hostId).request("session.close", { sessionId: s.id }).catch(() => {})));
}

export function signIn(host: Host, account: Account, fresh = false): void {
  void endSignIns(host.config.id, account);
  dialog.value = { kind: "sign-in", hostId: host.config.id, account, fresh };
}

const attempt = (run: () => Promise<unknown>) => run().catch((error) => {
  report(error instanceof RequestError && error.code === "in_use"
    ? t("End the sessions that use this account first.", "이 계정을 쓰는 세션을 먼저 종료하세요.") : error);
});

export async function removeAccount(host: Host, account: Account): Promise<void> {
  const id = host.config.id;
  const name = accountName(account, accountsOf(id, account.agent));
  if (!(await ask(t(`Remove ${name}?`, `${name} 계정을 삭제할까요?`), t("Remove", "삭제"),
    t("It is signed out. Conversations stay.", "로그아웃합니다. 대화는 남습니다.")))) return;
  const remove = (force: boolean) => clientOf(id).request("account.remove", { accountId: account.id, ...(force ? { force } : {}) });
  await attempt(async () => {
    await endSignIns(id, account);
    try { await remove(false); } catch (error) {
      if (!(error instanceof RequestError) || error.code !== "not_empty") throw error;
      const what = /has (.+) in /.exec(error.message)?.[1] ?? "";
      if (!(await ask(t("Delete what only this account has?", "이 계정에만 있는 파일도 지울까요?"), t("Delete", "지우기"), what, true))) return;
      await remove(true);
    }
  });
}

export function setDefaultAccount(host: Host, agent: Agent, accountId?: string, project?: Project): void {
  void attempt(() => clientOf(host.config.id).request("account.setDefault", {
    agent, ...(accountId ? { accountId } : {}), ...(project ? { projectId: project.id } : {}),
  }));
}

/** Has a session go on in another account, once nothing is lost by that. */
export async function moveSession(hostId: string, session: Session, account: Account): Promise<void> {
  const name = accountName(account, accountsOf(hostId, account.agent));
  const target = { sessionId: session.id, account: account.id };
  const move = (force: boolean) => {
    terminals.get(session.id)?.prepare();
    return clientOf(hostId).request("session.move", { ...target, ...(force ? { force } : {}) });
  };
  // One that has ended without a conversation just starts, with the other account.
  const start = () => { terminals.get(session.id)?.prepare(); return clientOf(hostId).request("session.restart", target); };
  try {
    if (session.status === "exited" && !session.conversation) await start();
    else try { await move(false); } catch (error) {
      const code = error instanceof RequestError ? error.code : "";
      const detail = error instanceof Error ? error.message : "";
      if (session.status === "exited" && detail.includes("not saved")) await start();
      else if (code !== "busy" && code !== "conflict" || detail.includes("does not end")) throw error;
      else {
        const sure = await ask(
          code === "busy" ? t("Stop what Claude is doing?", "Claude가 하던 일을 멈출까요?") : t("Drop the text you haven't sent?", "보내지 않은 글을 버릴까요?"),
          code === "busy" ? t("Stop and continue there", "멈추고 이어 가기") : t("Drop and continue there", "버리고 이어 가기"),
          t(`The conversation goes on with ${name}. Text you haven't sent is lost.`, `대화는 ${name} 계정으로 이어집니다. 보내지 않은 글은 사라집니다.`), code !== "busy");
        if (!sure) return;
        await move(true);
      }
    }
    say(t(`Continuing with ${name}`, `${name} 계정으로 이어 갑니다`));
    terminals.get(session.id)?.focus();
  } catch (error) { report(moveProblem(error)); }
}

function moveProblem(error: unknown): string {
  const detail = error instanceof Error ? error.message : "";
  if (detail.includes("not saved")) return t("This conversation isn't saved. Start a new tab with the other account.", "저장된 대화를 찾지 못했습니다. 다른 계정으로 새 탭을 여세요.");
  if (detail.includes("nobody is signed in")) return t("Sign in to that account first.", "그 계정에 먼저 로그인하세요.");
  if (detail.includes("no conversation that is known") || detail.includes("cannot tell whether")) return t("This session can't go on in another account.", "이 세션은 다른 계정으로 이어 갈 수 없습니다.");
  if (detail.includes("does not end")) return t("Claude didn't stop. End the session and try again.", "Claude가 멈추지 않았습니다. 세션을 종료한 뒤 다시 시도하세요.");
  return messageFor(error);
}

/** The next limit to reset, of those that are used up. */
export function resetOf(hostId: string, session: Session, now: number): number | undefined {
  const full = limitsOf(hostId, session.account ?? "claude", now).filter((row) => row.percent >= 100 && row.resetsAt);
  return full.length ? Math.max(...full.map((row) => row.resetsAt!)) : undefined;
}

/** The accounts of a project that differ from the ones for everywhere. */
export function projectAccounts(host: Host, project: Project): string {
  const list = accounts.value[host.config.id];
  return Object.values(list?.projects[project.id] ?? {}).flatMap((id) => {
    const account = list!.accounts.find((a) => a.id === id);
    return account ? [accountName(account, list!.accounts)] : [];
  }).join(", ");
}
