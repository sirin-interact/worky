// The list of tasks. A task is one of a project's worktrees and whatever runs
// in it.

import { useEffect } from "preact/hooks";

import { agentOf, modelName, type Status } from "../lib/agents.ts";
import { RequestError } from "../lib/daemon.ts";
import { josa, t } from "../lib/i18n.ts";
import { dirtyUnder, forgetProject } from "../lib/operations.ts";
import { knownModels } from "../lib/options.ts";
import { openSettings, prefs } from "../lib/preferences.ts";
import {
  ask, clientOf, closedProjects, connectionDetail, counts, current, dialog, filter, groups, hosts, modelOf, now, query,
  reconnectHost, report, select, startSession, supports,
  type Filter, type Host, type ProjectGroup, type Workspace,
} from "../lib/store.ts";
import { findProject, focusField, leftWidth, panels, projectSearch, toggleLeft } from "../lib/ui.ts";
import { ago, classes } from "../lib/util.ts";
import { DecisionButton } from "./Decisions.tsx";
import { ResizeHandle } from "./Chrome.tsx";
import { hostName } from "./Form.tsx";
import { AgentMark, Icon, StateMark } from "./Icons.tsx";
import { openMenu, type MenuItem } from "./Menu.tsx";
import { Usage } from "./Usage.tsx";

function matches(ws: Workspace, text: string): boolean {
  return [ws.title, ws.name, ws.branch, ws.host.config.label, ws.host.hostname, ...ws.sessions.map((s) => agentOf(s).name)]
    .some((field) => field.toLowerCase().includes(text));
}

function passes(ws: Workspace, f: Filter): boolean {
  if (f === "all") return true;
  if (f === "remote") return !ws.host.config.local;
  return ws.status === f;
}

export async function removeTask(ws: Workspace, force = false): Promise<void> {
  if (dirtyUnder(ws.host, [ws.path])) return report(t("Save the files you're editing first.", "편집 중인 파일을 먼저 저장하세요."));
  if (!force && !(await ask(t(`Delete ${ws.title}?`, `${ws.title} 작업을 삭제할까요?`), t("Delete task", "작업 삭제"),
    t(`Its folder is deleted. The branch ${ws.branch} stays.`, "작업 폴더를 지웁니다. 브랜치 " + josa(ws.branch, "은", "는") + " 남습니다.")))) return;
  const client = clientOf(ws.hostId);
  try {
    // The folder cannot go while a process still runs in it.
    await Promise.all(ws.sessions.map((s) => client.request("session.close", { sessionId: s.id })));
    await client.request("worktree.remove", { projectId: ws.projectId, path: ws.path, force });
    if (current.value?.key === ws.key) select(null);
  } catch (error) {
    const changed = error instanceof RequestError && error.code === "git_failed" && /modified|untracked|dirty/i.test(error.message);
    if (!force && changed && (await ask(t("Discard the changes in it?", "커밋하지 않은 변경 사항을 버릴까요?"), t("Discard and delete", "버리고 삭제"),
      t("You can't undo this.", "버린 내용은 복구할 수 없습니다.")))) {
      await removeTask({ ...ws, sessions: [] }, true);
      return;
    }
    report(error);
  }
}

export function taskMenu(ws: Workspace): (MenuItem | null)[] {
  const icon = (name: Parameters<typeof Icon>[0]["name"]) => <Icon name={name} size={15} />;
  return [
    { label: t("Rename", "이름 바꾸기"), icon: icon("pencil"), disabled: !ws.host.ready,
      onPick: () => (dialog.value = { kind: "title", workspace: ws, name: ws.tree.title }) },
    { label: t("New terminal", "새 터미널"), icon: icon("square-terminal"), disabled: !ws.host.ready,
      onPick: () => { select(ws); void startSession(ws); } },
    { label: t("Copy path", "경로 복사"), icon: icon("copy"), onPick: () => void navigator.clipboard.writeText(ws.path).catch(report) },
    null,
    { label: t("Delete task", "작업 삭제"), icon: icon("trash-2"), danger: true, disabled: ws.tree.main || !ws.host.ready, onPick: () => void removeTask(ws) },
  ];
}

function TaskRow({ ws }: { ws: Workspace }) {
  const active = current.value?.key === ws.key;
  const model = ws.agent && modelName(modelOf(ws.agent), knownModels(agentOf(ws.agent).id, ws.host.info?.models));
  // With nothing more to say than its branch, one line is enough.
  const quiet = !ws.agent && (ws.title === ws.branch || !ws.tree.title);
  const age = ws.activityAt ? ago(ws.activityAt, now.value) : "";
  const common = {
    type: "button" as const, title: [ws.title, ws.branch, hostName(ws.host), ws.path].join("\n"), "aria-current": active ? "page" as const : undefined,
    onClick: () => select(ws), onContextMenu: (event: MouseEvent) => openMenu(event, taskMenu(ws)),
  };
  const mark = <span class="slot">{ws.agent ? <AgentMark kind={agentOf(ws.agent)} />
    : <Icon name={ws.sessions.length ? "square-terminal" : "git-branch"} size={15} color="var(--dim)" />}</span>;
  const device = !ws.host.config.local && <span class="device"><Icon name="server" size={12} color="var(--lilac)" />{ws.host.config.label}</span>;
  if (quiet) return (
    <button {...common} class="task quiet">
      {mark}<span class="cut grow">{ws.title}</span>{device}{ws.host.state !== "open" && <StateMark status="off" />}
    </button>
  );
  return (
    <button {...common} class={classes("task", ws.status === "wait" && "wait")}>
      {mark}
      <span class="task-top"><span class="cut grow title">{ws.title}</span><StateMark status={ws.host.state === "open" ? ws.status : "off"} />
        {age && <span class="age">{age}</span>}</span>
      <span class="task-meta">{device}{model && <span class="model cut">{model}</span>}<span class="cut">{ws.branch}</span></span>
    </button>
  );
}

function ProjectFolder({ group }: { group: ProjectGroup }) {
  const text = query.value.trim().toLowerCase();
  const filtered = !!text || filter.value !== "all";
  const items = group.workspaces.filter((ws) =>
    passes(ws, filter.value) && (!text || group.name.toLowerCase().includes(text) || matches(ws, text)));
  if (filtered && !items.length) return null;
  const open = filtered || !closedProjects.value[group.name];
  const create = () => (dialog.value = { kind: "workspace", project: group.name });
  const menu = (event: MouseEvent) => openMenu(event, [
    { label: t("New task", "새 작업"), icon: <Icon name="plus" size={15} />, onPick: create },
    null,
    ...group.members.flatMap(({ host, project }) => {
      const where = group.members.length > 1 ? hostName(host) : undefined;
      return [
        { label: t("Rename project", "프로젝트 이름 바꾸기"), hint: where, icon: <Icon name="pencil" size={15} />, disabled: !host.ready,
          onPick: () => (dialog.value = { kind: "rename", hostId: host.config.id, projectId: project.id, name: project.name }) },
        { label: t("Remove from the list", "목록에서 빼기"), hint: where, icon: <Icon name="x" size={15} />, danger: true, disabled: !host.ready,
          onPick: () => void forgetProject(host, project) },
      ];
    }),
  ]);
  const inside = (["wait", "run", "done"] as Status[]).map((status) => [status, items.filter((ws) => ws.status === status).length] as const).filter(([, n]) => n);
  return (
    <section class="project">
      <div class="project-head" onContextMenu={menu}>
        <button type="button" class="project-fold" aria-expanded={open} title={open ? t("Collapse", "접기") : t("Expand", "펼치기")}
          onClick={() => (closedProjects.value = { ...closedProjects.value, [group.name]: open })}>
          <span class="slot"><Icon name={open ? "chevron-down" : "chevron-right"} size={14} /></span>
          <span class="cut grow">{group.name}</span>
          {!open && <span class="inside num">{inside.map(([status, n]) => <span key={status}><StateMark status={status} size={12} />{n}</span>)}<span>{items.length}</span></span>}
        </button>
        <button type="button" class="ib" aria-label={t(`New task in ${group.name}`, `${group.name} 새 작업`)} title={t("New task", "새 작업")} onClick={create}><Icon name="plus" size={15} /></button>
      </div>
      {open && items.map((ws) => <TaskRow key={ws.key} ws={ws} />)}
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

function addMenu(event: MouseEvent) {
  openMenu(event.currentTarget as Element, [
    { label: t("New task", "새 작업"), icon: <Icon name="git-branch-plus" size={15} />, hint: "Ctrl Shift N", disabled: !groups.value.length, onPick: () => (dialog.value = { kind: "workspace" }) },
    { label: t("Add project", "프로젝트 추가"), icon: <Icon name="folder-plus" size={15} />, hint: "Ctrl O", onPick: () => (dialog.value = { kind: "project" }) },
    { label: t("Connect a device", "기기 연결"), icon: <Icon name="monitor-smartphone" size={15} />, onPick: () => (dialog.value = { kind: "host" }) },
  ]);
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
      <DecisionButton />
      <div class="side-list" data-compact={prefs.value.compact || undefined}>
        {all.map((group) => <ProjectFolder key={group.name} group={group} />)}
        {!!all.length && none && (text || filter.value !== "all") && <p class="note">{t("No matching tasks", "일치하는 작업이 없습니다")}</p>}
      </div>
      <div class="bar side-foot">
        <button type="button" class="ib" aria-label={t("Add project", "프로젝트 추가")} title={t("Add project (Ctrl+O)", "프로젝트 추가 (Ctrl+O)")} onClick={() => (dialog.value = { kind: "project" })}><Icon name="folder-plus" /></button>
        <button type="button" class="ib" aria-label={t("Devices", "기기")} title={t("Devices", "기기")} onClick={() => openSettings("hosts")}><Icon name="monitor-smartphone" /></button>
        <div class="grow" />
        {prefs.value.showUsage && <Usage key={host?.config.id} host={host} />}
        <button type="button" class="ib" aria-label={t("Settings", "설정")} title={t("Settings (Ctrl+,)", "설정 (Ctrl+,)")} onClick={() => openSettings()}><Icon name="settings" /></button>
      </div>
      <ResizeHandle label={t("Sidebar width", "사이드바 너비")} min={220} max={420} value={width} reset={284} change={(v) => (leftWidth.value = v)} />
    </aside>
  );
}
