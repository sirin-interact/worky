import type { GitRemote } from "@worky/protocol";
import { useEffect, useState } from "preact/hooks";

import { checkDoc, docs } from "../lib/docs.ts";
import { t } from "../lib/i18n.ts";
import { isWithin } from "../lib/paths.ts";
import { clientOf, gitStatus, hostOf, refreshGit, workspaceKey, type WorkspaceRef } from "../lib/store.ts";
import { remoteAddress, remoteNameValid, syncBlock, type SyncAction } from "../lib/sync.ts";
import { messageFor, repositorySource, sourceValid } from "../lib/validation.ts";
import { Field, Frame, Select } from "./Form.tsx";
import { Icon, type IconName } from "./Icons.tsx";

const ACTIONS: { id: SyncAction; icon: IconName; label: () => string; busy: () => string }[] = [
  { id: "fetch", icon: "refresh-cw", label: () => t("Fetch", "가져오기"), busy: () => t("Fetching…", "가져오는 중…") },
  { id: "pull", icon: "arrow-down-to-line", label: () => t("Pull", "풀"), busy: () => t("Pulling…", "풀 하는 중…") },
  { id: "push", icon: "arrow-up-from-line", label: () => t("Push", "푸시"), busy: () => t("Pushing…", "푸시 중…") },
];

function Summary({ remote, action }: { remote: GitRemote; action: SyncAction }) {
  const separate = action === "push" && remote.pushUrl !== remote.fetchUrl;
  const outgoing = action === "push" || (action === "fetch" && !remote.behind && remote.known);
  const commits = separate ? [] : outgoing ? remote.outgoing : remote.incoming;
  const count = outgoing ? remote.ahead : remote.behind;
  return <div class="sync-summary">
    <div class="sync-line"><Icon name="git-branch" size={15} color="var(--mint)" /><b class="cut" title={remote.branch}>{remote.branch || t("Detached HEAD", "분리된 HEAD")}</b>
      <Icon name={action === "push" ? "arrow-right" : "arrow-left"} size={14} color="var(--dim)" /><span class="cut" title={remoteAddress(remote, action)}>{remote.remote}{remote.target && "/" + remote.target}</span><span class="grow" />
      {!separate && remote.known && <span class="num aside">↑ {remote.ahead}&ensp;↓ {remote.behind}</span>}</div>
    <div class="sync-log">
      {commits.map((text) => <div key={text} title={text}><code class="mono">{text.split(" ")[0]!.slice(0, 7)}</code><span class="cut">{text.slice(text.indexOf(" ") + 1)}</span></div>)}
      {!commits.length ? <p>{remote.known ? t("Up to date", "최신 상태입니다") : t("Not on the remote yet", "아직 원격에 없는 브랜치입니다")}</p>
        : remote.known && count > commits.length && <p>{t(`and ${count - commits.length} more`, `외 ${count - commits.length}개`)}</p>}
    </div>
  </div>;
}

export function SyncDialog({ workspace }: { workspace: WorkspaceRef }) {
  const { path, hostId } = workspace;
  const host = hostOf(hostId);
  const [remote, setRemote] = useState<GitRemote>();
  const [selected, select] = useState("");
  const [revision, refresh] = useState(0);
  const [action, choose] = useState<SyncAction>(() => {
    const status = gitStatus.peek()[workspaceKey(workspace)];
    return status && !status.upstream ? "push" : "fetch";
  });
  const [newRemote, setNewRemote] = useState(false);
  const [name, setName] = useState("origin");
  const [source, setSource] = useState("");
  const [busy, setBusy] = useState(false);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  const reset = () => { setNote(""); setError(""); };
  const reread = (next: string) => {
    setLoading(true);
    select(next);
    refresh((n) => n+1);
  };
  useEffect(() => {
    if (!host?.ready) {
      setLoading(false);
      setRemote(undefined);
      return;
    }
    let live = true;
    setLoading(true);
    void clientOf(hostId).request("git.remote", { path, remote: selected || undefined })
      .then((info) => { if (live) setRemote(info); })
      .catch((err) => { if (live) { setError(messageFor(err)); setRemote(undefined); } })
      .finally(() => { if (live) setLoading(false); });
    return () => { live = false; };
  }, [path, hostId, selected, revision, host?.clientId, host?.ready]);

  const inTree = () => Object.values(docs.value).filter((doc) =>
    host && doc.hostId === hostId && isWithin(doc.path, path, host.os));
  const adding = newRemote || !!remote && !remote.remotes.length;
  const input = host ? repositorySource(source, host.os, host.home) : "";
  const blocked = remote && !adding ? syncBlock(remote,action,inTree().some((doc) => doc.dirty)) : "";
  const validName = remoteNameValid(name.trim()) && !remote?.remotes.includes(name.trim());
  const validAddress = !!host && sourceValid(input, host.os);
  const run = async () => {
    if (!remote || busy || loading || !host?.ready || blocked || adding && (!validName || !validAddress)) return;
    setBusy(true);
    reset();
    try {
      const connection = clientOf(hostId);
      if (adding) {
        const next = name.trim();
        await connection.request("git.remoteAdd", { path, remote: next, address: input });
        setName(""); setSource(""); setNewRemote(false); choose("fetch");
        setNote(t(`Added ${next}`, `${next} 원격을 추가했습니다`));
        reread(next);
      } else {
        const result = await connection.request("git.sync", {
          path, remote: remote.remote, action, address: remoteAddress(remote,action),
          branch: remote.branch, target: remote.target, head: remote.head,
        });
        setNote(action === "fetch" ? t("Fetched", "가져왔습니다") :
          action === "pull" ? result.changed ? t("Pulled", "풀했습니다") : t("Already up to date", "이미 최신 상태입니다") :
          result.trackingFailed ? t("Pushed, but the upstream branch couldn't be set", "푸시했지만 업스트림 브랜치를 설정하지 못했습니다") : t("Pushed", "푸시했습니다"));
        if (action === "pull") {
          for (const doc of inTree()) void checkDoc(doc.key);
        }
      }
    } catch (err) {
      setError(messageFor(err));
    } finally {
      if (!adding) {
        reread(remote.remote);
        void refreshGit(workspace);
      }
      setBusy(false);
    }
  };
  const disconnected = !host?.ready;
  const current = ACTIONS.find((a) => a.id === action)!;
  return <Frame title={t("Sync", "동기화")} size="sync"
    action={remote ? adding ? t("Add remote", "원격 추가") : current.label() : undefined}
    disabled={loading || disconnected || !!blocked || adding && (!validName || !validAddress)}
    onSubmit={() => void run()} busy={busy} busyText={adding ? t("Adding…", "추가하는 중…") : current.busy()}
    error={disconnected ? t("The device is disconnected.", "기기와의 연결이 끊겼습니다.") : error}
    footer={remote?.remotes.length ? <button type="button" class="btn quiet flush" disabled={loading} onClick={() => { reset(); setName(""); setNewRemote(!adding); }}>
      <Icon name={adding ? "arrow-left" : "plus"} size={15} />{adding ? t("Back", "돌아가기") : t("Add remote", "원격 추가")}</button> : undefined}>
    {!remote && !disconnected && !loading && <button type="button" class="btn s" onClick={() => { reset(); reread(""); }}><Icon name="rotate-cw" size={14} />{t("Try again", "다시 시도")}</button>}
    {!remote && loading && <p>{t("Reading the remote…", "원격 정보를 읽는 중…")}</p>}
    {remote && (adding ? <>
      <Field label={t("Name", "이름")}><input data-first aria-label={t("Name", "이름")} class="box mono" value={name} placeholder="origin" spellcheck={false} onInput={(e) => setName(e.currentTarget.value)} /></Field>
      <Field label={t("Address", "주소")} aside={!!source && !validAddress && <span class="warned">{t("Not an address Git can use", "사용할 수 없는 주소")}</span>}>
        <input aria-label={t("Address", "주소")} class="box mono" value={source} autoComplete="off" placeholder="https://github.com/team/project.git" spellcheck={false} onInput={(e) => setSource(e.currentTarget.value)} /></Field>
    </> : <>
      <div class="sync-top"><div class="pick" role="tablist">{ACTIONS.map((a) => <button type="button" role="tab" key={a.id} aria-pressed={a.id === action} aria-selected={a.id === action} onClick={() => { reset(); choose(a.id); }}><Icon name={a.icon} size={15} />{a.label()}</button>)}</div>
        {remote.remotes.length > 1 && <Select label={t("Remote", "원격")} value={remote.remote} disabled={loading} items={remote.remotes.map((item) => ({ label: item, checked: item === remote.remote, onPick: () => { reset(); choose("fetch"); reread(item); } }))} />}</div>
      <Summary remote={remote} action={action} />
      <p class="sync-note" role="status">{blocked ? <span class="warned">{blocked}</span> : note && <><Icon name="check" size={15} color="var(--mint)" />{note}</>}</p>
    </>)}
  </Frame>;
}
