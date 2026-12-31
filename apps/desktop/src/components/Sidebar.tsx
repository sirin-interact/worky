// The list of tasks. A task is one of a project's worktrees and whatever runs
// in it.

import type { Session, Team } from "@worky/protocol";
import { signal } from "@preact/signals";
import type { ComponentChildren } from "preact";
import { useEffect } from "preact/hooks";

import { agentOf, labelOf, modelName, statusOf, type Status } from "../lib/agents.ts";
import { showAgent } from "../lib/agentView.ts";
import { RequestError } from "../lib/daemon.ts";
import { familyOf, isBusy, openFamilies, openFamily, workerTasks, type Family } from "../lib/family.ts";
import { many, t } from "../lib/i18n.ts";
import { dirtyUnder, forgetProject, forgetTask } from "../lib/operations.ts";
import { knownModels } from "../lib/options.ts";
import { isWithin } from "../lib/paths.ts";
import { openSettings, prefs } from "../lib/preferences.ts";
import { stepName, stepOf } from "../lib/questions.ts";
import { removalDetail, removalLoss } from "../lib/removal.ts";
import {
  allWorkspaces, apart, archived, ask, clientOf, closedProjects, connectionDetail, counts, current, dialog, filter, groups, hosts, fileTabs, isAway, keysOf, leadOf, mark, modelOf, now, ownName, pinned,
  projectKey, query, titleOf, reconnectHost, report, seen, select, selected, showTab, startSession, supports, workspaceKey,
  type Filter, type Host, type ProjectGroup, type Workspace,
} from "../lib/store.ts";
import { openTeam, showTeam, teams, type TeamRef } from "../lib/teams.ts";
import { createTeam } from "../lib/teamActions.ts";
import { canShowFolder, findProject, focusField, leftWidth, panels, projectSearch, showFolder, toggleLeft } from "../lib/ui.ts";
import { ago, classes, lasting } from "../lib/util.ts";
import { workerState } from "../lib/workers.ts";
import { ResizeHandle } from "./Chrome.tsx";
import { hostName } from "./Form.tsx";
import { AgentMark, Icon, StateMark } from "./Icons.tsx";
import { openMenu, type MenuItem } from "./Menu.tsx";
import { QuestionRows, runMenu } from "./Questions.tsx";
import { named, NameField, renaming } from "./Rename.tsx";
import { UpdateRow } from "./Update.tsx";
import { Usage } from "./Usage.tsx";

function matches(ws: Workspace, text: string): boolean {
  return [ws.title, ws.name, ws.branch, ws.host.config.label, ws.host.hostname, ...ws.sessions.map((s) => agentOf(s).name), ...ws.crew.map(labelOf)]
    .some((field) => field.toLowerCase().includes(text));
}

function passes(ws: Workspace, f: Filter): boolean {
  if (f === "all") return true;
  if (f === "remote") return !ws.host.config.local;
  return ws.status === f;
}

/** How long the question waits for git, which can take its time in a large folder. */
const GIT_WAIT = 3000;

export async function removeTask(ws: Workspace): Promise<void> {
  const { host, hostId, projectId, path } = ws;
  const client = clientOf(hostId);
  const unsaved = () => {
    // Its tabs can have files from elsewhere as well.
    const some = dirtyUnder(host, [path, ...(fileTabs.peek()[ws.key] ?? [])]);
    if (some) report(t("Save the files you're editing first.", "편집 중인 파일을 먼저 저장하세요."));
    return some;
  };
  if (unsaved()) return;
  // The daemon says this only once nothing runs in it any more.
  const inner = allWorkspaces.peek().find((w) => w.hostId === hostId && w.key !== ws.key && isWithin(w.path, path, host.os));
  if (inner) return report(new RequestError("in_use", "another worktree is inside this one"));
  const status = await Promise.race([
    client.request("git.status", { path }).catch(() => undefined),
    new Promise<undefined>((done) => window.setTimeout(done, GIT_WAIT)),
  ]);
  if (dialog.peek()) return; // something else was begun meanwhile
  const now = () => allWorkspaces.peek().find((w) => w.key === ws.key) ?? ws;
  const branch = (status ? status.branch : now().tree.branch) ?? null;
  const changed = status && (status.files.length > 0 || status.truncated);
  if (!(await ask(t("Delete this task?", "이 작업을 삭제할까요?"), t("Delete", "삭제"),
    removalDetail({ branch, changed, running: now().sessions.filter((s) => s.status === "running").length }), true)) || unsaved()) return;
  try {
    // The folder cannot go while a process still runs in it.
    await Promise.all(now().sessions.map((s) => client.request("session.close", { sessionId: s.id })
      .catch((error) => { if (error.code !== "not_found") throw error; })));
    for (let force = !!changed; ; force = true) {
      try {
        await client.request("worktree.remove", { projectId, path, force });
        break;
      } catch (error) {
        const loss = !force && error instanceof RequestError && removalLoss(error, branch);
        if (!loss) throw error;
        if (!(await ask(loss.question, t("Discard and delete", "버리고 삭제"), loss.detail, true))) return;
      }
    }
    const open = selected.peek();
    if (open && workspaceKey(open) === ws.key) select(null);
    forgetTask(ws);
  } catch (error) { report(error); }
}

const rowId = (ws: Workspace, agent?: Session) => "task:" + ws.key + (agent ? "\n" + agent.id : "");

/** Names a task in the list, wherever that was asked for. With several agents in it that is one of them. */
function renameTask(ws: Workspace, agent?: Session): void {
  toggleLeft(true);
  closedProjects.value = { ...closedProjects.peek(), [ws.project.name]: false };
  if (isAway(ws)) unfolded.value = { ...unfolded.peek(), away: true, ["away:" + ws.project.name]: true };
  const text = query.peek().trim().toLowerCase();
  if (!passes(ws, filter.peek()) || text && !ws.project.name.toLowerCase().includes(text) && !matches(ws, text)) {
    filter.value = "all";
    findProject(false);
  }
  renaming.value = rowId(ws, agent);
}

const copy = (text: string) => void navigator.clipboard.writeText(text).catch(report);

/** Keeps a task or a project on top of the list. */
function pinItem(keys: string[]): MenuItem {
  const on = keys.some((key) => pinned.value[key]);
  return { label: on ? t("Unpin", "고정 해제") : t("Pin to top", "상단에 고정"), icon: <Icon name="pin" size={15} />, onPick: () => mark(pinned, keys, !on) };
}

/** Puts something away that nothing goes on in, or takes it out again, then with the project that it is in. */
function archiveItem(key: string, within: Workspace[], hint?: string, project?: string): MenuItem {
  const on = !!archived.value[key] || !!project && !!archived.value[project];
  return {
    label: on ? t("Unarchive", "보관 해제") : t("Archive", "보관"), hint, icon: <Icon name="archive" size={15} />,
    disabled: !on && within.some(isBusy),
    onPick: () => {
      mark(archived, on && project ? [key, project] : [key], !on);
      if (!on && within.some((ws) => ws.key === current.peek()?.key)) select(null);
    },
  };
}

const folderItem = (host: Host, path: string, hint?: string): MenuItem[] =>
  canShowFolder(host) ? [{ label: t("Open in the file manager", "파일 관리자에서 열기"), hint, icon: <Icon name="folder-open" size={15} />, onPick: () => showFolder(path) }] : [];

export function taskMenu(ws: Workspace, agent = leadOf(ws)): (MenuItem | null)[] {
  const icon = (name: Parameters<typeof Icon>[0]["name"]) => <Icon name={name} size={15} />;
  const step = stepOf(ws);
  return [
    // A worker goes by its id.
    ...(workerTasks.value.has(ws.key) ? [] : [{ label: t("Rename", "이름 바꾸기"), icon: icon("pencil"), disabled: !ws.host.ready,
      onPick: () => renameTask(ws, agent) }]),
    ...(workerTasks.value.has(ws.key) ? [] : [pinItem([ws.key])]),
    { label: t("New terminal", "새 터미널"), icon: icon("square-terminal"), disabled: !ws.host.ready,
      onPick: () => { select(ws); void startSession(ws); } },
    ...folderItem(ws.host, ws.path),
    null,
    { label: t("Copy path", "경로 복사"), icon: icon("copy"), onPick: () => copy(ws.path) },
    ...(ws.tree.branch ? [{ label: t("Copy branch name", "브랜치 이름 복사"), icon: icon("git-branch"), onPick: () => copy(ws.tree.branch!) }] : []),
    null,
    ...(step ? [...runMenu(step.host, step.run, step.task), null] : []),
    ...(workerTasks.value.has(ws.key) ? [] : [archiveItem(ws.key, [ws], undefined, projectKey(ws.host, ws.project))]),
    { label: t("Delete task", "작업 삭제"), icon: icon("trash-2"), danger: true, disabled: ws.tree.main || !ws.host.ready, onPick: () => void removeTask(ws) },
  ];
}

/** A task, or each of the agents in it where there are several. */
function TaskGroup({ ws, reveal }: { ws: Workspace; reveal: boolean }) {
  const family = familyOf(ws);
  if (ws.crew.length < 2) return <TaskUnit ws={ws} family={family} reveal={reveal} />;
  return <>{ws.crew.map((agent, i) => <TaskUnit key={agent.id} ws={ws} agent={agent} reveal={reveal}
    family={{ agents: family.agents.filter((kid) => kid.session.id === agent.id), workers: i === ws.crew.length - 1 ? family.workers : [] }} />)}</>;
}

/** One of them with what is under it. The fold is there only while there is something. */
function TaskUnit({ ws, agent, family, reveal }: { ws: Workspace; agent?: Session; family: Family; reveal: boolean }) {
  const n = family.agents.length + family.workers.length;
  if (!n) return <TaskRow ws={ws} agent={agent} />;
  const key = ws.key + (agent ? "\n" + agent.id : "");
  const inside = !openTeam.value && family.workers.some((worker) => worker.ws?.key === current.value?.key);
  const open = reveal || (openFamilies.value[key] ?? inside);
  const label = open ? t(`Hide what runs under ${ws.title}`, `${ws.title}에 딸린 작업 ${n}개 접기`) : many(n, `more under ${ws.title}`, `more under ${ws.title}`, `${ws.title}에 딸린 작업 #개 펼치기`);
  return <>
    <div class="task-with"><TaskRow ws={ws} agent={agent} holds={inside && !open} />
      <button type="button" class="kids-fold" aria-expanded={open} aria-label={label} title={open ? t("Collapse", "접기") : t("Expand", "펼치기")} onClick={() => openFamily(key, !open)}>{n}<Icon name={open ? "chevron-down" : "chevron-right"} size={13} /></button></div>
    {open && <Kids ws={ws} family={family} />}
  </>;
}

const WORKER: Record<ReturnType<typeof workerState>, () => string> = {
  asks: () => t("Needs input", "답변 대기"), waits: () => t("Queued", "대기"), works: () => "", checks: () => t("Checking", "검증 중"),
  passed: () => t("Passed", "통과"), failed: () => t("Failed", "실패"), stopped: () => t("Cancelled", "취소"),
};
function KidMark({ state }: { state: ReturnType<typeof workerState> }) {
  if (state === "failed") return <Icon name="x" size={11} color="var(--del)" />;
  return <StateMark size={11} status={state === "asks" ? "wait" : state === "passed" ? "done" : state === "works" || state === "checks" ? "run" : "none"} />;
}

function Kids({ ws, family }: { ws: Workspace; family: Family }) {
  return <div class="kids" role="group" aria-label={t(`Under ${ws.title}`, `${ws.title}에 딸린 작업`)}>
    {family.agents.map(({ session, agent }) => <button key={session.id + agent.id} type="button" class="kid" title={agent.title} onClick={() => showAgent(ws, session, agent.id)}>
      <KidMark state={agent.waiting ? "asks" : "works"} /><span class="cut">{agent.name}</span><small>{agent.waiting ? WORKER.asks() : lasting(agent.startedAt, now.value)}</small></button>)}
    {family.workers.map(({ run, task, name, ws: own }) => {
      const state = workerState(task.status);
      const active = !openTeam.value && !!own && current.value?.key === own.key;
      return <button key={run.id + task.id} type="button" class={classes("kid", active && "on")} aria-current={active ? "page" : undefined} title={task.paths?.length === 1 ? task.paths[0] : stepName(task)}
        onClick={() => select(own ?? ws)} onContextMenu={(event) => openMenu(event, own ? taskMenu(own) : runMenu(ws.host, run, task))}>
        <KidMark state={state} /><span class="cut">{name}</span><small>{WORKER[state]() || (task.attempt && lasting(task.attempt.startedAt, now.value))}</small></button>;
    })}
  </div>;
}

/** `holds` when what is open stands under it, and out of sight. */
function TaskRow({ ws, agent, holds }: { ws: Workspace; agent?: Session; holds?: boolean }) {
  const active = holds || !openTeam.value && current.value?.key === ws.key && (!agent || leadOf(ws)?.id === agent.id);
  const shown = agent ?? ws.agent;
  const model = shown && modelName(modelOf(shown), knownModels(agentOf(shown).id, ws.host.info?.models));
  const title = agent ? labelOf(agent) : ws.title;
  const status = ws.host.state !== "open" ? "off" : agent ? statusOf(agent, seen.value[agent.id] ?? 0) : ws.status;
  // What the task was named stands with its branch, for each agent has a name of its own.
  const place = [agent && ws.tree.title, ws.branch].filter(Boolean).join(" · ");
  // With nothing more to say than its branch, one line is enough.
  const quiet = !shown && (ws.title === ws.branch || !ws.tree.title);
  const at = agent ? agent.activityAt : ws.activityAt;
  const age = at ? ago(at, now.value) : "";
  const id = rowId(ws, agent);
  const editing = renaming.value === id;
  // Cleared, it goes by what its agent is doing, or by its branch.
  const field = editing && (agent ? <NameField id={id} value={title} save={(name) => clientOf(ws.hostId).request("session.rename", { sessionId: agent.id, name })} />
    : <NameField id={id} value={ws.title} empty placeholder={ws.agent ? titleOf(ws.agent) : ws.branch}
      save={(title) => clientOf(ws.hostId).request("worktree.rename", { projectId: ws.projectId, path: ws.path, title })} />);
  const common = {
    ...named(id), type: "button" as const, title: [title, place, hostName(ws.host), ws.path].join("\n"), "aria-current": active ? "page" as const : undefined,
    onClick: () => { select(ws); if (agent) showTab(ws, "s:" + agent.id); }, onContextMenu: (event: MouseEvent) => openMenu(event, taskMenu(ws, agent)),
  };
  const mark = <span class="slot">{shown ? <AgentMark kind={agentOf(shown)} />
    : <Icon name={ws.sessions.length ? "square-terminal" : "git-branch"} size={15} color="var(--dim)" />}</span>;
  const device = !ws.host.config.local && <span class="device"><Icon name="server" size={12} color="var(--lilac)" />{ws.host.config.label}</span>;
  const age_ = <span class="age">{age}</span>;
  if (editing) return (
    <div class={classes("task", quiet && "quiet", "editing")} aria-current={active ? "page" : undefined}>
      {mark}{quiet ? field : <><span class="task-top">{field}<StateMark status={status} />{age && age_}</span>
        <span class="task-meta">{device}{model && <span class="model cut">{model}</span>}<span class="cut">{place}</span></span></>}
    </div>
  );
  if (quiet) return (
    <button {...common} class="task quiet">
      {mark}<span class="cut grow">{ws.title}</span>{device}{ws.host.state !== "open" && <StateMark status="off" />}
    </button>
  );
  return (
    <button {...common} class={classes("task", (agent ? status : ws.status) === "wait" && "wait")}>
      {mark}
      <span class="task-top"><span class="cut grow title">{title}</span>{pinned.value[ws.key] && <Icon name="pin" size={12} color="var(--dim)" />}<StateMark status={status} />
        {age && age_}</span>
      <span class="task-meta">{device}{model && <span class="model cut">{model}</span>}<span class="cut">{place}</span></span>
    </button>
  );
}

/** A list that is shared with others. Under a project it needs no other name. */
function TeamRow({ at, team, named }: { at: TeamRef; team: Team; named?: boolean }) {
  const active = openTeam.value?.teamId === at.teamId && openTeam.value.hostId === at.hostId;
  const label = named ? team.name : t("To-do", "할 일");
  const refused = team.pending.some((p) => p.error);
  return (
    <button type="button" class="task quiet" title={team.name} aria-current={active ? "page" : undefined} onClick={() => showTeam(at)}>
      <span class="slot"><Icon name="list-checks" size={15} color="var(--dim)" /></span><span class="cut grow">{label}</span>
      {refused ? <Icon name="triangle-alert" size={13} color="var(--wait)" /> : team.status !== "open" ? <StateMark status="off" />
        : team.online.length > 1 && <span class="age">{t(`${team.online.length} online`, `${team.online.length}명 접속`)}</span>}
    </button>
  );
}

type Member = ProjectGroup["members"][number];
export const nameOf = ({ host, project }: Member) => projectKey(host, project);

/** The name of a project while it is being changed. */
export function ProjectName({ host, project }: Member) {
  return <NameField id={nameOf({ host, project })} value={ownName(host.config.id, project)}
    save={(name) => clientOf(host.config.id).request("project.rename", { projectId: project.id, name })} />;
}

/** The folds that are open. */
const unfolded = signal<Record<string, boolean>>({});

/** What nobody works in here, as one line. */
function Fold({ id, label, children }: { id: string; label: string; children: ComponentChildren }) {
  const open = !!unfolded.value[id];
  return <>
    <button type="button" class="task quiet others" aria-expanded={open} onClick={() => (unfolded.value = { ...unfolded.peek(), [id]: !open })}>
      <span class="slot"><Icon name={open ? "chevron-down" : "chevron-right"} size={14} /></span>
      <span class="cut grow">{label}</span>
    </button>
    {open && children}
  </>;
}

/** Whether a project is put away on every device that has it. */
const isWhole = (group: ProjectGroup) => keysOf(group).every((key) => archived.value[key]);

function ProjectFolder({ group }: { group: ProjectGroup }) {
  const text = query.value.trim().toLowerCase();
  const filtered = !!text || filter.value !== "all";
  const fits = (ws: Workspace) => passes(ws, filter.value) && (!text || group.name.toLowerCase().includes(text) || matches(ws, text));
  const under = (ws: Workspace) => familyOf(ws).workers.flatMap((worker) => worker.ws ?? []);
  // A worker is found through the task it stands under.
  const found = group.workspaces.filter((ws) => !workerTasks.value.has(ws.key) && (fits(ws) || under(ws).some(fits)));
  // A search looks through all of them.
  // Of a project on several devices only one can be put away.
  const whole = isWhole(group);
  const away = text ? [] : found.filter((ws) => whole ? archived.value[ws.key] : isAway(ws));
  const others = text ? [] : found.filter((ws) => apart(ws) && !away.includes(ws));
  const items = found.filter((ws) => !others.includes(ws) && !away.includes(ws));
  if (filtered && !items.length) return null;
  const open = filtered || !closedProjects.value[group.name];
  const create = () => (dialog.value = { kind: "workspace", project: group.name });
  const shared = group.members.flatMap(({ host, project }) => (teams.value[host.config.id] ?? [])
    .filter((team) => team.projectId === project.id).map((team) => ({ team, at: { hostId: host.config.id, teamId: team.id } })));
  const menu = (event: MouseEvent) => openMenu(event, [
    { label: t("New task", "새 작업"), icon: <Icon name="plus" size={15} />, onPick: create },
    pinItem(keysOf(group)),
    null,
    ...group.members.flatMap(({ host, project }) => {
      const where = group.members.length > 1 ? hostName(host) : undefined;
      return [
        !supports(host, "team.create") || shared.some((s) => s.at.hostId === host.config.id) ? undefined
          : { label: t("Share a to-do list", "할 일 함께 쓰기"), hint: where, icon: <Icon name="users" size={15} />, disabled: !host.ready, onPick: () => void createTeam(host, project) },
        { label: t("Rename project", "프로젝트 이름 바꾸기"), hint: where, icon: <Icon name="pencil" size={15} />, disabled: !host.ready,
          onPick: () => (renaming.value = nameOf({ host, project })) },
        ...folderItem(host, project.path, where),
        { label: t("Copy path", "경로 복사"), hint: where, icon: <Icon name="copy" size={15} />, onPick: () => copy(project.path) },
        null,
        archiveItem(projectKey(host, project), group.workspaces.filter((ws) => ws.hostId === host.config.id && ws.projectId === project.id), where),
        { label: t("Remove from the list", "목록에서 빼기"), hint: where, icon: <Icon name="x" size={15} />, disabled: !host.ready,
          onPick: () => void forgetProject(host, project) },
      ].filter((item) => item !== undefined);
    }),
  ]);
  const edited = group.members.find((member) => renaming.value === nameOf(member));
  const inside = (["wait", "run", "done"] as Status[]).map((status) => [status, items.flatMap((ws) => [ws, ...under(ws)]).filter((ws) => ws.status === status).length] as const).filter(([, n]) => n);
  return (
    <section class="project">
      <div class="project-head" onContextMenu={menu}>
        {edited ? <div class="project-fold"><span class="slot"><Icon name={open ? "chevron-down" : "chevron-right"} size={14} /></span><ProjectName {...edited} /></div>
          : <button type="button" class="project-fold" {...named(nameOf(group.members[0]!))} aria-expanded={open} title={open ? t("Collapse", "접기") : t("Expand", "펼치기")}
          onClick={() => (closedProjects.value = { ...closedProjects.value, [group.name]: open })}>
          <span class="slot"><Icon name={open ? "chevron-down" : "chevron-right"} size={14} /></span>
          <span class="cut grow">{group.name}</span>
          {keysOf(group).some((key) => pinned.value[key]) && <Icon name="pin" size={12} color="var(--dim)" />}
          {!open && <span class="inside num">{inside.map(([status, n]) => <span key={status}><StateMark status={status} size={12} />{n}</span>)}<span>{items.length}</span></span>}
        </button>}
        <button type="button" class="ib" aria-label={t(`New task in ${group.name}`, `${group.name} 새 작업`)} title={t("New task", "새 작업")} onClick={create}><Icon name="plus" size={15} /></button>
      </div>
      {open && !filtered && shared.map((s) => <TeamRow key={s.at.hostId + s.at.teamId} {...s} />)}
      {open && items.map((ws) => <TaskGroup key={ws.key} ws={ws} reveal={filtered && !fits(ws)} />)}
      {open && !!others.length && <Fold id={"others:" + group.name} label={many(others.length, "other worktree", "other worktrees", "다른 워크트리 #개")}>
        {others.map((ws) => <TaskRow key={ws.key} ws={ws} />)}</Fold>}
      {open && !!away.length && <Fold id={"away:" + group.name} label={many(away.length, "archived task", "archived tasks", "보관한 작업 #개")}>
        {away.map((ws) => <TaskGroup key={ws.key} ws={ws} reveal={false} />)}</Fold>}
    </section>
  );
}

function LostHosts() {
  const legacy = (h: Host) => h.config.local && h.ready && !supports(h, "project.inspect");
  return <>{hosts.value.filter((h) => !h.ready || legacy(h)).map((host) => {
    const old = legacy(host);
    const trying = !old && host.state === "connecting" && !host.detail;
    return (
      <div key={host.config.id} class="lost" title={old ? undefined : connectionDetail(host)}>
        <span class="slot"><Icon name={old ? "triangle-alert" : "unplug"} size={15} color={trying ? "var(--dim)" : "var(--wait)"} /></span>
        <span class="cut grow">{hostName(host)}</span>
        {trying ? <span class="age">{t("Connecting…", "연결 중…")}</span>
          : <button type="button" class="link" onClick={() => old ? openSettings("hosts") : reconnectHost(host.config.id)}>{old ? t("Update", "업데이트") : t("Reconnect", "다시 연결")}</button>}
      </div>
    );
  })}</>;
}

/** Teams whose project is not on this list have a place of their own. */
function OtherTeams() {
  const rows = hosts.value.filter((h) => h.ready).flatMap((host) => {
    const known = groups.value.flatMap((g) => g.members).filter((m) => m.host.config.id === host.config.id).map((m) => m.project.id);
    return (teams.value[host.config.id] ?? []).filter((team) => !known.includes(team.projectId))
      .map((team) => <TeamRow key={host.config.id + team.id} at={{ hostId: host.config.id, teamId: team.id }} team={team} named />);
  });
  return rows.length ? <section class="project">{rows}</section> : null;
}

function addMenu(event: MouseEvent) {
  const host = teamHost();
  openMenu(event.currentTarget as Element, [
    { label: t("New task", "새 작업"), icon: <Icon name="git-branch-plus" size={15} />, hint: "Ctrl Shift N", disabled: !groups.value.length, onPick: () => (dialog.value = { kind: "workspace" }) },
    { label: t("Add project", "프로젝트 추가"), icon: <Icon name="folder-plus" size={15} />, hint: "Ctrl O", onPick: () => (dialog.value = { kind: "project" }) },
    { label: t("Connect a device", "기기 연결"), icon: <Icon name="monitor-smartphone" size={15} />, onPick: () => (dialog.value = { kind: "host" }) },
    ...(host ? [{ label: t("Join a team", "팀 참여"), icon: <Icon name="users" size={15} />, onPick: () => (dialog.value = { kind: "team-join" as const, hostId: host.config.id }) }] : []),
  ]);
}

/** The device whose daemon joins: this computer, if it can. */
function teamHost(): Host | undefined {
  const able = hosts.value.filter((h) => h.ready && supports(h, "team.join"));
  return able.find((h) => h.config.local) ?? able[0];
}

function filterMenu(event: MouseEvent) {
  const n = counts.value;
  const choices: [Filter, string, number | undefined][] = [["all", t("All", "모두"), undefined], ["wait", t("Needs input", "입력 대기"), n.wait],
    ["run", t("Running", "실행 중"), n.run], ["remote", t("On other devices", "다른 기기"), n.remote]];
  const anyOpen = groups.value.some((g) => !closedProjects.value[g.name]);
  openMenu(event.currentTarget as Element, [
    ...choices.map(([id, label, count]) => ({ label, hint: count === undefined ? undefined : String(count), checked: filter.value === id, onPick: () => (filter.value = id) })),
    null,
    { label: anyOpen ? t("Collapse all", "모두 접기") : t("Expand all", "모두 펼치기"), onPick: () => {
      filter.value = "all";
      closedProjects.value = Object.fromEntries(groups.value.map((g) => [g.name, anyOpen]));
    } },
  ]);
}

export function Sidebar() {
  const all = groups.value;
  const searching = projectSearch.value || filter.value !== "all";
  const width = panels.value.left;
  useEffect(() => { if (projectSearch.value) focusField("workspace-query"); }, [projectSearch.value]);
  const text = query.value.trim().toLowerCase();
  // A search looks through these as well.
  const away = text || filter.value !== "all" ? [] : all.filter(isWhole);
  const none = !all.some((g) => g.workspaces.some((w) => passes(w, filter.value) && (g.name.toLowerCase().includes(text) || matches(w, text))));
  const stop = () => { filter.value = "all"; findProject(false); };
  const host = current.value?.host ?? hosts.value.find((h) => h.config.local);
  return (
    <aside class="side" style={{ width: width + "px" }} aria-label={t("Tasks", "작업 목록")}>
      <div class="bar" data-tauri-drag-region="">
        <button type="button" class="ib" aria-label={t("Collapse sidebar", "사이드바 접기")} title={t("Collapse sidebar (Ctrl+B)", "사이드바 접기 (Ctrl+B)")} onClick={() => toggleLeft(false)}><Icon name="panel-left" /></button>
        <div class="grow drag" data-tauri-drag-region="" />
        <button type="button" class="ib" aria-label={t("Find a task", "작업 찾기")} title={t("Find a task (Ctrl+K)", "작업 찾기 (Ctrl+K)")} aria-pressed={searching} onClick={() => searching ? stop() : findProject(true)}><Icon name="search" /></button>
        <button type="button" class="ib" aria-label={t("Add", "추가")} title={t("Add", "추가")} onClick={addMenu}><Icon name="plus" /></button>
      </div>
      {searching && <div class="side-find">
        <label class="box s"><Icon name="search" size={15} color="var(--dim)" />
          <input id="workspace-query" placeholder={t("Find a task", "작업 찾기")} aria-label={t("Find a task", "작업 찾기")} value={query.value} spellcheck={false}
            onInput={(e) => (query.value = e.currentTarget.value)}
            onKeyDown={(e) => {
              if (e.isComposing) return;
              if (e.key === "Escape") stop();
              if (e.key === "Enter") {
                const first = document.querySelector<HTMLButtonElement>(".side-list .task");
                if (first) { first.click(); stop(); }
              }
            }} />
        </label>
        <button type="button" class="ib" aria-label={t("Filter", "필터")} title={t("Filter", "필터")} aria-pressed={filter.value !== "all"} onClick={filterMenu}><Icon name="list-filter" /></button>
      </div>}
      <LostHosts />
      <QuestionRows />
      <div class="side-list" data-compact={prefs.value.compact || undefined}>
        {!searching && <OtherTeams />}
        {all.filter((group) => !away.includes(group)).map((group) => <ProjectFolder key={group.name} group={group} />)}
        {!!away.length && <Fold id="away" label={many(away.length, "archived project", "archived projects", "보관한 프로젝트 #개")}>
          {away.map((group) => <ProjectFolder key={group.name} group={group} />)}</Fold>}
        {!!all.length && none && (text || filter.value !== "all") && <p class="note">{t("No matching tasks", "일치하는 작업이 없습니다")}</p>}
      </div>
      <UpdateRow />
      <div class="bar side-foot">
        {prefs.value.showUsage && <Usage key={host?.config.id} host={host} />}
        <div class="grow" />
        <button type="button" class="ib" aria-label={t("Settings", "설정")} title={t("Settings (Ctrl+,)", "설정 (Ctrl+,)")} onClick={() => openSettings()}><Icon name="settings" /></button>
      </div>
      <ResizeHandle label={t("Sidebar width", "사이드바 너비")} min={220} max={420} value={width} reset={284} change={(v) => (leftWidth.value = v)} />
    </aside>
  );
}
