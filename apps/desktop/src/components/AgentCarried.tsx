// The files that go along with a message, over the input until it is sent.

import { useEffect, useState } from "preact/hooks";

import { takeFile } from "../lib/agentPictures.ts";
import type { Attached } from "../lib/agentView.ts";
import { t } from "../lib/i18n.ts";
import { viewerOf } from "../lib/viewers.ts";
import { FileMark, Icon } from "./Icons.tsx";

/** A small picture of a file, or nothing while there is none or when it cannot be drawn. */
function useThumb(hostId: string, { file, path, name }: Attached): string {
  const [url, setUrl] = useState("");
  const drawn = viewerOf(name)?.id === "image" || !!file?.type.startsWith("image/");
  // One of this computer is shown from there, also while it is on its way.
  const from = file ? undefined : path;
  useEffect(() => {
    if (!drawn) return;
    if (file) {
      const mine = URL.createObjectURL(file);
      setUrl(mine);
      return () => URL.revokeObjectURL(mine);
    }
    if (!from) return;
    let live = true;
    const taken = takeFile(hostId, from, "");
    taken.picture.then((picture) => { if (live) setUrl(picture.url); }, () => {});
    return () => { live = false; taken.leave(); };
  }, [hostId, file, from, drawn]);
  return url;
}

export function Carried({ hostId, file, onOpen, onLeave }: { hostId: string; file: Attached; onOpen: (path: string) => void; onLeave: () => void }) {
  const thumb = useThumb(hostId, file);
  const [broken, setBroken] = useState(false);
  const { name, path, part } = file;
  return <div class="carried" title={name}>
    <button type="button" class="carried-main" aria-label={t(`Open ${name}`, `${name} 열기`)} disabled={!path} onClick={() => onOpen(path!)}>
      {thumb && !broken ? <img src={thumb} alt="" draggable={false} onError={() => setBroken(true)} /> : <span class="carried-mark"><FileMark path={name} size={16} /></span>}
      <span class="cut">{name}</span>
      {!path && <span class="d num" role="status" aria-label={t("Uploading", "올리는 중")}>{Math.floor((part ?? 0) * 100)}%</span>}</button>
    <button type="button" class="ib s" aria-label={t(`Leave out ${name}`, `${name} 빼기`)} title={t("Leave out", "빼기")} onClick={onLeave}><Icon name="x" size={13} /></button></div>;
}
