import type { FsListResult, HostOS, Project, Repository } from "@worky/protocol";
import { useEffect, useRef, useState } from "preact/hooks";

import { many, t } from "../lib/i18n.ts";
import { baseName, join, parent, samePath, tilde } from "../lib/paths.ts";
import { RequestError } from "../lib/daemon.ts";
import { openSettings, prefs } from "../lib/preferences.ts";
import {
  chooseDirectory, clientOf, closedProjects, current, dialog, filter, hosts, projects, query,
  retryLocal, say, select, supports, type Host,
} from "../lib/store.ts";
import { findProject, nativeWindow, toggleLeft } from "../lib/ui.ts";
import { classes, load, save } from "../lib/util.ts";
import { absolutePath, branchError, messageFor, nameError, pathInput, repoName, repositorySource, sourceValid } from "../lib/validation.ts";
import { close, Field, Frame, HostSelect } from "./Form.tsx";
import { Icon, type IconName } from "./Icons.tsx";

export type SetupMode = "open" | "new" | "clone";
const modes: [SetupMode, () => string, IconName][] = [
  ["open", () => t("Folder", "기존 폴더"), "folder-open"], ["clone", () => t("Clone", "저장소 복제"), "cloud-download"], ["new", () => t("New", "새 저장소"), "folder-plus"],
];
interface BrowserState {
  path: string;
  listing?: FsListResult;
  error?: string;
}
interface RepositoryState {
  path: string;
  repository?: Repository;
  gitError?: string;
  inspected?: boolean;
}

function useFolder(host: Host, path: string, turn: number) {
  const [state, set] = useState<BrowserState>({ path: "" });
  useEffect(() => {
    let live = true;
    set({ path });
    if (!host.ready) {
      set({ path, error: t("The device is disconnected.", "기기와의 연결이 끊겼습니다.") });
      return;
    }
    if (!absolutePath(path, host.os)) {
      set({ path, error: t("Enter the whole path of a folder.", "폴더의 전체 경로를 입력하세요.") });
      return;
    }
    const timer = window.setTimeout(async () => {
      try {
        const listing = await clientOf(host.config.id).request("fs.list", { path });
        if (live) set({ path, listing });
      } catch (err) { if (live) set({ path, error: messageFor(err) }); }
    }, 165);
    return () => { live = false; clearTimeout(timer); };
  }, [path, host.config.id, host.clientId, host.ready, turn]);
  return state.path === path ? state : { path } as BrowserState;
}

/** What Git says of a folder: the one that is open, or the one picked in it. */
function useRepository(host: Host, path: string, wanted: boolean, turn: number) {
  const [state, set] = useState<RepositoryState>({ path: "" });
  useEffect(() => {
    let live = true;
    set({ path });
    if (!wanted || !host.ready || !absolutePath(path, host.os)) return;
    if (!supports(host, "project.inspect")) {
      set({ path, inspected: true });
      return;
    }
    const timer = window.setTimeout(async () => {
      try {
        const repository = await clientOf(host.config.id).request("project.inspect", { path });
        if (live) set({ path, repository, inspected: true });
      } catch (err) {
        if (!live) return;
        set(err instanceof RequestError && err.code === "not_a_repository" ? { path, inspected: true } : { path, gitError: messageFor(err), inspected: true });
      }
    }, 165);
    return () => { live = false; clearTimeout(timer); };
  }, [path, host.config.id, host.clientId, host.ready, wanted, turn]);
  return state.path === path ? state : { path } as RepositoryState;
}

/** The steps down to a folder, from home where it lies under it. */
function trail(path: string, home: string, os: HostOS): { label: string; path: string }[] {
  const steps: { label: string; path: string }[] = [];
  if (!absolutePath(path, os)) return steps;
  for (let at: string | null = path; at; at = parent(at, os)) {
    if (home && samePath(at, home, os)) {
      steps.unshift({ label: t("Home", "홈"), path: at });
      break;
    }
    steps.unshift({ label: baseName(at), path: at });
  }
  // The last few say where one is. The rest is a step away.
  return steps.length > 4 ? [{ label: "…", path: steps.at(-4)!.path }, ...steps.slice(-3)] : steps;
}

export function revealProject(host: Host, project: Project, preferred?: string) {
  const hostId = host.config.id;
  const tree = project.worktrees.find((tree) => preferred && samePath(tree.path, preferred, host.os)) ?? project.worktrees[0];
  const known = projects.peek()[hostId] ?? [];
  if (!known.some((item) => item.id === project.id)) projects.value = { ...projects.peek(), [hostId]: [...known, project] };
  closedProjects.value = { ...closedProjects.peek(), [project.name]: false };
  filter.value = "all";
  query.value = "";
  findProject(false);
  select(tree ? { hostId, projectId: project.id, path: tree.path } : null);
  toggleLeft(true);
  close();
  if (!tree) dialog.value = { kind: "workspace", project: project.name };
}

function FolderPicker({ host, available, changeHost, initial }: {
  host: Host; available: Host[]; changeHost: (id: string) => void; initial: SetupMode;
}) {
  const id = host.config.id;
  const os = host.os;
  const historyKey = "recentFolders." + id;
  const [recent] = useState(() => load<string[]>(historyKey, []));
  const [input, setInput] = useState(host.home ? "~" : host.roots[0] || "");
  const pathField = useRef<HTMLInputElement>(null);
  const path = pathInput(input, os, host.home);
  const [mode, setMode] = useState<SetupMode>(initial);
  const [back, setBack] = useState<string[]>([]);
  const [query, setQuery] = useState("");
  const [hidden, setHidden] = useState(prefs.peek().hidden);
  const [turn, refresh] = useState(0);
  const [name, setName] = useState("");
  const [branch, setBranch] = useState("main");
  const [source, setSource] = useState("");
  const [init, setInit] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const submitLock = useRef(false);
  const listingRef = useRef<HTMLDivElement>(null);
  // In a folder that is open, one of its folders can be picked without going into it.
  const [picked, setPicked] = useState("");
  const [typing, setTyping] = useState(false);
  const [finding, setFinding] = useState(false);
  const folder = useFolder(host, path, turn);
  const { listing } = folder;
  const target = mode === "open" && picked ? join(path, picked, os) : path;
  const found = useRepository(host, target, mode === "open", turn);
  const repo = found.repository;
  const up = parent(path, os);
  const inspect = supports(host, "project.inspect");
  const resolvedSource = repositorySource(source, os, host.home);
  const destName = name.trim() || (mode === "clone" ? repoName(resolvedSource) : "");
  const dest = mode === "open" ? target : join(path, destName, os);
  const entries = (listing?.entries ?? []).filter((e) => e.type === "dir" && e.name !== ".git" &&
    (hidden || !e.name.startsWith(".")) && e.name.toLowerCase().includes(query.trim().toLowerCase()));
  const duplicate = repo && projects.value[id]?.find((p) => samePath(p.path, repo.root, os));
  const creating = mode === "new" || (mode === "open" && init && !repo);
  const exists = listing?.entries.some((item) => samePath(item.name, destName, os));
  const invalidName = mode !== "open" && (nameError(destName, os) || (exists ? t("A folder with this name already exists.", "같은 이름의 폴더가 이미 있습니다.") : ""));
  const invalidSource = mode === "clone" && !sourceValid(resolvedSource, os);
  const invalidBranch = creating && branchError(branch.trim());
  const compatible = mode === "open" || supports(host, mode === "clone" ? "project.clone" : "project.init");
  const canSubmit = host.ready && !!listing && compatible && !invalidName && !invalidSource && !invalidBranch &&
    (mode !== "open" || !inspect || !!repo || (!!found.inspected && !found.gitError && init && !!parent(target, os)));
  const selectPath = (value: string, push = true, typing = false) => {
    if (push && value !== path && listing) setBack((prev) => [...prev, path].slice(-30));
    setInput(typing ? value : tilde(value, host.home, os));
    if (!typing) requestAnimationFrame(() => {
      const field = pathField.current;
      if (field) field.scrollLeft = field.scrollWidth;
    });
    setTyping(typing);
    setPicked("");
    setInit(false);
    setQuery("");
    setError("");
    listingRef.current?.scrollTo(0, 0);
  };
  const enter = (name: string) => selectPath(join(path, name, os));
  const pick = (name: string) => { setPicked(name); setInit(false); setError(""); };
  const browseNative = async () => {
    setBusy(true);
    try {
      const selected = await chooseDirectory(listing ? path : host.home);
      if (selected) selectPath(selected);
    } catch (err) { setError(messageFor(err)); } finally { setBusy(false); }
  };
  const submit = async () => {
    if (!canSubmit || submitLock.current) return;
    submitLock.current = true;
    setError("");
    setSubmitting(true);
    try {
      const client = clientOf(id);
      const { project } = mode === "clone"
        ? await client.request("project.clone", { source: resolvedSource, path: dest })
        : creating ? await client.request("project.init", { path: dest, existing: mode === "open", branch: branch.trim() })
          : await client.request("project.add", { path: target });
      const single = repo?.worktree || project.path;
      save(historyKey, [single, ...recent.filter((item) => !samePath(item, single, os))].slice(0, 8));
      revealProject(host, project, single);
      if (mode !== "open" || creating) say(mode === "clone" ? t(`Cloned ${project.name}`, `${project.name} 저장소를 복제했습니다`) : t(`Created ${project.name}`, `${project.name} 저장소를 만들었습니다`));
    } catch (err) {
      setError(messageFor(err));
      setSubmitting(false);
      submitLock.current = false;
    }
  };
  const action = mode === "clone" ? t("Clone", "복제") : creating ? t("Create", "만들기") : duplicate ? t("Open", "열기") : t("Add", "추가");
  const place = (value: string, label: string, icon: IconName) =>
    <button type="button" title={value} key={icon + value} class={classes("row", samePath(path, value, os) && "on")} onClick={() => selectPath(value)}><Icon name={icon} size={15} color="var(--muted)" /><span class="cut">{label}</span></button>;
  // One line says what will happen, or what is in the way.
  const status = !compatible ? { bad: true, text: t("Update workyd on this device first.", "이 기기의 workyd를 먼저 업데이트하세요.") }
    : folder.error ? { bad: true, text: "" }
    : mode !== "open" ? invalidSource ? { text: source ? t("Enter an HTTPS or SSH address, or a path on this device.", "HTTPS나 SSH 주소 또는 이 기기의 경로를 입력하세요.") : "", bad: !!source }
      : destName && (invalidName || invalidBranch) ? { bad: true, text: invalidName || invalidBranch || "" } : { text: destName ? tilde(dest, host.home, os) : "" }
    : !found.inspected ? { text: "" }
    : repo ? { good: true, text: [duplicate?.name || baseName(repo.root), repo.worktree && (repo.branch ?? t("Detached HEAD", "분리된 HEAD")), duplicate ? t("Already added", "이미 추가됨") : repo.count > 1 && many(repo.count, "worktree", "worktrees", "워크트리 #개")].filter(Boolean).join(" · ") }
    : found.gitError ? { bad: true, text: found.gitError } : { text: inspect ? t("Not a Git repository", "Git 저장소가 아닌 폴더") : "" };
  const steps = trail(path, host.home, os);
  const veiled = !typing && steps.length > 0;
  const known = (name: string) => !!projects.value[id]?.some((p) => samePath(p.path, join(path, name, os), os));
  const line = <div class={classes("project-status", status.bad && "bad", "good" in status && "good")} aria-live="polite">
    {status.text && <><Icon name={status.bad ? "triangle-alert" : "good" in status ? "check" : "folder"} size={15} /><span class="cut" title={status.text}>{status.text}</span></>}
    {mode === "open" && listing && found.inspected && !repo && !found.gitError && parent(target, os) && supports(host, "project.init") &&
      <button type="button" class="link" onClick={() => setInit(!init)}>{init ? t("Cancel", "취소") : t("Start one here", "여기에 저장소 만들기")}</button>}
  </div>;
  return <Frame title={t("Add project", "프로젝트 추가")} size="project" action={action} busy={submitting || busy} error={error}
    busyText={mode === "clone" && submitting ? t("Cloning…", "복제 중…") : t("Working…", "처리 중…")} disabled={!canSubmit} onSubmit={() => void submit()} footer={line}>
    <div class="pick" role="tablist">{modes.map(([v, label, icon]) => <button type="button" role="tab" key={v} aria-pressed={mode === v} aria-selected={mode === v}
      onClick={() => { setMode(v); setError(""); setInit(false); setName(""); setPicked(""); }}><Icon name={icon} size={15} />{label()}</button>)}</div>
    {mode === "clone" && <label class="box"><Icon name="link" color="var(--sky)" /><input data-first aria-label={t("Repository address", "저장소 주소")} placeholder="https://github.com/owner/repository.git" autoComplete="off" spellcheck={false}
      class="mono" value={source} onInput={(e) => { setSource(e.currentTarget.value); setError(""); }} /></label>}
    <div class="path-row">
      <div class="box path-box">
        <button type="button" class="ib s" aria-label={t("Back", "이전 폴더")} title={t("Back", "이전 폴더")} disabled={!back.length} onClick={() => { selectPath(back.at(-1)!, false); setBack(back.slice(0, -1)); }}><Icon name="arrow-left" size={15} /></button>
        <button type="button" class="ib s" aria-label={t("Up", "상위 폴더")} title={t("Up", "상위 폴더")} disabled={!up} onClick={() => up && selectPath(up)}><Icon name="arrow-up" size={15} /></button>
        {/* The path is there to be typed over. Until it is, its steps lie on it. */}
        <div class="path-line">
          <input data-first={mode !== "clone" || undefined} type="text" class={classes("mono", veiled && "veiled")} ref={pathField} title={path} aria-label={mode === "open" ? t("Folder", "폴더") : t("Where to put it", "저장할 위치")} value={input} spellcheck={false}
            autoComplete="off" onInput={(e) => selectPath(e.currentTarget.value, false, true)} onMouseDown={() => setTyping(true)} onBlur={() => setTyping(false)}
            onKeyDown={(e) => {
              if (e.isComposing) return;
              if (e.key === "Enter" && !canSubmit) { e.preventDefault(); refresh((n) => n + 1); }
              else if (/^(Arrow|Home|End|Backspace|Delete)/.test(e.key)) setTyping(true);
            }} />
          {veiled && <div class="trail">{steps.map((step, i) => <span key={step.path}>
            {i > 0 && <Icon name="chevron-right" size={13} color="var(--dim)" />}
            <button type="button" tabIndex={-1} class={classes("cut", i === steps.length - 1 && "here")} title={step.path} onClick={() => selectPath(step.path)}>{step.label}</button>
          </span>)}</div>}
        </div>
        <button type="button" class="ib s" aria-label={t("Find in this folder", "현재 폴더에서 찾기")} title={t("Find in this folder", "현재 폴더에서 찾기")} aria-pressed={finding || !!query} onClick={() => { setFinding(!(finding || !!query)); setQuery(""); }}><Icon name="search" size={15} /></button>
        <button type="button" class="ib s" aria-label={t("Hidden folders", "숨김 폴더 표시")} title={t("Hidden folders", "숨김 폴더 표시")} aria-pressed={hidden} onClick={() => setHidden(!hidden)}><Icon name="eye" size={15} /></button>
        <button type="button" class="ib s" aria-label={t("Refresh", "새로 고침")} title={t("Refresh", "새로 고침")} onClick={() => refresh((n) => n + 1)}><Icon name="refresh-cw" size={14} /></button>
      </div>
      {nativeWindow && host.config.local && <button type="button" class="btn line" onClick={() => void browseNative()}><Icon name="folder-open" size={15} />{t("Browse…", "찾아보기…")}</button>}
    </div>
    <div class="browser">
      <div class="places scroll">
        {available.length > 1 && <HostSelect available={available} host={host} change={changeHost} />}
        {host.home && place(host.home, t("Home", "홈"), "house")}
        {host.roots.map((item) => place(item, item, "hard-drive"))}
        {!!recent.length && <span class="heading">{t("Recent", "최근")}</span>}
        {recent.map((item) => place(item, baseName(item), "history"))}
      </div>
      <div class="folders">
        {(finding || !!query) && <label class="box s"><Icon name="search" size={15} color="var(--dim)" /><input placeholder={t("Find in this folder", "현재 폴더에서 찾기")} value={query} aria-label={t("Find in this folder", "현재 폴더에서 찾기")} spellcheck={false}
          ref={(el) => { if (el && !el.dataset.met) { el.dataset.met = "1"; el.focus(); } }}
          onInput={(e) => setQuery(e.currentTarget.value)} onKeyDown={(e) => {
            if (e.isComposing) return;
            if (e.key === "Enter") { e.preventDefault(); if (entries[0]) enter(entries[0].name); }
            if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); setQuery(""); setFinding(false); }
          }} /></label>}
        <div class="folder-items scroll" ref={listingRef}>
          {folder.error ? <p class="note">{folder.error}</p>
            : listing && !entries.length ? <p class="note">{query ? t("No matching folders", "일치하는 폴더가 없습니다") : t("No folders in it", "하위 폴더가 없습니다")}</p>
            : entries.map((entry) => {
              const on = mode === "open" && picked === entry.name;
              // Where a folder is to be added, a click picks it. Elsewhere there is nothing to pick but the place.
              return <div class={classes("row entry", on && "on")} key={entry.name} title={entry.name}>
                <button type="button" class="entry-main" aria-pressed={mode === "open" ? on : undefined}
                  onClick={() => mode === "open" ? pick(entry.name) : enter(entry.name)} onDblClick={() => enter(entry.name)}
                  onKeyDown={(e) => { if (e.key === "ArrowRight") { e.preventDefault(); enter(entry.name); } }}>
                  <Icon name="folder" size={15} color="var(--muted)" /><span class="cut grow">{entry.name}</span>{entry.link && <Icon name="link" size={13} color="var(--dim)" />}
                  {entry.repo && <span class="aside repo"><Icon name="git-branch" size={13} color="var(--mint)" /><span class="cut">{entry.branch ?? t("Detached", "분리됨")}</span>{known(entry.name) && <span>{t("Added", "추가됨")}</span>}</span>}
                </button>
                <button type="button" class="ib s entry-in" tabIndex={-1} aria-label={t(`Open ${entry.name}`, `${entry.name} 열기`)} title={t("Open", "열기")} onClick={() => enter(entry.name)}><Icon name="chevron-right" size={14} /></button>
              </div>;
            })}
          {listing?.truncated && <p class="note">{t("There are more than can be shown.", "폴더가 너무 많아 일부만 표시합니다.")}</p>}
        </div>
      </div>
    </div>
    {(mode !== "open" || (init && !repo)) && <div class="pair">
      {mode !== "open" && <Field label={t("Folder name", "폴더 이름")}><input class="box" aria-label={t("Folder name", "폴더 이름")} value={name} placeholder={mode === "clone" ? repoName(resolvedSource) : "my-project"} spellcheck={false}
        onInput={(e) => { setName(e.currentTarget.value); setError(""); }} /></Field>}
      {creating && <Field label={t("First branch", "기본 브랜치")}><input aria-label={t("First branch", "기본 브랜치")} class="box mono" value={branch} spellcheck={false} onInput={(e) => setBranch(e.currentTarget.value)} /></Field>}
    </div>}
  </Frame>;
}

export function ProjectDialog({ mode = "open" }: { mode?: SetupMode }) {
  const ready = hosts.value.filter((h) => h.ready);
  const [hostId, selectHost] = useState(current.peek()?.hostId ?? ready[0]?.config.id ?? "");
  const host = hostId ? hosts.value.find((h) => h.config.id === hostId) : ready[0];
  if (!host) return <Frame title={t("Add project", "프로젝트 추가")} action={t("Reconnect", "다시 연결")} onSubmit={() => void retryLocal()}
    footer={<button type="button" class="btn quiet flush" onClick={() => { close(); openSettings("hosts"); }}>{t("Devices", "기기 설정")}</button>}>
    <p>{t("No device is connected.", "연결된 기기가 없습니다.")}</p>
  </Frame>;
  return <FolderPicker host={host} key={host.config.id} available={host.ready ? ready : [host, ...ready]} changeHost={selectHost} initial={mode} />;
}
