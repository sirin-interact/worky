// The dialogs about a team: joining one, who is in it, and an item's text.

import { useEffect, useState } from "preact/hooks";

import { t } from "../lib/i18n.ts";
import { ask, clientOf, dialog, now, report, say, type Dialog } from "../lib/store.ts";
import { newId, send } from "../lib/teamActions.ts";
import { lists, showTeam, teamKey, teamOf, type TeamRef } from "../lib/teams.ts";
import { draftsOf, useDraft } from "../lib/unsent.ts";
import { ago } from "../lib/util.ts";
import { messageFor } from "../lib/validation.ts";
import { close, Field, Foot, Frame } from "./Form.tsx";
import { Icon } from "./Icons.tsx";

/** What was typed to join a team, while a question stands in the place of the window, and then the answer. */
let paused: { link: string; name: string; sure: boolean } | undefined;

export function JoinTeam({ hostId }: { hostId: string }) {
  const [before] = useState(paused);
  const [link, setLink] = useState(before?.link ?? "");
  const [name, setName] = useState(before?.name ?? "");
  const [busy, setBusy] = useState(!!before?.sure);
  const [error, setError] = useState("");
  const submit = async (force = false) => {
    setBusy(true);
    setError("");
    try {
      const { team } = await clientOf(hostId).request("team.join", { link, ...(name.trim() ? { as: name.trim() } : {}), ...(force ? { force } : {}) });
      close();
      showTeam({ hostId, teamId: team.id });
    } catch (e) {
      if ((e as { code?: string }).code !== "in_use" || force) { setError(messageFor(e)); return setBusy(false); }
      const sure = await ask(t("Give up the list on this computer?", "이 PC의 목록 대신 링크의 목록을 쓸까요?"), t("Use the other one", "링크의 목록 쓰기"), t("The one on this computer is replaced.", "이 PC의 목록은 링크의 목록으로 바뀝니다."), true);
      paused = { link, name, sure };
      dialog.value = { kind: "team-join", hostId };
    }
  };
  useEffect(() => {
    paused = undefined;
    if (before?.sure) void submit(true);
  }, []);
  return <Frame title={t("Join a team", "팀 참여")} width={400} busy={busy} onSubmit={() => { if (link.trim()) void submit(); }}>
    <div class="fields">
      <Field label={t("Link", "링크")} wrong={error}><input data-first class="box mono" aria-label={t("Invitation link", "초대 링크")} placeholder="worky://team/…" value={link} readOnly={busy} spellcheck={false} autoComplete="off"
        onInput={(e) => { setLink(e.currentTarget.value); setError(""); }} /></Field>
      <Field label={t("Your name", "내 이름")}><input class="box" aria-label={t("Your name", "내 이름")} placeholder={t("Optional", "선택")} value={name} readOnly={busy} maxLength={60} onInput={(e) => setName(e.currentTarget.value)} /></Field>
    </div>
    <Foot action={t("Join", "참여")} busy={busy} busyText={t("Connecting…", "연결 중…")} disabled={!link.trim()} />
  </Frame>;
}

export function Members({ hostId, teamId }: TeamRef) {
  const at = { hostId, teamId };
  const team = teamOf(at);
  const [invite, setInvite] = useState<{ link: string; expiresAt: string }>();
  const [error, setError] = useState("");
  const host = !!team?.host;
  const load = (renew = false) => clientOf(hostId).request("team.invite", { teamId, ...(renew ? { renew } : {}) }).then(setInvite, (e) => setError(messageFor(e)));
  useEffect(() => { if (host) void load(); }, [host]);
  if (!team) return null;
  const members = Object.values(lists.value[teamKey(at)]?.members ?? {})
    .sort((a, b) => Number(b.host) - Number(a.host) || a.joinedAt.localeCompare(b.joinedAt));
  const copy = () => { if (invite) navigator.clipboard.writeText(invite.link).then(() => say(t("Link copied", "링크를 복사했습니다")), report); };
  const remove = async (id: string, name: string) => {
    if (await ask(t(`Remove ${name} from the team?`, `${name} 님을 내보낼까요?`), t("Remove", "내보내기"), t("The invitation link stops working too.", "지금의 초대 링크도 쓸 수 없게 됩니다."))) {
      await clientOf(hostId).request("team.removeMember", { teamId, memberId: id }).catch(report);
    }
    dialog.value = { kind: "team-members", ...at };
  };
  const days = invite ? Math.max(1, Math.round((Date.parse(invite.expiresAt) - now.value) / 86400000)) : 0;
  return <Frame title={t("Members", "구성원")} width={380} closes>
    <div class="fields">
      {host && <div class="box"><input data-first class="mono" aria-label={t("Invitation link", "초대 링크")} readOnly value={invite?.link ?? ""} onFocus={(e) => e.currentTarget.select()} />
        {!!days && <span class="aside" title={t(`Good for ${days} days`, `${days}일 동안 쓸 수 있음`)}>{t(`${days}d`, `${days}일`)}</span>}
        <button type="button" class="ib s" disabled={!invite} aria-label={t("Copy the link", "링크 복사")} title={t("Copy the link", "링크 복사")} onClick={copy}><Icon name="copy" size={14} /></button>
        <button type="button" class="ib s" aria-label={t("New link", "새 링크로 바꾸기")} title={t("New link", "새 링크로 바꾸기")} onClick={() => void load(true)}><Icon name="refresh-cw" size={13} /></button></div>}
      {error && <p class="wrong" role="alert">{error}</p>}
      <div class="people scroll">{members.map((m) => {
        const here = team.online.includes(m.id);
        const state = here ? t("Online", "접속 중") : t("Not connected", "연결되지 않음");
        return <div key={m.id} class="row">
          <span class={here ? "dot here" : "dot faint"} role="img" aria-label={state} title={state} />
          <span class="cut grow">{m.name}<span class="where">{[m.id === team.me && t("Me", "나"), m.host && t("Host", "팀장")].filter(Boolean).join(" · ")}</span></span>
          {!here && <span class="aside">{ago(m.host && team.hostSeenAt || m.seenAt, now.value)}</span>}
          {host && m.id !== team.me && <button type="button" class="ib s" aria-label={t(`Remove ${m.name}`, `${m.name} 내보내기`)} title={t("Remove", "내보내기")} onClick={() => void remove(m.id, m.name)}><Icon name="x" size={13} /></button>}
        </div>;
      })}</div>
    </div>
  </Frame>;
}

/** What was typed for an item, for a window that was closed by accident. */
const texts = draftsOf(() => dialog.peek()?.kind === "team-item");

export function ItemDialog({ data }: { data: Extract<Dialog, { kind: "team-item" }> }) {
  // The text it was opened with: what others change meanwhile is not lost.
  const [old] = useState(() => data.itemId ? lists.peek()[teamKey(data)]?.items[data.itemId] : undefined);
  // Only good for the text it was begun from: over a newer one it would take back what others wrote.
  const key = [teamKey(data), old?.id, old?.textRev].join("\n");
  const [title, setTitle] = useDraft(texts, key + "\ntitle", old?.title);
  const [body, setBody] = useDraft(texts, key + "\nbody", old?.body);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [id] = useState(newId);
  const submit = async () => {
    setBusy(true);
    try {
      await send(data, old ? { kind: "edit", itemId: old.id, title, body, expect: old.textRev } : { kind: "add", title, body }, old ? undefined : id);
      for (const part of ["title", "body"]) texts.delete(key + "\n" + part);
      close();
    } catch (e) { setError(messageFor(e)); setBusy(false); }
  };
  return <Frame title={old ? t("Edit", "할 일 수정") : t("Add something to do", "할 일 추가")} header={false} width={460} busy={busy} onSubmit={() => { if (title.trim()) void submit(); }}>
    <div class="written">
      <input data-first aria-label={t("Title", "제목")} placeholder={t("Title", "제목")} value={title} readOnly={busy} maxLength={200} autoComplete="off" onInput={(e) => setTitle(e.currentTarget.value)} />
      <textarea class="scroll" aria-label={t("Details", "내용")} placeholder={t("Details", "내용")} rows={4} value={body} readOnly={busy} maxLength={8000} onInput={(e) => setBody(e.currentTarget.value)}
        onKeyDown={(e) => { if (e.key === "Enter" && (e.ctrlKey || e.metaKey) && !e.isComposing) { e.preventDefault(); if (title.trim() && !busy) void submit(); } }} />
    </div>
    <Foot action={old ? t("Save", "저장") : t("Add", "추가")} busy={busy} disabled={!title.trim()} error={error} />
  </Frame>;
}
