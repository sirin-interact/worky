import { useState } from "preact/hooks";

import { docs, saveAll, unsavedKeys } from "../lib/docs.ts";
import { josa, t } from "../lib/i18n.ts";
import { baseName } from "../lib/paths.ts";
import { dialog, hostOf, type Dialog } from "../lib/store.ts";
import { classes } from "../lib/util.ts";
import { messageFor } from "../lib/validation.ts";
import { AddProject } from "./AddProject.tsx";
import { AddDevice, DeviceLink } from "./DeviceDialogs.tsx";
import { Foot, Frame, hostName } from "./Form.tsx";
import { FileMark } from "./Icons.tsx";
import { MobileDialog } from "./MobileDialog.tsx";
import { NewTask } from "./NewTask.tsx";
import { AddEdit } from "./Questions.tsx";
import { SignIn } from "./SignIn.tsx";
import { AddRemote } from "./Sync.tsx";
import { ItemDialog, JoinTeam, Members } from "./TeamDialogs.tsx";

/** What a window asks, and what the answer does. */
function Ask({ title, detail }: { title: string; detail?: string }) {
  return <div class="ask"><h1>{title}</h1>{detail && <p>{detail}</p>}</div>;
}

function Confirm({ data }: { data: Extract<Dialog, { kind: "confirm" }> }) {
  return <Frame title={data.message} header={false} width={340} onSubmit={() => { dialog.value = null; data.resolve(true); }}>
    <Ask title={data.message} detail={data.detail} />
    {/* Enter must not agree to something that cannot be undone. */}
    <Foot action={data.action} danger={data.final} first={data.final ? "cancel" : "action"} />
  </Frame>;
}

function SaveChanges({ data }: { data: Extract<Dialog, { kind: "save-changes" }> }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const changed = data.keys.map((key) => docs.value[key]).filter((doc) => doc?.dirty);
  const only = changed.length === 1 ? changed[0] : undefined;
  const conflict = t("Changed on disk", "디스크에서 변경됨");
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
  const title = only ? t(`Save ${baseName(only.path)}?`, josa(baseName(only.path), "을", "를") + " 저장할까요?") : t("Save your changes?", "변경 내용을 저장할까요?");
  return <Frame title={title} header={false} width={340} busy={busy} onSubmit={() => void submit()}>
    <Ask title={title} detail={only?.conflict ? conflict : ""} />
    {!only && <div class="file-list scroll">{changed.map((doc) => <div key={doc!.key} class="row" title={doc!.path}>
      <FileMark path={doc!.path} /><span class="cut grow">{baseName(doc!.path)}</span>
      <span class={classes("aside cut", doc!.conflict && "warned")}>{doc!.conflict ? conflict : hostOf(doc!.hostId) && hostName(hostOf(doc!.hostId)!)}</span>
    </div>)}</div>}
    <Foot action={changed.length > 1 ? t("Save all", "모두 저장") : t("Save", "저장")} busy={busy} busyText={t("Saving…", "저장 중…")} error={error} first="action">
      {!!changed.length && <button class="btn quiet flush" type="button" disabled={busy} onClick={proceed}>{t("Don't save", "저장 안 함")}</button>}
    </Foot>
  </Frame>;
}

export function DialogLayer() {
  const d = dialog.value;
  if (!d) return null;
  switch (d.kind) {
    case "mobile": return <MobileDialog />;
    case "save-changes": return <SaveChanges data={d} />;
    case "confirm": return <Confirm key={d.message} data={d} />;
    case "run-add": return <AddEdit hostId={d.hostId} runId={d.runId} />;
    case "sign-in": return <SignIn key={d.account.id} data={d} />;
    case "workspace": return <NewTask project={d.project} />;
    case "project": return <AddProject mode={d.mode} />;
    case "host": return <AddDevice hostId={d.hostId} />;
    case "device-link": return <DeviceLink />;
    case "team-join": return <JoinTeam hostId={d.hostId} />;
    case "team-members": return <Members hostId={d.hostId} teamId={d.teamId} />;
    case "team-item": return <ItemDialog key={d.itemId ?? "new"} data={d} />;
    case "remote": return <AddRemote workspace={d.workspace} />;
  }
}
