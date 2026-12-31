// The task's files: a tree of folders, and a search by name.

import { signal } from "@preact/signals";
import type { FsEntry, GitFile } from "@worky/protocol";
import { useEffect, useRef, useState } from "preact/hooks";

import { changedFiles, inConflict, isNew } from "../lib/changes.ts";
import { startDrag } from "../lib/drag.ts";
import { t } from "../lib/i18n.ts";
import { deleteEntry, renameEntry } from "../lib/operations.ts";
import { baseName, dirName, isWithin, join, relative } from "../lib/paths.ts";
import { prefs, setPref } from "../lib/preferences.ts";
import { clientOf, frontTab, openFile, refreshGit, report, watch, type Workspace } from "../lib/store.ts";
import { focusField } from "../lib/ui.ts";
import { classes, load, save } from "../lib/util.ts";
import { messageFor, nameError } from "../lib/validation.ts";
import { FileMark, Icon, type IconName } from "./Icons.tsx";
import { openMenu } from "./Menu.tsx";
import { named, NameField, renaming } from "./Rename.tsx";

/** What each open folder holds, by workspace key and path inside it. */
const listingNotes = signal<Record<string, string>>({});
const listings = signal<Record<string, FsEntry[]>>({});
/** The folders that are open, by workspace key. "" is the root. */
const expanded = signal<Record<string, Record<string, boolean>>>(load("expanded", {}));
expanded.subscribe((v) => save("expanded", v));

const listingKey = (ws: Workspace, dir: string) => ws.key + "\n" + dir;

async function list(ws: Workspace, dir: string): Promise<void> {
  try {
    const result = await clientOf(ws.hostId).request("fs.list", { path: join(ws.path, dir, ws.host.os) });
    // The daemon sorts by name. A tree reads better with the folders first.
    const entries = [...result.entries].sort(
      (a, b) =>
        Number(b.type === "dir") - Number(a.type === "dir") ||
        a.name.toLowerCase().localeCompare(b.name.toLowerCase()) ||
        a.name.localeCompare(b.name),
    );
    listings.value = { ...listings.value, [listingKey(ws, dir)]: entries };
    listingNotes.value = { ...listingNotes.value, [listingKey(ws, dir)]: result.truncated ? t("There are more than can be shown.", "파일이 너무 많아 일부만 표시합니다.") : "" };
  } catch (error) {
    listingNotes.value = { ...listingNotes.value, [listingKey(ws, dir)]: messageFor(error) };
    const { [listingKey(ws, dir)]: _old, ...remaining } = listings.peek();
    listings.value = remaining;
    // A folder that was deleted simply closes.
    const open = { ...(expanded.value[ws.key] ?? {}) };
    if (dir !== "" && open[dir]) {
      if ((error as { code?: string }).code !== "not_found") report(error);
      delete open[dir];
      expanded.value = { ...expanded.value, [ws.key]: open };
    }
  }
}

function refreshTree(ws: Workspace): void {
  void list(ws, "");
  for (const dir of Object.keys(expanded.value[ws.key] ?? {})) void list(ws, dir);
}

/** Says that a file has changed since the last commit. */
function Dot({ file }: { file?: GitFile }) {
  if (!file) return null;
  const [color, tip] = inConflict(file) ? ["del", t("Conflict", "충돌")] : isNew(file) ? ["plus", t("New", "추가됨")] : ["apricot", t("Changed", "수정됨")];
  return <span class="dot" role="img" aria-label={tip} title={tip} style={{ background: `var(--${color})` }} />;
}

const small = (name: IconName) => <Icon name={name} size={15} />;

export function Files({ ws }: { ws: Workspace }) {
  const [draft, setDraft] = useState<{ folder: boolean; dir: string } | null>(null);
  const [creating, setCreating] = useState(false);
  const [needle, setNeedle] = useState("");
  const [found, setFound] = useState<string[] | null>(null);
  const [searchNote, setSearchNote] = useState("");
  const [attempt, retry] = useState(0);
  const files = changedFiles(ws);
  const listBox = useRef<HTMLDivElement>(null);
  const open = expanded.value[ws.key] ?? {};
  const front = frontTab.value;
  const active = front?.kind === "file" && isWithin(front.path!, ws.path, ws.host.os)
    ? relative(front.path!, ws.path, ws.host.os)
    : "";

  // Every folder that is shown is watched, so the tree follows what agents
  // and the user's own tools do to it.
  const shown = ["", ...Object.keys(open)].sort().join("\n");
  useEffect(() => {
    const stops = shown.split("\n").map((dir) => {
      void list(ws, dir);
      return watch(ws.hostId, join(ws.path, dir, ws.host.os), (names) => {
        void list(ws, dir);
        // What changed on disk has likely changed what git says, too. When
        // nothing is known to have changed, an answer on its way will do.
        void refreshGit(ws, names === null);
      });
    });
    return () => stops.forEach((stop) => stop());
  }, [ws.key, shown]);

  // Finding by name asks the daemon, which knows every file, not only the
  // folders that happen to be open here.
  useEffect(() => {
    const query = needle.trim();
    setSearchNote("");
    setFound(null);
    if (!query) return;
    let canceled = false;
    const timer = setTimeout(() => {
      clientOf(ws.hostId).request("fs.search", { root: ws.path, query, kind: "name" })
        .then((result) => {
          if (canceled) return;
          setSearchNote(result.truncated ? t("There are more than can be shown.", "파일이 너무 많아 일부만 표시합니다.") : "");
          setFound(result.files ?? []);
        })
        .catch((error) => {
          if (canceled) return;
          setSearchNote(messageFor(error));
          setFound([]);
        });
    }, 150);
    return () => { canceled = true; clearTimeout(timer); };
  }, [needle, ws.key, attempt]);

  const toggle = (dir: string) => {
    const next = { ...open };
    if (next[dir]) delete next[dir];
    else next[dir] = true;
    expanded.value = { ...expanded.value, [ws.key]: next };
  };

  const pick = (path: string) => openFile(ws, join(ws.path, path, ws.host.os));
  const drag = (event: DragEvent, path: string) => startDrag(event, { key: ws.key, path: join(ws.path, path, ws.host.os) });

  const begin = (folder: boolean, dir = "") => {
    // The field stands in the folder.
    if (dir && !open[dir]) toggle(dir);
    setDraft({ folder, dir });
    setNeedle("");
    focusField("entry-name");
  };
  const create = async (name: string) => {
    if (!draft || !name || creating) return;
    const problem = nameError(name, ws.host.os);
    if (problem) return report(problem);
    const dir = draft.dir;
    const path = join(ws.path, dir ? dir + "/" + name : name, ws.host.os);
    const client = clientOf(ws.hostId);
    setCreating(true);
    try {
      if (draft.folder) await client.request("fs.mkdir", { path });
      else await client.request("fs.write", { path, data: "", exclusive: true });
      setDraft(null);
      if (dir && !open[dir]) toggle(dir);
      void list(ws, dir);
      if (!draft.folder) openFile(ws, path);
    } catch (error) { report(error); }
    finally { setCreating(false); }
  };

  const fileId = (relativePath: string) => "file:" + ws.key + "\n" + relativePath;
  const context = (event: MouseEvent, relativePath: string, folder: boolean) => {
    const path = join(ws.path, relativePath, ws.host.os);
    openMenu(event, [
      ...(folder ? [
        { label: t("New file", "새 파일"), icon: small("file-plus"), onPick: () => begin(false, relativePath) },
        { label: t("New folder", "새 폴더"), icon: small("folder-plus"), onPick: () => begin(true, relativePath) },
      ] : [{ label: t("Open", "열기"), icon: small("file"), onPick: () => pick(relativePath) }]),
      { label: t("Rename", "이름 바꾸기"), icon: small("pencil"), onPick: () => (renaming.value = fileId(relativePath)) },
      { label: t("Copy path", "경로 복사"), icon: small("copy"), onPick: () => navigator.clipboard.writeText(path).catch(report) },
      { label: t("Copy relative path", "상대 경로 복사"), onPick: () => navigator.clipboard.writeText(relativePath).catch(report) },
      null,
      { label: t("Delete", "삭제"), icon: small("trash-2"), danger: true, onPick: () => void deleteEntry(ws, path, folder) },
    ]);
  };
  const more = (event: MouseEvent) => openMenu(event.currentTarget as Element, [
    { label: t("New file", "새 파일"), icon: small("file-plus"), onPick: () => begin(false) },
    { label: t("New folder", "새 폴더"), icon: small("folder-plus"), onPick: () => begin(true) },
    null,
    { label: t("Hidden files", "숨김 파일 표시"), checked: prefs.value.hidden, onPick: () => setPref("hidden", !prefs.value.hidden) },
    { label: t("Collapse all folders", "모든 폴더 접기"), icon: small("chevrons-down-up"), onPick: () => (expanded.value = { ...expanded.value, [ws.key]: {} }) },
    { label: t("Refresh", "새로 고침"), icon: small("refresh-cw"), onPick: () => refreshTree(ws) },
  ]);
  const editing = (path: string) => renaming.value === fileId(path) && <NameField id={fileId(path)} value={baseName(path)} stem
    save={async (name) => {
      await renameEntry(ws, join(ws.path, path, ws.host.os), name);
      if (needle.trim()) retry(attempt + 1);
      await list(ws, dirName(path));
    }} />;
  const newRow = (dir: string, depth: number) => draft && draft.dir === dir && (
    <label key=":new" class="node" style={{ paddingLeft: 8 + depth * 16 + 20 + "px" }}>
      <Icon name={draft.folder ? "folder" : "file"} size={15} color="var(--muted)" />
      <input id="entry-name" disabled={creating} spellcheck={false} aria-label={draft.folder ? t("Folder name", "폴더 이름") : t("File name", "파일 이름")} placeholder={draft.folder ? t("Folder name", "폴더 이름") : t("File name", "파일 이름")}
        onBlur={(e) => { if (!e.currentTarget.value.trim()) setDraft(null); }}
        onKeyDown={(e) => {
          if (e.isComposing) return;
          if (e.key === "Escape") setDraft(null);
          if (e.key === "Enter") void create(e.currentTarget.value.trim());
        }} />
    </label>
  );
  const changedDirs = new Set<string>();
  for (const file of files.keys()) {
    for (let i = file.indexOf("/"); i !== -1; i = file.indexOf("/", i + 1)) changedDirs.add(file.slice(0, i));
  }
  const rows: preact.JSX.Element[] = [];
  const walk = (dir: string, depth: number) => {
    const fresh = newRow(dir, depth);
    if (fresh) rows.push(fresh);
    for (const entry of listings.value[listingKey(ws, dir)] ?? []) {
      if (entry.name === ".git" || (!prefs.value.hidden && entry.name.startsWith("."))) continue;
      const path = dir === "" ? entry.name : dir + "/" + entry.name;
      const folder = entry.type === "dir";
      const isOpen = folder && !!open[path];
      const slot = <span class="turn-slot">{folder && <Icon name={isOpen ? "chevron-down" : "chevron-right"} size={13} color="var(--dim)" />}</span>;
      const mark = folder ? <Icon name={isOpen ? "folder-open" : "folder"} size={15} color="var(--muted)" /> : <FileMark path={path} />;
      const field = editing(path);
      rows.push(field ? <div key={path} class={classes("node", path === active && "on")} style={{ paddingLeft: 8 + depth * 16 + "px" }}>{slot}{mark}{field}</div> :
        <button key={path} {...named(fileId(path))} type="button" role="treeitem" aria-level={depth + 1} aria-expanded={folder ? isOpen : undefined} aria-selected={path === active} title={path}
          class={classes("node", path === active && "on")} style={{ paddingLeft: 8 + depth * 16 + "px" }}
          draggable={!folder} onDragStart={(e) => drag(e, path)} onContextMenu={(e) => context(e, path, folder)} onClick={() => folder ? toggle(path) : pick(path)}>
          {slot}{mark}
          <span class="cut grow">{entry.name}</span>
          {folder ? changedDirs.has(path) && !isOpen && <span class="dot faint" /> : <Dot file={files.get(path)} />}
        </button>,
      );
      if (isOpen) walk(path, depth + 1);
    }
  };
  if (!needle.trim()) walk("", 0);
  const note = listingNotes.value[listingKey(ws, "")];

  // The keys of a tree: up and down, in and out.
  const onKey = (event: KeyboardEvent) => {
    const row = (event.target as HTMLElement).closest<HTMLElement>(".node");
    if (!row || event.target instanceof HTMLInputElement) return;
    const all = [...listBox.current!.querySelectorAll<HTMLElement>("button.node")];
    const at = all.indexOf(row);
    const level = Number(row.getAttribute("aria-level"));
    const opened = row.getAttribute("aria-expanded");
    if (event.key === "ArrowDown") all[at + 1]?.focus();
    else if (event.key === "ArrowUp") all[at - 1]?.focus();
    else if (event.key === "ArrowRight" && opened === "false") row.click();
    else if (event.key === "ArrowRight" && opened === "true") all[at + 1]?.focus();
    else if (event.key === "ArrowLeft" && opened === "true") row.click();
    else if (event.key === "ArrowLeft") all.slice(0, at).reverse().find((el) => Number(el.getAttribute("aria-level")) < level)?.focus();
    else return;
    event.preventDefault();
  };

  return <>
    <div class="finder">
      <label class="box s"><Icon name="search" size={15} color="var(--dim)" />
        <input type="text" id="file-query" aria-label={t("Find a file", "파일 찾기")} placeholder={t("Find a file", "파일 찾기")} spellcheck={false}
          value={needle} onInput={(e) => setNeedle(e.currentTarget.value)}
          onKeyDown={(e) => {
            if (e.isComposing) return;
            if (e.key === "Escape") setNeedle("");
            if (e.key === "Enter" && found?.[0]) pick(found[0]);
          }} />
        {needle ? <button type="button" class="ib s" aria-label={t("Clear", "지우기")} onClick={() => setNeedle("")}><Icon name="x" size={13} /></button> : <span class="aside">Ctrl P</span>}
      </label>
      <button type="button" class="ib" aria-label={t("More", "더 보기")} title={t("More", "더 보기")} onClick={more}><Icon name="ellipsis" /></button>
    </div>
    <div class="list scroll" ref={listBox} role={needle.trim() ? undefined : "tree"} aria-label={t("Files", "파일")} onKeyDown={onKey}>
      {!needle.trim() ? <>
        {rows}
        {note ? <p class="note">{note}</p> : !rows.length && listings.value[listingKey(ws, "")] && <p class="note">{t("Empty folder", "빈 폴더")}</p>}
      </> : found && <>
        {found.map((path) => editing(path) ? <div key={path} class="node"><FileMark path={path} />{editing(path)}</div> : (
          <button key={path} {...named(fileId(path))} type="button" class={classes("node", path === active && "on")} title={path} draggable onDragStart={(e) => drag(e, path)}
            onContextMenu={(e) => context(e, path, false)} onClick={() => pick(path)}>
            <FileMark path={path} /><span class="name">{baseName(path)}</span><span class="cut grow aside">{dirName(path)}</span><Dot file={files.get(path)} />
          </button>))}
        {searchNote ? <p class="note">{searchNote}{!found.length && <><br /><button type="button" class="link" onClick={() => retry(attempt + 1)}>{t("Try again", "다시 시도")}</button></>}</p>
          : !found.length && <p class="note">{t("No matching files", "일치하는 파일이 없습니다")}</p>}
      </>}
    </div>
  </>;
}
