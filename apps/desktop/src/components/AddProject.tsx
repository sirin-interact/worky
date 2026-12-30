// Adding a project in one line. A name is looked for, a path is listed and an
// address is cloned. The folders worked in come first.

import type { ComponentChildren } from "preact";
import type { Folder, FsListResult, Project } from "@worky/protocol";
import { useEffect, useMemo, useRef, useState } from "preact/hooks";

import { RequestError } from "../lib/daemon.ts";
import { found, isKnown, marked, splitPath, stillFit, typedAs, usualPlace } from "../lib/folders.ts";
import { many, t } from "../lib/i18n.ts";
import { baseName, join, parent, samePath, separator, tilde } from "../lib/paths.ts";
import { openSettings, prefs } from "../lib/preferences.ts";
import {
  chooseDirectory, clientOf, closedProjects, current, dialog, filter, hosts, now, projects, query,
  report, retryLocal, say, select, supports, type Host,
} from "../lib/store.ts";
import { findProject, nativeWindow, toggleLeft } from "../lib/ui.ts";
import { classes, day, load, save } from "../lib/util.ts";
import { absolutePath, branchError, messageFor, nameError, pathInput, repoName, repositorySource, sourceValid } from "../lib/validation.ts";
import { close, Foot, Frame, HostChip, Line, type LineItem, type LineRow } from "./Form.tsx";
import { Icon, StateMark, type IconName } from "./Icons.tsx";

export type SetupMode = "open" | "clone";

/** What the line is for at the moment. In all but the first it has been asked for. */
type Mode =
  | { kind: "open" }
  | { kind: "clone" }
  | { kind: "new" }
  /** Where a clone or a new repository goes. */
  | { kind: "place"; back: "clone" | "new" }
  | { kind: "branch" }
  | { kind: "plain"; path: string }
  | { kind: "many"; path: string; folders: Folder[]; truncated: boolean };

const SHOWN = 200;
const UPDATE = () => t("Update workyd on this device first.", "이 기기의 workyd를 먼저 업데이트하세요.");

/** Shows a project in the list of tasks, and opens it. */
export function revealProject(host: Host, project: Project, preferred?: string) {
  const hostId = host.config.id;
  const tree = project.worktrees.find((tree) => preferred && samePath(tree.path, preferred, host.os)) ?? project.worktrees[0];
  listProject(hostId, project);
  closedProjects.value = { ...closedProjects.peek(), [project.name]: false };
  filter.value = "all";
  query.value = "";
  findProject(false);
  select(tree ? { hostId, projectId: project.id, path: tree.path } : null);
  toggleLeft(true);
  close();
  if (!tree) dialog.value = { kind: "workspace", project: project.name };
}

function listProject(hostId: string, project: Project) {
  const known = projects.peek()[hostId] ?? [];
  if (!known.some((item) => item.id === project.id)) projects.value = { ...projects.peek(), [hostId]: [...known, project] };
}

/** What is in a folder, a moment after it was typed. */
function useListing(host: Host, dir: string) {
  const [state, set] = useState<{ dir: string; listing?: FsListResult; error?: string }>({ dir: "" });
  useEffect(() => {
    if (!dir || !host.ready) return;
    let live = true;
    const timer = window.setTimeout(() => {
      clientOf(host.config.id).request("fs.list", { path: dir }).then((listing) => { if (live) set({ dir, listing }); }, (e) => { if (live) set({ dir, error: messageFor(e) }); });
    }, 90);
    return () => { live = false; clearTimeout(timer); };
  }, [dir, host.clientId, host.ready]);
  return state.dir === dir ? state : { dir };
}

/** Each search has a number of its own, so that nothing is taken for another one's. */
let searches = 0;

/** The folders whose name fits, as they are found. */
function useSearch(host: Host, text: string) {
  const [state, set] = useState<{ find: number; folders: Folder[]; done: boolean; truncated: boolean; error?: string }>({ find: 0, folders: [], done: true, truncated: false });
  useEffect(() => {
    if (!text || !host.ready || !supports(host, "folder.find")) { set({ find: 0, folders: [], done: true, truncated: false }); return; }
    const find = ++searches;
    const client = clientOf(host.config.id);
    let live = true, sent = false;
    // Until there is something new, what still fits of the last one stays.
    set((last) => ({ find, folders: stillFit(last.folders, text), done: false, truncated: false }));
    const timer = window.setTimeout(() => {
      sent = true;
      client.request("folder.find", { find, query: text }).then(
        ({ folders, truncated }) => { if (live) set({ find, folders, done: true, truncated }); },
        (e) => { if (live) set({ find, folders: [], done: true, truncated: false, error: messageFor(e) }); });
    }, 180);
    return () => {
      live = false;
      clearTimeout(timer);
      if (sent) client.request("folder.stop").catch(() => {});
    };
  }, [text, host.clientId, host.ready]);
  const news = found.value;
  useEffect(() => { if (news && news.hostId === host.config.id) set((s) => (s.find === news.find && !s.done ? { ...s, folders: news.folders } : s)); }, [news]);
  return state;
}

function useRecent(host: Host, remembered: string[]) {
  const [folders, set] = useState<Folder[]>([]);
  useEffect(() => {
    if (!host.ready || !supports(host, "folder.recent")) return;
    let live = true;
    // Nothing is lost without them, so that goes unsaid.
    clientOf(host.config.id).request("folder.recent", { also: remembered.slice(0, 32) }).then((result) => { if (live) set(result.folders); }, () => {});
    return () => { live = false; };
  }, [host.clientId, host.ready]);
  return folders;
}

const icon = (name: IconName, color: string) => <Icon name={name} size={15} color={`var(--${color})`} />;
const REPO = () => icon("folder-git-2", "apricot");
const FOLDER = () => icon("folder", "dim");
const onBranch = (branch: string): ComponentChildren => branch && <><Icon name="git-branch" size={12} color="var(--mint)" /><span class="cut">{branch}</span></>;
const added = () => t("Added", "추가됨");

function Adder({ host, available, changeHost, initial }: { host: Host; available: Host[]; changeHost: (id: string) => void; initial: SetupMode }) {
  const id = host.config.id;
  const { os, home } = host;
  const historyKey = "recentFolders." + id;
  const placeKey = "projectPlace." + id;
  const list = projects.value[id] ?? [];
  const [remembered] = useState(() => load<string[]>(historyKey, []));
  const [mode, setMode] = useState<Mode>({ kind: initial });
  const [text, setText] = useState("");
  // What was typed for the clone or the new one, while something else is asked for.
  const [source, setSource] = useState("");
  const [name, setName] = useState("");
  const [branch, setBranch] = useState("main");
  const [place, setPlace] = useState(() => load(placeKey, "") || usualPlace(list, home || host.roots[0] || "", os));
  const [doing, setDoing] = useState("");
  const [error, setError] = useState("");
  const [picked, setPicked] = useState<string[]>([]);
  const field = useRef<HTMLInputElement>(null);
  const here = useRef(true);
  const mine = useRef(dialog.peek());
  useEffect(() => () => {
    here.current = false;
    // Nobody waits for what a folder has in it any more.
    if (supports(host, "folder.stop")) clientOf(id).request("folder.stop").catch(() => {});
  }, []);
  // What comes next is typed into, or picked from, right away.
  useEffect(() => { if (!doing) (field.current ?? document.querySelector<HTMLElement>(".dialog input:not(:disabled)"))?.focus(); }, [mode, !doing]);

  const client = () => clientOf(id);
  const short = (path: string) => tilde(path, home, os);
  /** A path that ends as one does whose folder is open. */
  const inside = (path: string) => short(path).replace(/[\\/]*$/, "") + "/";
  const kind = mode.kind === "open" ? typedAs(text, os) : mode.kind === "place" ? "path" : "nothing";
  const go = (next: Mode, value = "") => { setMode(next); setText(value); setError(""); };
  // Once it is typed in again, a folder that was picked is a path like any other.
  const type = (value: string) => { if (mode.kind === "plain") setMode({ kind: "open" }); setText(value); setError(""); };

  // ---- What there is to list
  const typed = kind === "path" ? pathInput(text, os, home) : "";
  const { dir, rest } = typed && (absolutePath(typed, os) || os === "windows" && /^[a-z]:$/i.test(typed)) ? splitPath(text.trim() === "~" ? typed + separator(os) : typed, os) : { dir: "", rest: "" };
  const open = useListing(host, dir);
  const search = useSearch(host, kind === "name" && (text.trim().length > 1 || /[^\x00-\x7f]/.test(text)) ? text.trim() : "");
  const recent = useRecent(host, remembered);

  // ---- What is done
  const keep = (path: string) => save(historyKey, [path, ...load<string[]>(historyKey, []).filter((item) => !samePath(item, path, os))].slice(0, 16));
  const at = useRef(false);
  const attempt = async (what: string, work: () => Promise<void>) => {
    if (at.current) return;
    at.current = true;
    setDoing(what);
    setError("");
    try { await work(); } catch (e) {
      if (here.current) setError(messageFor(e));
      else report(e);
    } finally {
      at.current = false;
      if (here.current) setDoing("");
    }
  };
  /** Opens a project that has come about, unless the window was closed meanwhile. */
  const reveal = (project: Project, preferred?: string) => {
    keep(project.path);
    if (here.current && dialog.peek() === mine.current) revealProject(host, project, preferred);
    else listProject(id, project);
  };
  const add = async (path: string, preferred = path) => {
    const { project } = await client().request("project.add", { path });
    reveal(project, preferred);
  };
  /** Adds a folder that was picked, or asks what to do with one that is no repository. */
  const choose = (path: string) => attempt(path, async () => {
    if (!supports(host, "project.inspect")) return add(path);
    try {
      const repo = await client().request("project.inspect", { path });
      return here.current ? await add(path, repo.worktree || path) : undefined;
    } catch (e) { if (!(e instanceof RequestError) || e.code !== "not_a_repository") throw e; }
    if (!here.current) return;
    const there = supports(host, "folder.scan") ? await client().request("folder.scan", { path }) : { folders: [], truncated: false };
    if (!here.current) return;
    setPicked([]);
    if (there.folders.length) go({ kind: "many", path, ...there }, short(path));
    else go({ kind: "plain", path }, short(path));
  });
  const browse = async (): Promise<string | null> => {
    try { return await chooseDirectory(place || home); } catch (e) { setError(messageFor(e)); return null; }
  };
  const native = nativeWindow && host.config.local;
  const address = repositorySource(mode.kind === "open" || mode.kind === "clone" ? text : source, os, home);
  /** Where something goes: a new name in the folder that is open, or the path as it is typed. */
  const target = (() => {
    const own = mode.kind === "new" || mode.kind === "branch" || mode.kind === "place" && mode.back === "new" ? (mode.kind === "new" ? text : name).trim() : repoName(address);
    if (mode.kind !== "place") return { up: place, name: own };
    if (!rest || open.listing?.entries.some((e) => e.type === "dir" && samePath(e.name, rest, os))) return { up: rest ? join(dir, rest, os) : dir, name: own };
    return { up: dir, name: rest };
  })();
  const dest = target.up && target.name ? join(target.up, target.name, os) : "";
  const near = useListing(host, dest && target.up !== dir ? target.up : "");
  const around = target.up === dir ? open : near;
  const obstacle = !dest ? "" : nameError(target.name, os) || around.error
    || (around.listing?.entries.some((e) => samePath(e.name, target.name, os)) ? t("There is a folder by this name already", "같은 이름의 폴더가 이미 있습니다") : "");

  /** Goes on when the window is closed meanwhile, and says how it went. Git
   * cannot be stopped half way without leaving files that nobody may delete. */
  const make = (cloning: boolean) => attempt("make", async () => {
    let over = false;
    const stop = dialog.subscribe((now) => { if (now !== mine.current && !over) say(t("It goes on in the background", "백그라운드에서 계속합니다")); });
    const { project } = await (cloning ? client().request("project.clone", { source: address, path: dest })
      : client().request("project.init", { path: dest, existing: false, branch })).finally(() => { over = true; stop(); });
    save(placeKey, target.up);
    reveal(project);
    say(cloning ? t(`Cloned ${project.name}`, `${project.name} 저장소를 복제했습니다`) : t(`Created ${project.name}`, `${project.name} 저장소를 만들었습니다`));
  });
  const start = (path: string) => attempt(path, async () => {
    const { project } = await client().request("project.init", { path, existing: true, branch: "main" });
    reveal(project);
    say(t(`Created ${project.name}`, `${project.name} 저장소를 만들었습니다`));
  });
  const addPicked = () => attempt("many", async () => {
    let first: Project | undefined;
    for (const path of picked) {
      const { project } = await client().request("project.add", { path });
      keep(project.path);
      listProject(id, project);
      first ??= project;
      // One that fails later on does not take back the ones before it.
      setPicked((rest) => rest.filter((item) => item !== path));
    }
    if (first) reveal(first);
    say(many(picked.length, "project added", "projects added", "프로젝트 #개를 추가했습니다"));
  });

  // ---- What the line offers
  const problem = (text: string, key = "problem"): LineRow => ({ key, tone: "problem", icon: <Icon name="triangle-alert" size={15} />, text });
  const busyRow = (text: string, where = ""): LineRow => ({ key: "busy", icon: <StateMark status="run" size={15} />, text: <b>{text}</b>, where, onPick: () => {} });
  const folderRow = (folder: Folder, words = ""): LineRow => {
    const project = isKnown(folder.path, list, os);
    return {
      key: folder.path, icon: folder.repo ? REPO() : FOLDER(), tone: project && "had", where: short(parent(folder.path, os) ?? ""),
      text: words ? marked(baseName(folder.path), words).map(([part, on], i) => (on ? <mark key={i}>{part}</mark> : part)) : baseName(folder.path),
      aside: folder.at ? day(folder.at, now.value) : project ? added() : onBranch(folder.branch),
      onPick: () => project ? revealProject(host, project, folder.path) : void choose(folder.path),
    };
  };
  const walk = () => go({ kind: "open" }, "~/");
  const browseRow = (label: string, act: () => void): LineRow => ({ key: "browse", icon: icon("folder-open", "muted"), text: label, onPick: act });
  const upTo = (path: string): LineRow => ({
    key: "up", aloof: true, icon: icon("arrow-up", "dim"), text: <span class="where flush">{t("Parent folder", "상위 폴더")}</span>, onPick: () => go(mode.kind === "place" ? mode : { kind: "open" }, inside(path)),
  });
  const upRow = (): LineItem[] => {
    const up = dir && parent(dir, os);
    return up ? [upTo(up)]
      : host.roots.filter((root) => !samePath(root, dir, os)).map((root) => ({ key: root, icon: icon("hard-drive", "dim"), text: root, onPick: () => type(root) }));
  };
  /** The folders in the one that is open. A repository is picked, any other is gone into. */
  const listed = (into: boolean): LineItem[] => {
    if (!dir) return [problem(t("Enter the whole path of a folder", "폴더의 전체 경로를 입력하세요"))];
    if (open.error) return [problem(open.error), ...upRow()];
    if (!open.listing) return [];
    const low = rest.toLowerCase();
    const rank = (name: string) => name === low ? 0 : name.startsWith(low) ? 1 : 2;
    const entries = open.listing.entries.filter((e) => e.type === "dir" && e.name !== ".git" && (prefs.value.hidden || low.startsWith(".") || !e.name.startsWith(".")) && e.name.toLowerCase().includes(low))
      .map((e) => ({ ...e, path: join(dir, e.name, os) })).map((e) => ({ ...e, known: isKnown(e.path, list, os) }))
      .sort((a, b) => low ? rank(a.name.toLowerCase()) - rank(b.name.toLowerCase()) : Number(!a.repo) - Number(!b.repo) || Number(!!a.known) - Number(!!b.known));
    const rows: LineItem[] = entries.slice(0, SHOWN).map((e) => into && e.repo
      ? { ...folderRow({ path: e.path, repo: true, branch: e.branch ?? "" }), where: undefined }
      : { key: e.path, icon: e.repo ? REPO() : FOLDER(), text: e.name, aside: <Icon name="chevron-right" size={14} color="var(--dim)" />, onPick: () => type(inside(e.path)) });
    if (entries.length > SHOWN || open.listing.truncated) rows.push({ key: "more", under: t("There are more than can be shown", "폴더가 너무 많아 일부만 표시합니다") });
    return rows;
  };
  const rows = (): LineItem[] => {
    if (doing === "make") {
      const cloning = mode.kind === "open" || mode.kind === "clone" || mode.kind === "place" && mode.back === "clone";
      return [busyRow(cloning ? t("Cloning", "복제 중") : t("Creating", "만드는 중"), short(dest))];
    }
    if (doing) return [busyRow(t("Looking into it", "살펴보는 중"), short(doing))];
    const failed = error ? [problem(error, "error")] : [];
    if (!host.ready) return [problem(t("The device is disconnected.", "기기와의 연결이 끊겼습니다."))];
    const goes = (cloning: boolean): LineItem[] => {
      if (!supports(host, cloning ? "project.clone" : "project.init")) return [problem(UPDATE())];
      return obstacle ? [{ ...problem(obstacle, "taken"), where: short(dest) }] : [{
        key: "make", icon: cloning ? icon("cloud-download", "sky") : icon("plus", "mint"), text: <b>{cloning ? t("Clone", "복제") : t("Create", "만들기")}</b>, where: short(dest),
        aside: !cloning && onBranch(branch), onPick: () => void make(cloning),
      }];
    };
    const elsewhere = (back: "clone" | "new"): LineRow => ({
      key: "elsewhere", icon: icon("folder-open", "muted"), text: back === "clone" ? t("Clone somewhere else…", "다른 위치에 복제…") : t("Create somewhere else…", "다른 위치에 만들기…"),
      onPick: () => {
        if (back === "clone") setSource(text);
        else setName(text);
        go({ kind: "place", back }, dest ? short(dest) : inside(place));
      },
    });
    switch (mode.kind) {
      case "many": return [];
      case "plain": return [...failed, ...(supports(host, "project.init") && parent(mode.path, os)
        ? [{ key: "init", icon: icon("folder-plus", "mint"), text: <b>{t("Make it a repository and add it", "저장소로 만들고 추가")}</b>, aside: onBranch("main"), onPick: () => void start(mode.path) }] : [problem(t("Not a Git repository", "Git 저장소가 아닌 폴더입니다"))]),
        upTo(parent(mode.path, os) ?? home)];
      case "branch": {
        const wrong = branchError(text.trim());
        return wrong ? text ? [problem(wrong)] : [] : [{ key: "branch", icon: icon("git-branch", "mint"), text: <b>{text.trim()}</b>, onPick: () => { setBranch(text.trim()); go({ kind: "new" }, name); } }];
      }
      case "new": return text.trim() ? [...failed, ...goes(false), elsewhere("new"),
        { key: "branch", icon: icon("git-branch", "muted"), text: t("Change the first branch…", "기본 브랜치 바꾸기…"), onPick: () => { setName(text); go({ kind: "branch" }, branch); } }] : [];
      case "clone": if (!text.trim()) return [];
        return !sourceValid(repositorySource(text, os, home), os) ? [problem(t("Enter an HTTPS or SSH address, or a path on this device.", "HTTPS나 SSH 주소 또는 이 기기의 경로를 입력하세요."))]
          : [...failed, ...goes(true), elsewhere("clone")];
      case "place": return [...failed, ...(dest ? goes(mode.back === "clone") : []), ...listed(false), ...upRow()];
    }
    if (kind === "address") return !sourceValid(address, os) ? [problem(t("Enter an HTTPS or SSH address", "HTTPS나 SSH 주소를 입력하세요"))] : [...failed, ...goes(true), elsewhere("clone")];
    if (kind === "path") {
      const self = open.listing?.entries.some((e) => e.name === ".git");
      return [...failed, ...(self && !rest ? [{ key: "this", icon: REPO(), text: <b>{t("Add", "추가")}</b>, where: short(dir), onPick: () => void choose(dir) }] : []),
        ...listed(true), ...(open.listing && !rest && !self && parent(dir, os) && !samePath(dir, home, os) ? [browseRow(t("Choose this folder", "이 폴더 선택"), () => void choose(dir))] : []), ...upRow()];
    }
    if (kind === "name") {
      if (!supports(host, "folder.find")) return [problem(UPDATE())];
      const fits = search.folders.map((folder) => folderRow(folder, text));
      return [...failed, ...fits, ...(search.error ? [problem(search.error)] : !search.done ? [{ key: "searching", icon: <StateMark status="run" size={15} />, text: <span class="where flush">{t("Looking…", "찾는 중…")}</span> }]
        : fits.length ? search.truncated ? [{ key: "more", under: t("There may be more", "더 있을 수 있습니다") }] : [] : [{ key: "none", under: t("No matching folders", "일치하는 폴더가 없습니다") }])];
    }
    const latest = recent.slice(0, 6);
    return [...failed, ...(latest.length ? [{ key: "recent", under: t("Folders worked in", "작업했던 폴더") }, ...latest.map((folder) => folderRow(folder)), { key: "rule", rule: true as const }] : []),
      browseRow(t("Browse folders…", "폴더 찾아보기…"), native ? () => void browse().then((path) => { if (path) void choose(path); }) : walk),
      { key: "clone", icon: icon("cloud-download", "muted"), text: t("Clone a repository…", "저장소 복제…"), onPick: () => go({ kind: "clone" }) },
      { key: "new", icon: icon("folder-plus", "muted"), text: t("Create a repository…", "새 저장소 만들기…"), onPick: () => go({ kind: "new" }) }];
  };

  // While a folder is being read, what was there stays in sight, and cannot be picked.
  const shown = useRef<LineItem[]>([]);
  const reading = kind === "path" && !!dir && !open.listing && !open.error && !doing && host.ready;
  if (!reading) shown.current = rows();
  const items = reading ? shown.current.map((item) => ("text" in item ? { ...item, onPick: undefined } : item)) : shown.current;

  const back = mode.kind === "open" ? undefined : mode.kind === "place" ? () => go({ kind: mode.back }, mode.back === "clone" ? source : name) : mode.kind === "branch" ? () => go({ kind: "new" }, name) : () => go({ kind: "open" });
  const line: Record<Exclude<Mode["kind"], "open" | "many">, [IconName, string, string, string]> = {
    clone: ["cloud-download", "sky", t("Repository address", "저장소 주소"), t("Repository address", "저장소 주소")],
    new: ["folder-plus", "mint", t("Name of the repository", "저장소 이름"), t("Name of the repository", "저장소 이름")],
    place: ["folder-open", "dim", t("Where to put it", "저장할 위치"), ""],
    branch: ["git-branch", "mint", t("First branch", "기본 브랜치"), "main"],
    plain: ["folder-open", "dim", t("Folder", "폴더"), ""],
  };
  const [mark, color, label, hint] = mode.kind === "many" ? line.plain : mode.kind !== "open" ? line[mode.kind]
    : [kind === "address" ? "link" : kind === "path" ? "folder-open" : "search", kind === "address" ? "sky" : "dim", t("Folder or address", "폴더 또는 주소"), t("Folder name, path or repository address", "폴더 이름, 경로, 저장소 주소")] as const;
  const mono = !!text && (kind === "address" || kind === "path" || mode.kind === "clone" || mode.kind === "plain" || mode.kind === "branch");

  if (mode.kind === "many") {
    const fresh = mode.folders.filter((folder) => !isKnown(folder.path, list, os));
    const all = fresh.length > 0 && fresh.every((folder) => picked.includes(folder.path));
    return <Frame title={short(mode.path)} beside={<span class="aside">{many(mode.folders.length, "repository", "repositories", "저장소 #개")}{mode.truncated && "+"}</span>} width={500} line onSubmit={() => { if (picked.length) void addPicked(); }}>
      <div class="line-rows many scroll">{mode.folders.map((folder) => {
        const had = !!isKnown(folder.path, list, os);
        const up = parent(folder.path, os) ?? "";
        return <label key={folder.path} class={classes("row", had && "had")}><input type="checkbox" checked={had || picked.includes(folder.path)} disabled={had || !!doing}
          onChange={(e) => setPicked(e.currentTarget.checked ? [...picked, folder.path] : picked.filter((path) => path !== folder.path))} />
          <span class="cut grow">{baseName(folder.path)}{!samePath(up, mode.path, os) && <span class="where">{short(up)}</span>}</span><span class="aside">{had ? added() : onBranch(folder.branch)}</span></label>;
      })}</div>
      <Foot action={picked.length ? t(`Add ${picked.length}`, `${picked.length}개 추가`) : t("Add", "추가")} disabled={!picked.length} busy={!!doing} busyText={t("Adding…", "추가하는 중…")} leave error={error}>
        {!!fresh.length && <button type="button" class="btn quiet flush" disabled={!!doing} onClick={() => setPicked(all ? [] : fresh.map((folder) => folder.path))}>{all ? t("Select none", "모두 해제") : t("Select all", "모두 고르기")}</button>}
      </Foot>
    </Frame>;
  }
  return <Frame title={t("Add project", "프로젝트 추가")} header={false} width={500} line>
    <Line field={field} label={label} value={text} change={type} placeholder={hint} mono={mono} busy={!!doing} icon={icon(mark, doing ? "dim" : color)} items={items} onEmptyBack={back}
      after={<>
        {mode.kind === "place" && native && <button type="button" class="ib s" disabled={!!doing} aria-label={t("Browse…", "찾아보기…")} title={t("Browse…", "찾아보기…")}
          onClick={() => void browse().then((path) => { if (path) { setPlace(path); go({ kind: mode.back }, mode.back === "clone" ? source : name); } })}><Icon name="folder-open" size={15} /></button>}
        <HostChip available={available} host={host} change={changeHost} disabled={!!doing} />
      </>} />
  </Frame>;
}

export function AddProject({ mode = "open" }: { mode?: SetupMode }) {
  const ready = hosts.value.filter((h) => h.ready);
  const [hostId, selectHost] = useState(current.peek()?.hostId ?? ready[0]?.config.id ?? "");
  const host = useMemo(() => hosts.value.find((h) => h.config.id === hostId), [hosts.value, hostId]) ?? ready[0];
  if (!host) return <Frame title={t("Add project", "프로젝트 추가")} width={340} onSubmit={() => void retryLocal()}>
    <p class="note">{t("No device is connected.", "연결된 기기가 없습니다.")}</p>
    <Foot action={t("Reconnect", "다시 연결")} first="action"><button type="button" class="btn quiet flush" onClick={() => { close(); openSettings("hosts"); }}>{t("Devices", "기기 설정")}</button></Foot>
  </Frame>;
  return <Adder host={host} key={host.config.id} available={host.ready ? ready : [host, ...ready]} changeHost={selectHost} initial={mode} />;
}
