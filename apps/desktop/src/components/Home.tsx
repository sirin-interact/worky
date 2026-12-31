// What the middle of the window shows while no task is open, or while an open
// task has nothing running.

import { useState } from "preact/hooks";

import { agentOf, type Status } from "../lib/agents.ts";
import { many, t } from "../lib/i18n.ts";
import { installed, offered, startOf, startsWith, takesRequest } from "../lib/launch.ts";
import { openSettings } from "../lib/preferences.ts";
import {
  allWorkspaces, connectionDetail, counts, dialog, hosts, isAway, now, reconnectHost, select, showTab, startLauncher, type Workspace,
} from "../lib/store.ts";
import { ago } from "../lib/util.ts";
import { Greeting } from "./Greeting.tsx";
import { QuickTask } from "./QuickTask.tsx";
import { openLaunch } from "./Options.tsx";
import { Asked, isAsked } from "./Questions.tsx";
import { AgentMark, Face, Icon, StateMark, type IconName } from "./Icons.tsx";

function Action({ icon, color, label, hint, disabled, onClick }: { icon: IconName; color: string; label: string; hint?: string; disabled?: boolean; onClick: (event: MouseEvent & { currentTarget: HTMLButtonElement }) => void }) {
  return (
    <button type="button" class="home-row" disabled={disabled} onClick={onClick}>
      <span class="slot"><Icon name={icon} size={17} color={`var(--${color})`} /></span><span class="cut grow">{label}</span>{hint && <span class="aside">{hint}</span>}
    </button>
  );
}

function Waiting({ ws }: { ws: Workspace }) {
  return (
    <button type="button" class="home-row" onClick={() => { select(ws); if (ws.agent) showTab(ws, "s:" + ws.agent.id); }}>
      <span class="slot">{ws.agent ? <AgentMark kind={agentOf(ws.agent)} size={17} /> : <Icon name="git-branch" size={17} color="var(--dim)" />}</span>
      <span class="cut grow">{ws.title}<span class="where">{ws.project.name}{!ws.host.config.local && " · " + ws.host.config.label}</span></span>
      <StateMark status={ws.status} />
      <span class="aside num">{ws.activityAt && ago(ws.activityAt, now.value)}</span>
    </button>
  );
}

export function Home() {
  const all = allWorkspaces.value;
  const machine = hosts.value.find((h) => h.ready) ?? hosts.value[0];
  const ready = !!machine?.ready;
  const n = counts.value;
  const here = all.filter((ws) => !isAway(ws));
  const done = here.filter((ws) => ws.status === "done").length;
  const waiting = all.filter((ws) => ws.status === "wait");
  const latest = here.filter((ws) => ws.status !== "wait" && ws.activityAt).sort((a, b) => b.activityAt.localeCompare(a.activityAt));
  const shown = (waiting.length ? waiting : latest).slice(0, 5);
  const title = n.wait ? many(n.wait, "task is waiting for you", "tasks are waiting for you", "입력을 기다리는 작업이 #개 있습니다")
    : n.run ? many(n.run, "task is running", "tasks are running", "작업 #개가 실행 중입니다")
    : all.length ? t("Nothing needs you right now", "지금 기다리는 작업이 없습니다")
    // Whether there are projects is only known once the daemon has said so.
    : ready ? t("Add your first project", "첫 프로젝트를 추가하세요")
    : !machine || machine.state === "connecting" || machine.state === "open" ? t("Connecting…", "연결 중…") : t("Not connected", "연결되지 않음");
  const rest = [n.wait && n.run ? t(`${n.run} running`, `실행 중 ${n.run}개`) : "", done ? t(`${done} done`, `완료 ${done}개`) : ""].filter(Boolean).join(", ");
  const first: Status = n.wait ? "wait" : n.run ? "run" : done ? "done" : "idle";
  const others = (["run", "done"] as Status[]).filter((s) => s !== first && (s === "run" ? n.run : done));
  return (
    <div class="home scroll"><div class="home-body">
      <div class="faces"><Face status={first} width={92} />{others.map((s) => <Face key={s} status={s} width={56} />)}</div>
      <h1>{title}</h1>
      {rest && <p class="home-rest">{rest}</p>}
      {machine && !ready && machine.state !== "connecting" && <div class="strip warn"><Icon name="unplug" size={17} /><span class="grow">{connectionDetail(machine)}</span>
        <button type="button" class="btn s" onClick={() => reconnectHost(machine.config.id)}>{t("Reconnect", "다시 연결")}</button></div>}
      {!!shown.length && <section><h2>{waiting.length ? t("Needs input", "입력 대기") : t("Recent", "최근 작업")}</h2>{shown.map((ws) => <Waiting key={ws.key} ws={ws} />)}</section>}
      <section>
        <h2>{t("Get started", "시작하기")}</h2>
        {!!all.length && <Action icon="git-branch-plus" color="mint" label={t("New task", "새 작업")} hint="Ctrl Shift N" disabled={!ready} onClick={() => (dialog.value = { kind: "workspace" })} />}
        <Action icon="folder-plus" color="apricot" label={t("Add project", "프로젝트 추가")} hint="Ctrl O" disabled={!ready} onClick={() => (dialog.value = { kind: "project" })} />
        <Action icon="cloud-download" color="sky" label={t("Clone a repository", "저장소 복제")} disabled={!ready} onClick={() => (dialog.value = { kind: "project", mode: "clone" })} />
        <Action icon="monitor-smartphone" color="lilac" label={t("Connect a device", "기기 연결")} onClick={() => (dialog.value = { kind: "host" })} />
      </section>
    </div></div>
  );
}

/** An open task in which nothing runs yet, or one that is asked for something new. */
export function TaskStart({ ws }: { ws: Workspace }) {
  // The list stays until the first tab is there, and a second click would open another one.
  const [starting, setStarting] = useState(false);
  const open = async (id: string) => {
    setStarting(true);
    await startLauncher(ws, id);
    setStarting(false);
  };
  // Without an agent that takes requests there is only what can be opened.
  const asks = offered(ws.host).some((l) => installed(ws.host, l.id) && takesRequest(ws.host, startOf(ws.host, l.id)));
  // The folder of a worker says how it does, and has nothing else started in it.
  if (isAsked(ws)) return <section class="sheet"><div class="body" /><Asked ws={ws} /></section>;
  if (asks) return <section class="sheet"><div class="body"><Greeting detail={ws.project.name + (ws.branch && " · " + ws.branch)} /></div><QuickTask key={ws.key} ws={ws} /></section>;
  return (
    <div class="home scroll"><div class="home-body">
      <h1 class="cut">{ws.title}</h1>
      <p class="home-rest cut">{ws.project.name}{ws.branch !== ws.title && " · " + ws.branch}</p>
      <section>
        <h2>{t("Start", "시작하기")}</h2>
        {offered(ws.host).map((l) => {
          const ok = installed(ws.host, l.id);
          return (
            <button key={l.id} type="button" class="home-row" disabled={!ws.host.ready || starting}
              onClick={() => ok ? void open(l.id) : openSettings("agents", { hostId: ws.hostId, provider: l.id })}>
              <span class="slot"><AgentMark kind={l.kind} size={17} /></span><span class="cut grow">{l.label}</span>
              <span class="aside">{ok ? startsWith(ws.host, l.id) : t("Not installed", "설치되지 않음")}</span>
            </button>
          );
        })}
        <Action icon="sliders-horizontal" color="muted" label={t("Open with options…", "옵션 바꿔서 열기…")} disabled={!ws.host.ready} onClick={(e) => openLaunch(ws, e.currentTarget)} />
      </section>
    </div></div>
  );
}
