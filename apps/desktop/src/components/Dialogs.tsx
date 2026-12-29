import { useState } from "preact/hooks";

import { docs, saveAll, unsavedKeys } from "../lib/docs.ts";
import { josa, t } from "../lib/i18n.ts";
import { renameEntry } from "../lib/operations.ts";
import { baseName } from "../lib/paths.ts";
import { addHost, allWorkspaces, clientOf, dialog, hostOf, say, workspaceKey, type Dialog } from "../lib/store.ts";
import { nativeWindow } from "../lib/ui.ts";
import { classes } from "../lib/util.ts";
import { endpoint, messageFor, privateRoute } from "../lib/validation.ts";
import { SignIn } from "./Accounts.tsx";
import { close, Field, Frame, hostName } from "./Form.tsx";
import { FileMark, Icon } from "./Icons.tsx";
import { Decisions } from "./Decisions.tsx";
import { NewTask } from "./NewTask.tsx";
import { ProjectDialog } from "./ProjectDialog.tsx";
import { SyncDialog } from "./SyncDialog.tsx";
import { ItemDialog, JoinTeam, Members } from "./TeamDialogs.tsx";

/** True for an address whose traffic others on the way could read. */
function exposed(address: string): boolean {
  try { return !privateRoute(endpoint(address)); } catch { return false; }
}

function HostDialog({ hostId }: { hostId?: string }) {
  const original = hostId ? hostOf(hostId)?.config : null;
  const [label, setLabel] = useState(original?.label ?? "");
  const [address, setAddress] = useState(original?.url ?? "");
  const [token, setToken] = useState("");
  const [remember, setRemember] = useState(nativeWindow && (original?.remember ?? true));
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [reveal, setReveal] = useState(false);
  const submit = async () => {
    try {
      setBusy(true);
      setError("");
      await addHost(label, address, token.trim() || original?.token || "", remember, hostId);
      close();
      say(t("Device connected", "기기를 연결했습니다"));
    } catch (e) { setError(messageFor(e)); setBusy(false); }
  };
  return <Frame title={original ? t("Edit connection", "연결 정보 수정") : t("Connect a device", "기기 연결")} action={t("Connect", "연결")} busy={busy} busyText={t("Connecting…", "연결 중…")} error={error}
    disabled={!address.trim() || (!token.trim() && !original?.token)} onSubmit={() => void submit()}
    footer={nativeWindow && <label class="check"><input type="checkbox" checked={remember} onChange={(e) => setRemember(e.currentTarget.checked)} />{t("Remember the token", "토큰 기억")}</label>}>
    <Field label={t("Address", "주소")} aside={exposed(address) && <span class="warned">{t("Not encrypted", "암호화되지 않는 연결")}</span>}>
      <input data-first={!original || undefined} type="text" class="box mono" aria-label={t("Address", "주소")} placeholder="100.64.0.2:7433" value={address} readOnly={!!original}
        spellcheck={false} autoComplete="off" onInput={(e) => setAddress(e.currentTarget.value)} />
    </Field>
    <Field label={t("Token", "토큰")}>
      <div class="box"><input data-first={original ? true : undefined} ref={(input) => { if (input) input.type = reveal ? "text" : "password"; }} type="password" aria-label={t("Token", "토큰")} class="mono" autoComplete="new-password" spellcheck={false}
        placeholder={original?.token ? "••••••••" : ""} value={token} onInput={(e) => setToken(e.currentTarget.value)} />
        <button type="button" class="ib s" aria-label={t("Show the token", "토큰 보기")} title={t("Show the token", "토큰 보기")} aria-pressed={reveal} onClick={() => setReveal(!reveal)}><Icon name="eye" size={15} /></button></div>
    </Field>
    <Field label={t("Name (optional)", "이름 (선택)")}><input class="box" aria-label={t("Name", "이름")} placeholder="dev-box" value={label} maxLength={64} onInput={(e) => setLabel(e.currentTarget.value)} /></Field>
  </Frame>;
}

type Naming = Extract<Dialog, { kind: "rename" | "file-rename" | "title" }>;

function RenameDialog({ data }: { data: Naming }) {
  const old = data.kind === "file-rename" ? baseName(data.path) : data.name;
  const task = data.kind === "title" ? allWorkspaces.value.find((w) => w.key === workspaceKey(data.workspace)) : undefined;
  const [value, set] = useState(old);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const submit = async () => {
    const name = value.trim();
    setBusy(true);
    try {
      if (data.kind === "file-rename") {
        const ws = allWorkspaces.peek().find((w) => w.key === workspaceKey(data.workspace));
        if (!ws) throw Error(t("This task isn't there any more.", "작업을 찾을 수 없습니다."));
        await renameEntry(ws, data.path, name);
      } else if (data.kind === "title") {
        const { hostId, projectId, path } = data.workspace;
        await clientOf(hostId).request("worktree.rename", { projectId, path, title: name });
      } else {
        const client = clientOf(data.hostId);
        if (data.projectId) await client.request("project.rename", { projectId: data.projectId, name });
        if (data.accountId) await client.request("account.rename", { accountId: data.accountId, name });
        if (data.sessionId) await client.request("session.rename", { sessionId: data.sessionId, name });
      }
      close();
    } catch (e) { setBusy(false); setError(messageFor(e)); }
  };
  // Without a name of its own a task goes by what its agent is doing.
  const automatic = data.kind === "title";
  return <Frame title={t("Rename", "이름 바꾸기")} action={t("Rename", "바꾸기")} busy={busy} error={error} disabled={(!automatic && !value.trim()) || value.trim() === old} onSubmit={() => void submit()}
    footer={automatic && !!old && <button type="button" class="btn quiet flush" onClick={() => set("")}>{t("Name it automatically", "자동 이름 사용")}</button>}>
    <input data-first class="box" aria-label={t("Name", "이름")} maxLength={200} value={value} placeholder={automatic && task ? task.title === old ? task.branch : task.title : ""} spellcheck={false} onInput={(e) => set(e.currentTarget.value)} />
  </Frame>;
}

function SaveChanges({ data }: { data: Extract<Dialog, { kind: "save-changes" }> }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const changed = data.keys.map((key) => docs.value[key]).filter((doc) => doc?.dirty);
  const proceed = () => {
    if (dialog.peek() !== data) return;
    dialog.value = null;
    data.resolve(true);
  };
  const submit = async () => {
    setBusy(true);
    try {
      const pending = await saveAll(data.keys, false);
      if (pending.length || (data.quit && unsavedKeys().length)) setError(t("Some files couldn't be saved. Look at their tabs.", "저장하지 못한 파일이 있습니다. 해당 탭을 확인하세요."));
      else proceed();
    } catch (err) { setError(messageFor(err)); }
    finally { setBusy(false); }
  };
  return <Frame title={changed.length === 1 ? t(`Save ${baseName(changed[0]!.path)}?`, josa(baseName(changed[0]!.path), "을", "를") + " 저장할까요?") : t("Save your changes?", "변경 내용을 저장할까요?")}
    action={changed.length > 1 ? t("Save all", "모두 저장") : t("Save", "저장")} onSubmit={() => void submit()} busy={busy} busyText={t("Saving…", "저장 중…")} error={error}
    footer={!!changed.length && <button class="btn quiet flush" type="button" onClick={proceed}>{t("Don't save", "저장 안 함")}</button>}>
    <div class="file-list">{changed.map((doc) => <div key={doc!.key} class="row" title={doc!.path}>
      <FileMark path={doc!.path} /><span class="cut grow">{baseName(doc!.path)}</span>
      <span class={classes("aside cut", doc!.conflict && "warned")}>{doc!.conflict ? t("Changed on disk", "디스크에서 변경됨") : hostOf(doc!.hostId) && hostName(hostOf(doc!.hostId)!)}</span>
    </div>)}</div>
  </Frame>;
}

export function DialogLayer() {
  const d = dialog.value;
  if (!d) return null;
  switch (d.kind) {
    case "save-changes": return <SaveChanges data={d} />;
    case "decisions": return <Decisions />;
    case "sign-in": return <SignIn key={d.account.id} data={d} />;
    case "workspace": return <NewTask project={d.project} />;
    case "launch": return <NewTask workspace={d.workspace} />;
    case "project": return <ProjectDialog mode={d.mode} />;
    case "host": return <HostDialog hostId={d.hostId} />;
    case "title":
    case "file-rename":
    case "rename": return <RenameDialog data={d} />;
    case "team-join": return <JoinTeam hostId={d.hostId} />;
    case "team-members": return <Members hostId={d.hostId} teamId={d.teamId} />;
    case "team-item": return <ItemDialog key={d.itemId ?? "new"} data={d} />;
    case "sync": return <SyncDialog workspace={d.workspace} />;
    case "confirm": return <Frame title={d.message} action={d.action} danger onSubmit={() => { dialog.value = null; d.resolve(true); }}>
      {d.detail && <p>{d.detail}</p>}
      {/* Enter must not agree to something that cannot be undone. */}
      <span data-first tabIndex={-1} />
    </Frame>;
  }
}
