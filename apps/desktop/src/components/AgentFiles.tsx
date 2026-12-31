// Pictures and files in a conversation. A click opens one in a tab, like any
// other file of the task.

import type { AgentPicture, FsStatResult } from "@worky/protocol";
import { createContext, type ComponentChildren } from "preact";
import { useContext, useEffect, useMemo, useState } from "preact/hooks";

import { showsAs, type Ground, type Place } from "../lib/agentFiles.ts";
import { lookAt, MOST_PICTURE, takeFile, takePicture, type Picture, type Taken } from "../lib/agentPictures.ts";
import { t } from "../lib/i18n.ts";
import { baseName } from "../lib/paths.ts";
import { hostOf } from "../lib/store.ts";
import { classes } from "../lib/util.ts";
import { bytesText } from "../lib/viewers.ts";
import { FileMark, Icon } from "./Icons.tsx";

/** What the files of one conversation have in common. */
export interface Files {
  hostId: string;
  sessionId: string;
  /** The one that the session is in now. */
  conversation: string;
  ground: Ground;
  open: (place: Place) => void;
  /** Shows a file where the system shows files. Only for a device that is this computer. */
  show?: (path: string) => void;
}
export const FilesContext = createContext<Files | null>(null);

function Shown({ take, label, large }: { take: () => Taken; label: string; large?: boolean }) {
  const { hostId, open } = useContext(FilesContext)!;
  const [picture, setPicture] = useState<Picture | null>();
  // Without a connection there is none. It is asked for again with the next one.
  const connection = hostOf(hostId)?.clientId;
  const [tries, setTries] = useState(0);
  useEffect(() => { if (picture === null) setTries((n) => n + 1); }, [connection]);
  useEffect(() => {
    let live = true;
    const taken = take();
    setPicture(undefined);
    taken.picture.then((got) => { if (live) setPicture(got); }, () => { if (live) setPicture(null); });
    return () => { live = false; taken.leave(); };
  }, [take, tries]);
  if (picture === null) return <span class="shot-gone"><Icon name="image" size={14} />{label}</span>;
  return <button type="button" class={classes("shot", large && "large")} aria-label={t(`Open ${label}`, `${label} 열기`)} title={label} disabled={!picture} onClick={() => open({ path: picture!.path })}>
    {picture && <img src={picture.url} alt="" draggable={false} onError={() => setPicture(null)} />}</button>;
}

function OfConversation({ picture, label }: { picture: AgentPicture; label: string }) {
  const { hostId, sessionId, conversation } = useContext(FilesContext)!;
  return <Shown label={label} take={useMemo(() => () => takePicture(hostId, sessionId, conversation, picture), [hostId, sessionId, conversation, picture.ref])} />;
}

/** The pictures of a step. */
export function Pictures({ list }: { list: readonly AgentPicture[] | undefined }) {
  if (!list?.length || !useContext(FilesContext)) return null;
  return <div class="shots">{list.map((picture, i) => <OfConversation key={picture.ref} picture={picture} label={t("Picture", "사진") + (list.length > 1 ? ` ${i + 1}` : "")} />)}</div>;
}

/** What is at a path, once that is known. */
function useLook(path: string | undefined): FsStatResult | null | undefined {
  const files = useContext(FilesContext);
  const look = files && path ? lookAt(files.hostId, path) : undefined;
  const [, redraw] = useState(0);
  useEffect(() => {
    let live = true;
    void look?.stat.then(() => { if (live) redraw((n) => n + 1); });
    return () => { live = false; };
  }, [look]);
  return look?.now;
}

/** A word that leads to a file, if that is there. */
export function FileWord({ place, children }: { place: Place; children: ComponentChildren }) {
  const files = useContext(FilesContext);
  if (useLook(place.path)?.type !== "file") return <>{children}</>;
  return <button type="button" class="cli-file" title={place.path} onClick={() => files!.open(place)}>{children}</button>;
}

/** A picture in a text of the agent's. */
export function FilePicture({ place, label }: { place: Place; label: string }) {
  const files = useContext(FilesContext);
  const look = useLook(place.path);
  const take = useMemo(() => () => takeFile(files!.hostId, place.path, look?.version ?? ""), [files?.hostId, place.path, look?.version]);
  if (!files || look?.type !== "file" || look.size > MOST_PICTURE) return <FileWord place={place}>{label}</FileWord>;
  return <Shown large label={label} take={take} />;
}

export function FileChip({ path, name = baseName(path), size }: { path: string; name?: string; size?: number }) {
  const files = useContext(FilesContext);
  return <span class="chip-file"><button type="button" title={path} onClick={() => files!.open({ path })}><FileMark path={name} /><span class="cut">{name}</span>{size !== undefined && <small>{bytesText(size)}</small>}</button>
    {files?.show && <button type="button" class="ib s" aria-label={t(`Show ${name} in its folder`, `${name} 폴더에서 보기`)} title={t("Show in its folder", "폴더에서 보기")} onClick={() => files.show!(path)}><Icon name="folder-open" size={14} /></button>}</span>;
}

function One({ place }: { place: Place }) {
  const look = useLook(place.path);
  if (look?.type !== "file") return null;
  return showsAs(place.path) === "picture" ? <FilePicture place={place} label={baseName(place.path)} /> : <FileChip path={place.path} size={look.size} />;
}

/** The files that a text tells of, as far as there is more to them than text. */
export function Told({ places }: { places: readonly Place[] }) {
  if (!places.length || !useContext(FilesContext)) return null;
  return <div class="shots told">{places.map((place) => <One key={place.path} place={place} />)}</div>;
}
