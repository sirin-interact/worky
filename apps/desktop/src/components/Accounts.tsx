// The accounts of the agents: where they are looked after, where one is picked,
// and what a session shows of its own.

import type { Account, Agent, Project, Session } from "@worky/protocol";
import { useEffect } from "preact/hooks";

import { agentOf, LAUNCHERS } from "../lib/agents.ts";
import {
  addAccount, checkAccounts, moveSession, readAllLimits, removeAccount, resetOf, setDefaultAccount, signIn,
} from "../lib/accountActions.ts";
import { accountLimits, accountName, accounts, accountsOf, defaultAccount, destinations, findAccount, limitsOf, limitsText, planName, several } from "../lib/accounts.ts";
import { t } from "../lib/i18n.ts";
import { detected } from "../lib/launch.ts";
import { openSettings } from "../lib/preferences.ts";
import { clientOf, now, type Host, type Workspace } from "../lib/store.ts";
import { remaining } from "../lib/usage.ts";
import { ago } from "../lib/util.ts";
import { AgentMark, Icon, type IconName } from "./Icons.tsx";
import { openMenu, type MenuItem } from "./Menu.tsx";
import { named, NameField, renaming } from "./Rename.tsx";
import { Row, Section } from "./SettingControls.tsx";

const AGENTS: Agent[] = ["claude", "codex"];
const small = (name: IconName) => <Icon name={name} size={15} />;
const labelOf = (agent: Agent) => LAUNCHERS.find((l) => l.id === agent)!.label;
const NEEDS_SIGN_IN = () => t("Sign in needed", "로그인 필요");

/** What an account has used, short enough to stand beside its name. */
function hint(hostId: string, account: Account): string {
  return account.state === "signed_out" ? NEEDS_SIGN_IN() : limitsText(limitsOf(hostId, account.id, now.value));
}

/** Opens a menu of accounts with their newest limits, when those come soon. */
async function openAccounts(at: Element, hostId: string, agent: Agent, items: () => (MenuItem | null)[]): Promise<void> {
  await Promise.race([readAllLimits(hostId, agent), new Promise((resolve) => setTimeout(resolve, 250))]);
  if (at.isConnected) openMenu(at, items());
}

/** Accounts to pick one of, as items of a menu. */
function choices(hostId: string, agent: Agent, checked: string | undefined, pick: (account: Account) => void): MenuItem[] {
  const all = accountsOf(hostId, agent);
  return all.map((account) => ({
    label: accountName(account, all), hint: hint(hostId, account), checked: account.id === checked,
    disabled: account.state === "signed_out" && account.id !== checked, onPick: () => pick(account),
  }));
}

/* ---- Settings ---- */

function AccountRow({ host, account }: { host: Host; account: Account }) {
  const id = host.config.id;
  const all = accountsOf(id, account.agent);
  const name = accountName(account, all);
  const read = accountLimits.value[id]?.[account.id];
  const rows = limitsOf(id, account.id, now.value);
  const out = account.state === "signed_out";
  const standard = all.length > 1 && defaultAccount(id, account.agent)?.id === account.id;
  const detail = [
    account.name && account.email, planName(account.plan), limitsText(rows),
    rows.length && read?.at && Date.now() - read.at > 600000 && ago(new Date(read.at).toISOString(), now.value),
  ].filter(Boolean).join(" · ");
  const naming = "account:" + account.id;
  const menu = (event: MouseEvent) => openMenu(event.currentTarget as Element, [
    { label: t("Use by default", "기본으로 사용"), icon: small("check"), disabled: standard || all.length < 2 || out, onPick: () => setDefaultAccount(host, account.agent, account.id) },
    { label: out ? t("Sign in", "로그인") : t("Sign in again", "다시 로그인"), icon: small("key-round"), onPick: () => signIn(host, account) },
    ...(account.own ? [] : [
      { label: t("Rename", "이름 바꾸기"), icon: small("pencil"), onPick: () => (renaming.value = naming) },
      null,
      { label: t("Remove", "삭제"), icon: small("trash-2"), onPick: () => void removeAccount(host, account) },
    ]),
  ]);
  return <Row icon={<AgentMark kind={{ id: account.agent }} size={18} />} detail={detail} title={renaming.value !== naming ? name
    : <NameField id={naming} value={account.name} empty placeholder={accountName({ ...account, name: "" }, all)} save={(next) => clientOf(id).request("account.rename", { accountId: account.id, name: next })} />}>
    {standard && <span class="state-text">{t("Default", "기본")}</span>}
    {out && <button type="button" class="btn line s" onClick={() => signIn(host, account)}>{t("Sign in", "로그인")}</button>}
    <button type="button" class="ib" {...named(naming)} aria-label={t(`Menu of ${name}`, `${name} 메뉴`)} title={t("More", "더 보기")} onClick={menu}><Icon name="ellipsis" /></button>
  </Row>;
}

export function AccountSettings({ host }: { host?: Host }) {
  const id = host?.config.id ?? "";
  const known = !!accounts.value[id];
  const agents = host ? AGENTS.filter((agent) => detected(host, agent) || several(id, agent)) : [];
  useEffect(() => { if (known) void checkAccounts(id).catch(() => {}); }, [id, host?.clientId, known]);
  // An account that somebody has just signed in to has limits to show.
  const signedIn = agents.flatMap((agent) => accountsOf(id, agent)).filter((a) => a.state === "signed_in").map((a) => a.id).join();
  useEffect(() => { agents.forEach((agent) => void readAllLimits(id, agent)); }, [id, signedIn]);
  if (!host || !known || !agents.length) return null;
  const add = (event: MouseEvent) => agents.length === 1 ? void addAccount(host, agents[0]!)
    : openMenu(event.currentTarget as Element, agents.map((agent) => ({
      label: labelOf(agent), icon: <AgentMark kind={{ id: agent }} size={15} />, onPick: () => void addAccount(host, agent),
    })));
  return <Section title={t("Accounts", "계정")} action={<button type="button" class="btn s" onClick={add}><Icon name="plus" size={14} />{t("Add account", "계정 추가")}</button>}>
    {agents.flatMap((agent) => accountsOf(id, agent)).map((account) => <AccountRow key={account.id} host={host} account={account} />)}
  </Section>;
}

/** Picks the accounts of a project, where there is a choice. */
export function ProjectAccount({ host, project }: { host: Host; project: Project }) {
  const id = host.config.id;
  const agents = AGENTS.filter((agent) => several(id, agent));
  if (!agents.length) return null;
  const set = accounts.value[id]?.projects[project.id] ?? {};
  const menu = (event: MouseEvent) => openMenu(event.currentTarget as Element, agents.flatMap((agent, i): (MenuItem | null)[] => {
    const mark = <AgentMark kind={{ id: agent }} size={15} />;
    const standard = defaultAccount(id, agent);
    return [
      ...(i ? [null] : []),
      { label: t("Same as everywhere", "전체 기본값"), hint: [agents.length > 1 && labelOf(agent), standard && accountName(standard, accountsOf(id, agent))].filter(Boolean).join(" · "), icon: mark, checked: !set[agent], onPick: () => setDefaultAccount(host, agent, undefined, project) },
      ...choices(id, agent, set[agent], (account) => setDefaultAccount(host, agent, account.id, project)).map((item) => ({ ...item, icon: mark })),
    ];
  }));
  return <button type="button" class="ib" title={t("Accounts", "계정")} aria-label={t(`Accounts of ${project.name}`, `${project.name} 계정`)} disabled={!host.ready} onClick={menu}><Icon name="circle-user" size={15} /></button>;
}

/* ---- Starting ---- */

/** Which account an agent is started with, where there is a choice. */
export function AccountPick({ host, agent, projectId, value, change }: { host: Host; agent: string; projectId: string; value?: string; change: (id?: string) => void }) {
  const id = host.config.id;
  if (!several(id, agent)) return null;
  const standard = defaultAccount(id, agent, projectId);
  const picked = findAccount(id, value) ?? standard;
  const name = picked ? accountName(picked, accountsOf(id, agent)) : "";
  return <button type="button" data-line class="set own" title={t("Account", "계정")} aria-label={t(`Account: ${name}`, `계정: ${name}`)} aria-haspopup="menu" onClick={(e) => void openAccounts(e.currentTarget, id, agent as Agent,
    () => choices(id, agent as Agent, picked?.id, (account) => change(account.id === standard?.id ? undefined : account.id)))}><Icon name="circle-user" size={14} /><span class="cut grow">{name}</span><Icon name="chevrons-up-down" size={13} /></button>;
}

/* ---- Sessions ---- */

function moveMenu(at: Element, ws: Workspace, session: Session): void {
  const id = ws.hostId;
  void openAccounts(at, id, "claude", () => {
    const can = new Set(destinations(id, session).map((a) => a.id));
    return [
      ...choices(id, "claude", session.account, (account) => { if (account.id !== session.account) void moveSession(id, session, account); })
        .map((item, i) => ({ ...item, disabled: !item.checked && !can.has(accountsOf(id, "claude")[i]!.id) })),
      null,
      { label: t("Accounts…", "계정 관리…"), icon: small("circle-user"), onPick: () => openSettings("agents") },
    ];
  });
}

/** The account of the session in front, where there is more than one. */
export function SessionAccount({ ws, session }: { ws: Workspace; session: Session }) {
  const account = findAccount(ws.hostId, session.account);
  const agent = agentOf(session).id;
  // Without its account an ended session can only start with another one.
  const gone = !account && !!session.account && !!accounts.value[ws.hostId];
  if (!gone && (!account || !several(ws.hostId, account.agent))) return null;
  const name = account ? accountName(account, accountsOf(ws.hostId, account.agent)) : t("Removed account", "삭제된 계정");
  const text = <><Icon name="circle-user" size={14} /><span class="cut">{name}</span></>;
  // Codex goes on with a conversation only in the account that began it.
  if (agent !== "claude" || session.managed) return <span class="account" title={name}>{text}</span>;
  return <button type="button" class="account" title={name + "\n" + t("Continue with another account", "다른 계정으로 이어 가기")} aria-label={t(`Account: ${name}`, `계정: ${name}`)}
    onClick={(e) => moveMenu(e.currentTarget, ws, session)}>{text}</button>;
}

/** Says that the account of a session has reached a limit, and offers the others. */
export function LimitStrip({ ws, session }: { ws: Workspace; session: Session }) {
  const id = ws.hostId;
  const account = findAccount(id, session.account);
  useEffect(() => { void readAllLimits(id, "claude", true); }, [id, session.id, session.account]);
  const reset = resetOf(id, session, now.value);
  const name = account && several(id, account.agent) ? accountName(account, accountsOf(id, account.agent)) : agentOf(session).name;
  return <div class="strip warn in-sheet" role="status"><Icon name="triangle-alert" size={17} />
    <span class="grow">{t(`${name} has reached its limit`, `${name} 계정이 사용 한도에 도달했습니다`)}
      {reset && <span class="aside"> · {t(`resets in ${remaining({ percent: 100, label: "", resetsAt: reset }, now.value)}`, `${remaining({ percent: 100, label: "", resetsAt: reset }, now.value)} 뒤 초기화`)}</span>}</span>
    {!!destinations(id, session).length && <button type="button" class="btn s" onClick={(e) => moveMenu(e.currentTarget, ws, session)}>{t("Continue with another account", "다른 계정으로 이어 가기")}</button>}
  </div>;
}
