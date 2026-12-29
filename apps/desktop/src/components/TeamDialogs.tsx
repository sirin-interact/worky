// The dialogs about a team: joining one, who is in it, and an item's text.

import { useEffect, useState } from "preact/hooks";

import { t } from "../lib/i18n.ts";
import { ask, clientOf, dialog, now, report, say, type Dialog } from "../lib/store.ts";
import { newId, send } from "../lib/teamActions.ts";
import { lists, showTeam, teamKey, teamOf, type TeamRef } from "../lib/teams.ts";
import { ago } from "../lib/util.ts";
import { messageFor } from "../lib/validation.ts";
import { close, Field, Frame } from "./Form.tsx";
import { Icon } from "./Icons.tsx";

export function JoinTeam({ hostId }: { hostId: string }) {
  const [link, setLink] = useState("");
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const submit = async () => {
    setBusy(true);
    setError("");
    const params = { link, ...(name.trim() ? { as: name.trim() } : {}) };
    const join = (force: boolean) => clientOf(hostId).request("team.join", { ...params, ...(force ? { force } : {}) });
    try {
      const { team } = await join(false).catch(async (e) => {
        if (e.code !== "in_use") throw e;
        const sure = await ask(t("Give up the list on this computer?", "이 PC의 목록 대신 링크의 목록을 쓸까요?"), t("Use the other one", "링크의 목록 쓰기"));
        if (!sure) throw Error("");
        return join(true);
      });
      close();
      showTeam({ hostId, teamId: team.id });
    } catch (e) { setError(messageFor(e)); setBusy(false); }
  };
  return <Frame title={t("Join a team", "팀 참여")} action={t("Join", "참여")} busy={busy} busyText={t("Connecting…", "연결 중…")} error={error} disabled={!link.trim()} onSubmit={() => void submit()}>
    <Field label={t("Invitation link", "초대 링크")}><input data-first class="box mono" aria-label={t("Invitation link", "초대 링크")} placeholder="worky://team/…" value={link} spellcheck={false} autoComplete="off" onInput={(e) => setLink(e.currentTarget.value)} /></Field>
    <Field label={t("Your name (optional)", "내 이름 (선택)")}><input class="box" aria-label={t("Your name", "내 이름")} value={name} maxLength={60} onInput={(e) => setName(e.currentTarget.value)} /></Field>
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
  return <Frame title={t("Members", "구성원")} error={error}
    footer={host && <button type="button" class="btn quiet flush" onClick={() => void load(true)}>{t("New link", "새 링크로 바꾸기")}</button>}>
    {host && <Field label={t("Invitation link", "초대 링크")} aside={!!days && <span class="aside">{t(`${days} days left`, `${days}일 남음`)}</span>}>
      <div class="box"><input data-first class="mono" aria-label={t("Invitation link", "초대 링크")} readOnly value={invite?.link ?? ""} onFocus={(e) => e.currentTarget.select()} />
        <button type="button" class="ib s" disabled={!invite} aria-label={t("Copy the link", "링크 복사")} title={t("Copy the link", "링크 복사")} onClick={copy}><Icon name="copy" size={15} /></button></div>
    </Field>}
    <div class="file-list members">{members.map((m) => {
      const here = team.online.includes(m.id);
      return <div key={m.id} class="row">
        <span class="dot" style={{ background: here ? "var(--done)" : "var(--dim)" }} /><span class="cut grow">{m.name}{m.id === team.me && <span class="where">{t("Me", "나")}</span>}{m.host && <span class="where">{t("Host", "팀장")}</span>}</span>
        <span class="aside">{here ? t("Online", "접속 중") : ago(m.host && team.hostSeenAt || m.seenAt, now.value)}</span>
        {host && m.id !== team.me && <button type="button" class="ib s" aria-label={t(`Remove ${m.name}`, `${m.name} 내보내기`)} title={t("Remove", "내보내기")} onClick={() => void remove(m.id, m.name)}><Icon name="x" size={14} /></button>}
      </div>;
    })}</div>
  </Frame>;
}

export function ItemDialog({ data }: { data: Extract<Dialog, { kind: "team-item" }> }) {
  // The text it was opened with: what others change meanwhile is not lost.
  const [old] = useState(() => data.itemId ? lists.peek()[teamKey(data)]?.items[data.itemId] : undefined);
  const [title, setTitle] = useState(old?.title ?? "");
  const [body, setBody] = useState(old?.body ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [id] = useState(newId);
  const submit = async () => {
    setBusy(true);
    try {
      await send(data, old ? { kind: "edit", itemId: old.id, title, body, expect: old.textRev } : { kind: "add", title, body }, old ? undefined : id);
      close();
    } catch (e) { setError(messageFor(e)); setBusy(false); }
  };
  return <Frame title={old ? t("Edit", "할 일 수정") : t("Add something to do", "할 일 추가")} action={old ? t("Save", "저장") : t("Add", "추가")} busy={busy} error={error} size="task"
    disabled={!title.trim()} onSubmit={() => void submit()}>
    <Field label={t("Title", "제목")}><input data-first class="box" aria-label={t("Title", "제목")} value={title} maxLength={200} onInput={(e) => setTitle(e.currentTarget.value)} /></Field>
    <Field label={t("Details", "내용")}><textarea class="box" aria-label={t("Details", "내용")} rows={8} value={body} maxLength={8000} onInput={(e) => setBody(e.currentTarget.value)} /></Field>
  </Frame>;
}
