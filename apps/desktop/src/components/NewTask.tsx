// The window that starts something in a project. It has the main branch at first,
// and a branch that a task has already gets one more agent there. Any other makes
// a task. The project, where a new branch starts and who works in it are picked
// under the line.

import type { GitBranch } from "@worky/protocol";
import { useEffect, useRef, useState } from "preact/hooks";

import { LAUNCHERS } from "../lib/agents.ts";
import { inOtherCase, onRemote, ownName } from "../lib/branches.ts";
import { t } from "../lib/i18n.ts";
import { describeStart, fresh, lastStart, rememberStart, starts, takesRequest, commandOf } from "../lib/launch.ts";
import { allWorkspaces, blank, clientOf, current, filter, groups, projects, query, select, unfoldProject, workspaceKey } from "../lib/store.ts";
import { ago } from "../lib/util.ts";
import { branchError, caseProblem, messageFor } from "../lib/validation.ts";
import { AddProject } from "./AddProject.tsx";
import { Chip, close, Frame, hostDetail, Line, type LineItem } from "./Form.tsx";
import { AgentMark, Icon } from "./Icons.tsx";
import { openMenu } from "./Menu.tsx";
import { launch, StartOptions, useStart } from "./Options.tsx";
import { openPopover, popover } from "./Popover.tsx";

/** How many branches are offered while one is typed. */
const OFFERED = 6;

export function NewTask({ project }: { project?: string }) {
  const all = groups.value.flatMap((g) => g.members);
  const here = current.peek();
  const [memberId, setMemberId] = useState(() => {
    const found = all.find((m) => m.host.config.id === here?.hostId && m.project.id === here?.projectId && (!project || m.project.name === project)) ??
      all.find((m) => m.project.name === project) ?? all[0];
    return found && found.host.config.id + "/" + found.project.id;
  });
  const member = all.find((m) => m.host.config.id + "/" + m.project.id === memberId);
  const host = member?.host;
  /** Nothing until something is typed, which leaves the main branch. */
  const [typed, setBranch] = useState<string>();
  /** Nothing until it is picked. Up to then the name decides. */
  const [base, setBase] = useState<string>();
  const [branches, setBranches] = useState<GitBranch[]>();
  const start = useStart(host);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const foot = useRef<HTMLDivElement>(null);

  useEffect(() => {
    setBranches(undefined);
    if (!member?.host.ready) return;
    let live = true;
    clientOf(member.host.config.id).request("git.branches", { path: member.project.path })
      .then((result) => { if (live) setBranches(result.branches); })
      .catch((e) => { if (live) setError(messageFor(e)); });
    return () => { live = false; };
  }, [memberId, member?.host.clientId, member?.host.ready]);

  if (!member || !host) return <AddProject />;

  const repo = member.project;
  const hostId = host.config.id;
  const mainBranch = repo.worktrees.find((w) => w.main)?.branch;
  const main = mainBranch ?? "HEAD";
  const branch = typed ?? mainBranch ?? "";
  const name = branch.trim();
  const list = branches ?? [];
  const treeOf = (branch: string) => repo.worktrees.find((w) => !!branch && w.branch === branch);
  const using = treeOf(name);
  const known = !!using || list.some((b) => !b.remote && b.name === name);
  // The daemon takes the same by itself when nothing was picked, and has the new
  // branch follow it. An older one does not when it is told where to start.
  const theirs = known ? undefined : onRemote(list, name);
  const from = base ?? theirs ?? main;
  const other = known ? undefined : inOtherCase(list, name, host.os);
  const problem = error || (!host.ready ? t("The device is disconnected.", "기기와의 연결이 끊겼습니다.")
    : using ? ""
    : branches && !branches.length ? t("Make the first commit in this project first.", "프로젝트에 첫 커밋을 먼저 만드세요.")
    : other ? caseProblem(other)
    : name && branchError(name));

  // One that is only on a remote gets a local branch of the same name, which
  // starts from it and follows it. Where to start only has to be said when
  // several remotes have it.
  const local = new Set(list.filter((b) => !b.remote).map((b) => b.name));
  const offer = (b: GitBranch) => {
    const own = ownName(b);
    const age = ago(b.committedAt, Date.now());
    return { key: b.name, text: own, icon: <Icon name="git-branch" size={15} color="var(--dim)" />, aside: treeOf(own) ? t("In use", "사용 중") : b.remote ? t("Remote", "원격") + " · " + age : age,
      onPick: () => { setBranch(own); setBase(b.remote && !onRemote(list, own) ? b.name : undefined); setError(""); } };
  };
  const like = typed !== undefined && name ? list.filter((b) => {
    const own = ownName(b);
    return own !== name && own.toLowerCase().includes(name.toLowerCase()) && !(b.remote && (local.has(own) || own === "HEAD"));
  }).slice(0, OFFERED).map(offer) : [];

  const incomplete = start.value.written !== undefined && !commandOf(host, start.value)?.length;
  const submit = async () => {
    if (busy || problem || !name || incomplete) return;
    setBusy(true);
    try {
      const worktree = using ?? (await clientOf(hostId).request("worktree.create", {
        projectId: repo.id, branch: name, ...(!known && base !== undefined ? { base } : {}),
      })).worktree;
      const key = workspaceKey({ hostId, path: worktree.path });
      if (!allWorkspaces.peek().some((w) => w.key === key)) {
        const list = projects.peek()[hostId] ?? [];
        projects.value = { ...projects.peek(), [hostId]: list.map((p) => p.id === repo.id ? { ...p, worktrees: [...p.worktrees, worktree] } : p) };
      }
      unfoldProject(hostId, repo, worktree.path);
      filter.value = "all";
      query.value = "";
      const what = start.peek();
      rememberStart(host, what);
      select({ hostId, projectId: repo.id, path: worktree.path });
      close();
      // One that can be told what to do waits for that. Anything else just opens.
      if (takesRequest(host, what)) {
        starts.value = { ...starts.peek(), [key]: what };
        fresh.value = key;
        // In front of the tabs that are there already.
        if (using) blank.value = key;
        return;
      }
      const ws = allWorkspaces.peek().find((w) => w.key === key);
      if (ws) await launch(ws, what);
    } catch (e) {
      setError(messageFor(e));
      setBusy(false);
    }
  };

  const items: LineItem[] = problem && (name || error || !host.ready || branches) ? [{ key: "problem", tone: "problem", icon: <Icon name="triangle-alert" size={15} />, text: problem },
      ...(!error && other ? list.filter((b) => !b.remote && b.name === other).map(offer) : [])]
    : like.length ? [{ key: "typed", text: name, icon: <Icon name={known ? "git-branch" : "plus"} size={15} color="var(--dim)" />, aside: known ? t("Existing branch", "기존 브랜치") : theirs && from === theirs ? t("Remote branch", "원격 브랜치") : t("New branch", "새 브랜치"), onPick: () => void submit() }, ...like] : [];
  const bases = [{ label: main, checked: from === main, onPick: () => setBase(main) },
    ...list.filter((b) => b.name !== main).slice(0, 40).map((b) => ({ label: b.name, hint: b.remote ? t("Remote", "원격") : undefined, checked: b.name === from, onPick: () => setBase(b.name) }))];
  return (
    <Frame title={t("New task", "새 작업")} header={false} width={480} line="middle" busy={busy} onSubmit={() => void submit()}>
      <Line label={t("Branch", "브랜치")} mono placeholder="feat/login" value={branch} change={(v) => { setBranch(v); setError(""); }} icon={<Icon name="git-branch" size={16} color="var(--mint)" />}
        busy={busy} bad={!!problem && !!name} items={items} onEnter={() => void submit()} />
      <div class="chips" ref={foot}>
        <Chip label={t("Project", "프로젝트")} text={repo.name} icon={<Icon name="folder-git-2" size={14} color="var(--apricot)" />} disabled={busy}
          onClick={(e) => openMenu(e.currentTarget, all.map((m) => ({ label: m.project.name, hint: hostDetail(m.host), disabled: !m.host.ready, checked: m === member,
            onPick: () => { setMemberId(m.host.config.id + "/" + m.project.id); setBase(undefined); setError(""); if (m.host !== host) start.value = lastStart(m.host); else start.value = { ...start.peek(), account: undefined }; } })))} />
        {known ? <span class="chip still">{t("Existing branch", "기존 브랜치")}</span>
          : <Chip label={t("Starting point", "시작 지점")} text={t(`From ${from}`, `${from}에서`)} disabled={busy} onClick={(e) => openMenu(e.currentTarget, bases)} />}
        <Chip label={t("Agent", "에이전트")} text={describeStart(host, start.value)} icon={<AgentMark kind={LAUNCHERS.find((l) => l.id === start.value.agent)!.kind} size={14} />} disabled={busy || !host.ready}
          open={popover.value?.kind === "task"} onClick={(e) => openPopover(e.currentTarget, t("Agent", "에이전트"), () => <StartOptions host={host} projectId={repo.id} start={start} />, { at: foot.current!.closest<HTMLElement>(".dialog")!, above: true, kind: "task" })} />
        <span class="grow" />
        <button type="submit" class="btn main" disabled={busy || !name || !!problem || incomplete}>{busy ? t("Creating…", "만드는 중…") : using ? t("Open", "열기") : t("Create", "만들기")}</button>
      </div>
    </Frame>
  );
}
