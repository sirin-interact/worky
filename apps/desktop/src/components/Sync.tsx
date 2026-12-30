// What a branch and its remote have that the other one lacks, in a list under
// the button of the changes. It has one main button, for what there is to do.

import type { GitRemote } from "@worky/protocol";
import { useEffect, useRef, useState } from "preact/hooks";

import { checkDoc, docs } from "../lib/docs.ts";
import { t } from "../lib/i18n.ts";
import { isWithin } from "../lib/paths.ts";
import { clientOf, dialog, hostOf, refreshGit, report, say, type Workspace, type WorkspaceRef } from "../lib/store.ts";
import { remoteAddress, remoteNameValid, syncBlock, syncStep, type SyncAction } from "../lib/sync.ts";
import { messageFor, repositorySource, sourceValid } from "../lib/validation.ts";
import { Chip, close, Field, Foot, Frame } from "./Form.tsx";
import { Icon, StateMark } from "./Icons.tsx";
import { openMenu } from "./Menu.tsx";
import { closePopover, openPopover } from "./Popover.tsx";

/** Opens the list under the line with the branch, from a button in that line. */
export function openSync(ws: Workspace, trigger: HTMLElement, merge: () => void, remote = ""): void {
  openPopover(trigger, t("Sync", "동기화"), () => <Sync ws={ws} first={remote} merge={merge} />,
    { at: trigger.closest<HTMLElement>(".branch-line") ?? trigger, fill: true, gap: 0, kind: "commits" });
}

function Commits({ list, count, outgoing }: { list: string[]; count: number; outgoing: boolean }) {
  return <>
    {list.map((text) => <div key={text} title={text}><Icon name={outgoing ? "arrow-up-from-line" : "arrow-down-to-line"} size={13} color={outgoing ? "var(--mint)" : "var(--sky)"} />
      <code class="mono">{text.split(" ")[0]!.slice(0, 7)}</code><span class="cut">{text.slice(text.indexOf(" ") + 1)}</span></div>)}
    {count > list.length && !!list.length && <div class="more"><span>{t(`and ${count - list.length} more`, `외 ${count - list.length}개`)}</span></div>}
  </>;
}

function Sync({ ws, first, merge }: { ws: Workspace; first: string; merge: () => void }) {
  const { path, hostId } = ws;
  const host = hostOf(hostId);
  const [remote, setRemote] = useState<GitRemote>();
  const [selected, select] = useState(first);
  const [turn, again] = useState(0);
  const [busy, setBusy] = useState<SyncAction>();
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [fetched, setFetched] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!host?.ready) { setLoading(false); setRemote(undefined); return; }
    let live = true;
    setLoading(true);
    void clientOf(hostId).request("git.remote", { path, remote: selected || undefined })
      .then((info) => { if (live) setRemote(info); })
      .catch((err) => { if (live) { setError(messageFor(err)); setRemote(undefined); } })
      .finally(() => { if (live) setLoading(false); });
    return () => { live = false; };
  }, [path, hostId, selected, turn, host?.clientId, host?.ready]);
  // Once there is something to do, Enter does it.
  useEffect(() => { if (remote && !loading && document.activeElement?.classList.contains("popover")) button.current?.focus(); }, [remote, loading]);

  const inTree = () => Object.values(docs.value).filter((doc) => host && doc.hostId === hostId && isWithin(doc.path, path, host.os));
  const run = async (action: SyncAction) => {
    if (!remote || busy || loading || !host?.ready) return;
    setBusy(action);
    setError("");
    try {
      const result = await clientOf(hostId).request("git.sync", {
        path, remote: remote.remote, action, address: remoteAddress(remote, action),
        branch: remote.branch, target: remote.target, head: remote.head,
      });
      if (action === "pull") for (const doc of inTree()) void checkDoc(doc.key);
      void refreshGit(ws);
      if (action === "fetch") { setFetched(true); again((n) => n + 1); }
      else {
        closePopover();
        say(action === "pull" ? result.changed ? t("Pulled", "풀했습니다") : t("Already up to date", "이미 최신 상태입니다")
          : result.trackingFailed ? t("Pushed, but the upstream branch couldn't be set", "푸시했지만 업스트림 브랜치를 설정하지 못했습니다") : t("Pushed", "푸시했습니다"));
      }
    } catch (err) {
      setError(messageFor(err));
      void refreshGit(ws);
      again((n) => n + 1);
    } finally { setBusy(undefined); }
  };
  const add = () => { closePopover(); dialog.value = { kind: "remote", workspace: ws }; };

  if (!host?.ready) return <p class="told" role="alert">{t("The device is disconnected.", "기기와의 연결이 끊겼습니다.")}</p>;
  if (!remote) return loading ? <p class="told">{t("Reading the remote…", "원격 정보를 읽는 중…")}</p>
    : <><p class="told" role="alert">{error}</p><button type="button" class="btn line" onClick={() => { setError(""); again(turn + 1); }}>{t("Try again", "다시 시도")}</button></>;
  if (!remote.remotes.length) return <><p class="told">{t("There is no remote yet", "아직 원격이 없습니다")}</p>
    <button type="button" class="btn main" ref={button} onClick={add}>{t("Add a remote…", "원격 추가…")}</button></>;

  const step = syncStep(remote);
  const separate = remote.pushUrl !== remote.fetchUrl;
  const count = step === "pull" ? remote.behind : remote.ahead;
  const reason = step === "merge" ? t("Both sides have commits of their own.", "양쪽에 서로 다른 커밋이 있습니다.")
    // Nothing can be sent or taken without a branch and a commit, which is worth saying.
    : syncBlock(remote, step === "fetch" && (!remote.branch || !remote.head) ? "push" : step, inTree().some((doc) => doc.dirty));
  const blocked = step === "merge" ? false : !!syncBlock(remote, step, inTree().some((doc) => doc.dirty));
  const still = !reason && !error && (step === "fetch" ? remote.known ? t("Up to date", "최신 상태입니다") : fetched ? t("Fetched", "가져왔습니다") : "" : "");
  const label = {
    merge: () => t("Merge in a terminal", "터미널에서 병합"),
    pull: () => t(`Pull ${count === 1 ? "1 commit" : count + " commits"}`, `커밋 ${count}개 풀 받기`),
    push: () => count && !separate ? t(`Push ${count === 1 ? "1 commit" : count + " commits"}`, `커밋 ${count}개 푸시`) : t("Push branch", "브랜치 푸시"),
    fetch: () => t("Fetch", "원격에서 가져오기"),
  }[step]();
  const doing = busy && { fetch: t("Fetching…", "가져오는 중…"), pull: t("Pulling…", "풀 받는 중…"), push: t("Pushing…", "푸시 중…") }[busy];
  return <>
    <div class="to">
      <Chip label={t("Remote", "원격")} text={remote.remote + (remote.target && "/" + remote.target)} disabled={!!busy} onClick={(e) => openMenu(e.currentTarget, [
        ...remote.remotes.map((item) => ({ label: item, checked: item === remote.remote, onPick: () => { setError(""); setFetched(false); select(item); } })),
        null, { label: t("Add a remote…", "원격 추가…"), icon: <Icon name="plus" size={15} />, onPick: add },
      ])} />
      <span class="grow" />
      <button type="button" class="ib s" disabled={!!busy || loading || !remote.fetchUrl} aria-label={t("Fetch", "가져오기")} title={t("Fetch from the remote", "원격에서 가져오기")} onClick={() => void run("fetch")}>
        {busy === "fetch" ? <StateMark status="run" size={14} /> : <Icon name="cloud-download" size={14} />}</button>
    </div>
    {!separate && !!(remote.outgoing.length + remote.incoming.length) && <div class="log">
      <Commits outgoing list={remote.outgoing} count={remote.ahead} /><Commits outgoing={false} list={remote.incoming} count={remote.behind} /></div>}
    {error ? <p class="told wrong" role="alert">{error}</p> : (reason || still) && <p class="told" role="status">{reason || still}</p>}
    <button type="button" ref={button} class={step === "merge" || step === "fetch" ? "btn line" : "btn main"} disabled={!!busy || loading || blocked}
      onClick={() => { if (step === "merge") { closePopover(); merge(); } else void run(step); }}>{doing || label}</button>
  </>;
}

export function AddRemote({ workspace }: { workspace: WorkspaceRef }) {
  const { path, hostId } = workspace;
  const host = hostOf(hostId);
  const [remotes, setRemotes] = useState<string[]>();
  const [name, setName] = useState("");
  const [source, setSource] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => {
    clientOf(hostId).request("git.remote", { path }).then((info) => {
      setRemotes(info.remotes);
      setName((typed) => typed || (info.remotes.includes("origin") ? "upstream" : "origin"));
    }, (e) => setError(messageFor(e)));
  }, []);
  const next = name.trim();
  const input = host ? repositorySource(source, host.os, host.home) : "";
  const taken = !!remotes?.includes(next);
  const nameOk = remoteNameValid(next) && !taken;
  const sourceOk = !!host && sourceValid(input, host.os);
  const submit = async () => {
    if (!nameOk || !sourceOk || busy) return;
    setBusy(true);
    setError("");
    try {
      await clientOf(hostId).request("git.remoteAdd", { path, remote: next, address: input });
      close();
      say(t(`Added ${next}`, `${next} 원격을 추가했습니다`));
      void refreshGit(workspace).catch(report);
      reopen.current?.(next);
    } catch (e) { setError(messageFor(e)); setBusy(false); }
  };
  return <Frame title={t("Add a remote", "원격 추가")} width={400} busy={busy} onSubmit={() => void submit()}>
    <div class="fields">
      <Field label={t("Name", "이름")} wrong={taken ? t("There is one with this name", "이미 있는 이름입니다") : next && !remoteNameValid(next) ? t("Git doesn't allow this name", "Git에서 쓸 수 없는 이름입니다") : ""}>
        <input aria-label={t("Name", "이름")} class="box mono" value={name} readOnly={busy} placeholder="origin" autoComplete="off" spellcheck={false} onInput={(e) => setName(e.currentTarget.value)} /></Field>
      <Field label={t("Address", "주소")} wrong={error || (source.trim() && !sourceOk ? t("Not an address Git can use", "사용할 수 없는 주소입니다") : "")}>
        <input data-first aria-label={t("Address", "주소")} class="box mono" value={source} readOnly={busy} autoComplete="off" placeholder="https://github.com/team/project.git" spellcheck={false} onInput={(e) => { setSource(e.currentTarget.value); setError(""); }} /></Field>
    </div>
    <Foot action={t("Add", "추가")} busy={busy} busyText={t("Adding…", "추가하는 중…")} disabled={!nameOk || !sourceOk} />
  </Frame>;
}

/** Set by the changes on screen: shows the list again, with the remote that was added. */
export const reopen: { current?: (remote: string) => void } = {};
