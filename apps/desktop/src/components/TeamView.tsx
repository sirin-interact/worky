// A list of things to do that is shared with others, in the middle of the
// window.

import type { Team, TeamItem, TeamPending } from "@worky/protocol";
import { useEffect, useRef, useState } from "preact/hooks";

import { josa, t } from "../lib/i18n.ts";
import { ask, clientOf, dialog, hostOf, now, projects, report } from "../lib/store.ts";
import { change, keepList, leaveTeam, newId, send, startItem, starting, taskOf } from "../lib/teamActions.ts";
import { sections, type TeamList } from "../lib/teamList.ts";
import { checkTeams, lists, showTeam, teamKey, teamOf, type TeamRef } from "../lib/teams.ts";
import { nativeWindow, panels, toggleLeft } from "../lib/ui.ts";
import { ago, classes } from "../lib/util.ts";
import { messageFor, teamProblem } from "../lib/validation.ts";
import { Icon } from "./Icons.tsx";
import { openMenu } from "./Menu.tsx";

const former = () => t("Former member", "나간 구성원");

function Notes({ at, item, list }: { at: TeamRef; item: TeamItem; list: TeamList }) {
  const [text, setText] = useState("");
  const add = async () => { if (text.trim() && (await change(at, { kind: "note", itemId: item.id, text }))) setText(""); };
  return <>
    {item.notes.map((note) => <div key={note.id} class="todo-note"><p>{note.text}</p>
      <span class="aside">{list.members[note.by]?.name ?? former()} · {ago(note.at, now.value)}</span></div>)}
    <label class="box s"><input aria-label={t("Add a note", "메모 추가")} placeholder={t("Add a note", "메모 추가")} value={text} maxLength={1000}
      onInput={(e) => setText(e.currentTarget.value)} onKeyDown={(e) => { if (e.key === "Enter" && !e.isComposing) { e.preventDefault(); void add(); } }} /></label>
  </>;
}

function Row({ at, team, item, list, open, toggle }: { at: TeamRef; team: Team; item: TeamItem; list: TeamList; open: boolean; toggle: () => void }) {
  const [working, setBusy] = useState(false);
  const making = starting.value.includes(item.id);
  const busy = working || making;
  const mine = item.owner === team.me;
  const taken = item.state === "doing" && !mine;
  const owner = item.owner && (mine ? t("Me", "나") : list.members[item.owner]?.name ?? former());
  const here = item.state === "doing" && taskOf(at, team, item);
  const queued = team.pending.some((p) => !p.error && p.command.itemId === item.id);
  const act = async (work: () => Promise<unknown>) => { setBusy(true); await work(); setBusy(false); };
  const simple = (kind: "release" | "done" | "reopen" | "remove" | "claim", force = false) => act(() => change(at, { kind, itemId: item.id, ...(force ? { force } : {}) }));
  const takeOver = async () => {
    if (await ask(t(`Take it over from ${owner}?`, `${owner} 님의 일을 넘겨받을까요?`), t("Take over", "넘겨받기"))) await simple("claim", true);
  };
  const remove = async () => {
    if (await ask(t(`Delete ${item.title}?`, `${josa(item.title, "을", "를")} 삭제할까요?`), t("Delete", "삭제"), "", true)) await simple("remove", taken);
  };
  const connected = team.status === "open";
  const icon = (name: Parameters<typeof Icon>[0]["name"]) => <Icon name={name} size={15} />;
  const menu = [
    { label: t("Edit", "수정"), icon: icon("pencil"), disabled: !connected, onPick: () => (dialog.value = { kind: "team-item" as const, ...at, itemId: item.id }) },
    ...(item.state === "open" ? [{ label: t("Take it without starting", "맡기만 하기"), icon: icon("check"), disabled: !connected, onPick: () => void simple("claim") }] : []),
    ...(item.state === "doing" && mine ? [{ label: t("Put it back", "내려놓기"), icon: icon("undo-2"), onPick: () => void simple("release") }] : []),
    ...(taken ? [{ label: t("Take it over", "넘겨받기"), icon: icon("arrow-right"), disabled: !connected, onPick: () => void takeOver() }] : []),
    null,
    { label: t("Delete", "삭제"), icon: icon("trash-2"), danger: true, disabled: !connected, onPick: () => void remove() },
  ];
  const mark = item.state === "done" ? t("Reopen", "다시 열기") : t("Mark as done", "완료로 표시");
  return (
    <article class={classes("todo", open && "open")} data-state={item.state} onContextMenu={(e) => openMenu(e, menu)}>
      <div class="todo-line">
        <button type="button" class="todo-mark" role="checkbox" aria-checked={item.state === "done"} aria-label={mark} title={mark} disabled={busy || taken || item.state === "done" && !connected}
          onClick={() => void simple(item.state === "done" ? "reopen" : "done")}>{item.state === "done" && <Icon name="check" size={13} />}</button>
        <button type="button" class="todo-main" aria-expanded={open} onClick={toggle}>
          <span class="cut title">{item.title}</span>
          {!!(owner || item.branch || item.notes.length || queued) && <span class="todo-meta">
            {owner && <span class={mine ? "mine" : undefined}>{owner}</span>}
            {item.state !== "open" && <span class="num">{ago(item.stateAt, now.value)}</span>}
            {item.state === "doing" && item.branch && <span class="cut">{item.branch}</span>}
            {!!item.notes.length && <span class="num">{t(`${item.notes.length} notes`, `메모 ${item.notes.length}`)}</span>}
            {queued && <span class="waiting">{t("Waiting to be sent", "보내기 대기")}</span>}
          </span>}
        </button>
        {(item.state === "open" || item.state === "doing" && mine) && <button type="button" class="btn s" disabled={busy || !connected && !here}
          onClick={() => void startItem(at, team, item)}>{making ? t("Starting…", "시작하는 중…") : here ? t("Open", "열기") : t("Start", "시작")}</button>}
        <button type="button" class="ib s" aria-label={t(`Menu of ${item.title}`, `${item.title} 메뉴`)} onClick={(e) => openMenu(e.currentTarget, menu)}><Icon name="ellipsis" size={15} /></button>
      </div>
      {open && <div class="todo-more">
        {item.body && <p class="todo-body">{item.body}</p>}
        <Notes at={at} item={item} list={list} />
      </div>}
    </article>
  );
}

/** What was asked for while the host was away and is not in the list yet, or was refused. */
function Pending({ at, team, list, entry }: { at: TeamRef; team: Team; list: TeamList; entry: TeamPending }) {
  const { command: c, error } = entry;
  if (!error && c.kind !== "add") return null;
  const discard = () => void clientOf(at.hostId).request("team.discard", { teamId: team.id, commandId: c.id }).catch(report);
  const what = c.title || list.items[c.itemId ?? ""]?.title || c.text || "";
  return <div class={classes("strip", error && "warn")}>
    <Icon name={error ? "triangle-alert" : "history"} size={16} color={error ? undefined : "var(--dim)"} />
    <span class="grow">{what}<span class="aside">{error ? teamProblem(error) || error : t("Waiting to be sent", "보내기 대기")}</span></span>
    <button type="button" class="ib s" aria-label={error ? t("Close", "닫기") : t("Don't send", "보내지 않기")} title={error ? t("Close", "닫기") : t("Don't send", "보내지 않기")} onClick={discard}><Icon name="x" size={14} /></button>
  </div>;
}

function Status({ at, team, list }: { at: TeamRef; team: Team; list?: TeamList }) {
  if (team.status === "open" || team.status === "connecting") return null;
  const host = Object.values(list?.members ?? {}).find((m) => m.host);
  const again = () => checkTeams();
  const text = team.status === "offline" ? host ? t(`${host.name}'s computer isn't connected`, `${host.name} 님의 PC와 연결되지 않았습니다`) : t("The host's computer isn't connected", "팀장 PC와 연결되지 않았습니다")
    : team.status === "removed" ? t("You're no longer in this team", "더 이상 이 팀의 구성원이 아닙니다")
    : t("The list on this computer can't be read. Another member can take it over.", "이 PC의 목록을 읽을 수 없습니다. 다른 구성원이 이어받을 수 있습니다.");
  return <div class="strip warn" role="status"><Icon name={team.status === "damaged" ? "triangle-alert" : "unplug"} size={17} /><span class="grow">{text}
      {team.status === "offline" && team.hostSeenAt && <span class="aside">{t(`Seen ${ago(team.hostSeenAt, now.value)}`, `마지막 접속 ${ago(team.hostSeenAt, now.value)}`)}</span>}</span>
    {team.status === "offline" && !!list && <button type="button" class="btn quiet s" onClick={() => void keepList(at)}>{t("Take over", "이어받기")}</button>}
    {team.status !== "damaged" && <button type="button" class="btn s" onClick={again}>{t("Try again", "다시 연결")}</button>}</div>;
}

export function TeamView({ at }: { at: TeamRef }) {
  const team = teamOf(at);
  const list = lists.value[teamKey(at)];
  const host = hostOf(at.hostId);
  const [title, setTitle] = useState("");
  const draft = useRef({ text: "", id: "" });
  const [open, setOpen] = useState("");
  const [showDone, setShowDone] = useState(false);
  useEffect(() => { showTeam(at); }, [host?.ready]);
  if (!team) return <main class="workbench" />;

  const connected = !!host?.ready;
  const { doing, open: left, done } = sections(list ?? { epoch: 0, rev: 0, items: {}, members: {} }, team.me);
  const add = async () => {
    const text = title.trim();
    if (!text) return;
    setTitle("");
    if (draft.current.text !== text) draft.current = { text, id: newId() };
    const { id } = draft.current;
    try {
      await send(at, { kind: "add", title: text }, id);
      if (draft.current.id === id) draft.current = { text: "", id: "" };
    } catch (error) { setTitle(text); report(messageFor(error)); }
  };
  const candidates = projects.value[at.hostId] ?? [];
  const link = (projectId: string) => void clientOf(at.hostId).request("team.link", { teamId: team.id, projectId }).catch(report);
  const pickProject = (e: MouseEvent) => openMenu(e.currentTarget as Element, candidates.map((p) => ({ label: p.name, checked: p.id === team.projectId, onPick: () => link(p.id) })));
  const menu = (e: MouseEvent) => openMenu(e.currentTarget as Element, [
    { label: t("Add with details", "자세히 추가"), icon: <Icon name="plus" size={15} />, onPick: () => (dialog.value = { kind: "team-item", ...at }) },
    null,
    { label: team.host ? t("End the team", "팀 없애기") : t("Leave the team", "팀에서 나가기"), icon: <Icon name="x" size={15} />, danger: team.host, onPick: () => void leaveTeam(at, team) },
  ]);
  const rows = (items: TeamItem[]) => items.map((item) => <Row key={item.id} at={at} team={team} item={item} list={list!} open={open === item.id} toggle={() => setOpen(open === item.id ? "" : item.id)} />);
  const linked = candidates.some((p) => p.id === team.projectId);

  return (
    <main class="workbench"><section class="group main">
      <div class={classes("bar", nativeWindow && "with-controls")} data-tauri-drag-region="">
        {!panels.value.left && <button type="button" class="ib" aria-label={t("Open sidebar", "사이드바 열기")} title={t("Open sidebar (Ctrl+B)", "사이드바 열기 (Ctrl+B)")} onClick={() => toggleLeft(true)}><Icon name="panel-left" /></button>}
        <div class="grow drag" data-tauri-drag-region="" />
      </div>
      <section class="sheet"><div class="body"><div class="scroll team"><div class="team-body" inert={!connected}>
        <header>
          <h1 class="cut">{team.name}</h1>
          <button type="button" class="btn s" onClick={() => (dialog.value = { kind: "team-members", ...at })}><Icon name="users" size={15} />
            {t(`${team.online.length} of ${Object.keys(list?.members ?? {}).length} online`, `${Object.keys(list?.members ?? {}).length}명 중 ${team.online.length}명 접속`)}</button>
          <button type="button" class="ib" aria-label={t("Team menu", "팀 메뉴")} onClick={menu}><Icon name="ellipsis" /></button>
        </header>
        <Status at={at} team={team} list={list} />
        {!linked && !!candidates.length && <div class="strip"><Icon name="folder-git-2" size={17} color="var(--apricot)" /><span class="grow">{team.repo || t("No project is linked", "연결된 프로젝트가 없습니다")}</span>
          <button type="button" class="btn s" onClick={pickProject}>{t("Link a project", "프로젝트 연결")}</button></div>}
        {list && team.pending.map((entry) => <Pending key={entry.command.id} at={at} team={team} list={list} entry={entry} />)}
        <label class="box todo-add"><Icon name="plus" size={16} color="var(--dim)" />
          <input id="todo-title" aria-label={t("Add something to do", "할 일 추가")} placeholder={t("Add something to do", "할 일 추가")} value={title} maxLength={200} disabled={team.status === "removed" || team.status === "damaged"}
            onInput={(e) => setTitle(e.currentTarget.value)} onKeyDown={(e) => { if (e.key === "Enter" && !e.isComposing) { e.preventDefault(); void add(); } }} /></label>
        {!!doing.length && <section><h2>{t("In progress", "진행 중")}<span class="num">{doing.length}</span></h2>{rows(doing)}</section>}
        {!!left.length && <section><h2>{t("To do", "할 일")}<span class="num">{left.length}</span></h2>{rows(left)}</section>}
        {!!done.length && <section><h2><button type="button" aria-expanded={showDone} onClick={() => setShowDone(!showDone)}><Icon name={showDone ? "chevron-down" : "chevron-right"} size={14} />{t("Done", "완료")}<span class="num">{done.length}</span></button></h2>
          {showDone && rows(done)}</section>}
      </div></div></div></section>
    </section></main>
  );
}
