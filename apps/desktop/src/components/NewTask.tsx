// The window that makes a task. Only its branch is typed. The project, where the
// branch starts and who works in it are picked under the line.

import type { GitBranch } from "@worky/protocol";
import { useEffect, useRef, useState } from "preact/hooks";

import { LAUNCHERS } from "../lib/agents.ts";
import { t } from "../lib/i18n.ts";
import { describeStart, fresh, lastStart, rememberStart, starts, takesRequest, commandOf } from "../lib/launch.ts";
import { allWorkspaces, clientOf, closedProjects, current, filter, groups, projects, query, select, workspaceKey } from "../lib/store.ts";
import { ago } from "../lib/util.ts";
import { branchError, messageFor } from "../lib/validation.ts";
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
  const [branch, setBranch] = useState("");
  const [base, setBase] = useState("");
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
  const name = branch.trim();
  const list = branches ?? [];
  const known = list.find((b) => !b.remote && b.name === name);
  const main = repo.worktrees.find((w) => w.main)?.branch ?? "HEAD";
  const taken = (branch: string) => repo.worktrees.some((w) => w.branch === branch);
  const problem = error || (!host.ready ? t("The device is disconnected.", "기기와의 연결이 끊겼습니다.")
    : branches && !branches.length ? t("Make the first commit in this project first.", "프로젝트에 첫 커밋을 먼저 만드세요.")
    : name && (branchError(name) || (taken(name) ? t("Another task uses this branch.", "다른 작업에서 사용 중인 브랜치입니다.") : "")));

  // Branches nobody works on yet. One that is only on a remote gets a local
  // branch of the same name, which starts from it and follows it.
  const local = new Set(list.filter((b) => !b.remote).map((b) => b.name));
  const like = name ? list.flatMap((b) => {
    const own = b.remote ? b.name.slice(b.name.indexOf("/") + 1) : b.name;
    if (own === name || !own.toLowerCase().includes(name.toLowerCase()) || taken(own) || b.remote && (local.has(own) || own === "HEAD")) return [];
    const age = ago(b.committedAt, Date.now());
    return [{ key: b.name, text: own, icon: <Icon name="git-branch" size={15} color="var(--dim)" />, aside: b.remote ? t("Remote", "원격") + " · " + age : age,
      onPick: () => { setBranch(own); setBase(b.remote ? b.name : ""); setError(""); } }];
  }).slice(0, OFFERED) : [];

  const incomplete = start.value.written !== undefined && !commandOf(host, start.value)?.length;
  const submit = async () => {
    if (busy || problem || !name || incomplete) return;
    setBusy(true);
    try {
      const { worktree } = await clientOf(hostId).request("worktree.create", {
        projectId: repo.id, branch: name, ...(!known && base ? { base } : {}),
      });
      const key = workspaceKey({ hostId, path: worktree.path });
      if (!allWorkspaces.peek().some((w) => w.key === key)) {
        const list = projects.peek()[hostId] ?? [];
        projects.value = { ...projects.peek(), [hostId]: list.map((p) => p.id === repo.id ? { ...p, worktrees: [...p.worktrees, worktree] } : p) };
      }
      closedProjects.value = { ...closedProjects.peek(), [repo.name]: false };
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
        return;
      }
      const ws = allWorkspaces.peek().find((w) => w.key === key);
      if (ws) await launch(ws, what);
    } catch (e) {
      setError(messageFor(e));
      setBusy(false);
    }
  };

  const items: LineItem[] = problem && (name || error || !host.ready || branches) ? [{ key: "problem", tone: "problem", icon: <Icon name="triangle-alert" size={15} />, text: problem }]
    : like.length ? [{ key: "typed", text: name, icon: <Icon name={known ? "git-branch" : "plus"} size={15} color="var(--dim)" />, aside: known ? t("Existing branch", "기존 브랜치") : t("New branch", "새 브랜치"), onPick: () => void submit() }, ...like] : [];
  const bases = [{ label: main, checked: !base, onPick: () => setBase("") },
    ...list.filter((b) => b.name !== main).slice(0, 40).map((b) => ({ label: b.name, hint: b.remote ? t("Remote", "원격") : undefined, checked: b.name === base, onPick: () => setBase(b.name) }))];
  return (
    <Frame title={t("New task", "새 작업")} header={false} width={480} line="middle" busy={busy} onSubmit={() => void submit()}>
      <Line label={t("Branch", "브랜치")} mono placeholder="feat/login" value={branch} change={(v) => { setBranch(v); setError(""); }} icon={<Icon name="git-branch" size={16} color="var(--mint)" />}
        busy={busy} bad={!!problem && !!name} items={items} onEnter={() => void submit()} />
      <div class="chips" ref={foot}>
        <Chip label={t("Project", "프로젝트")} text={repo.name} icon={<Icon name="folder-git-2" size={14} color="var(--apricot)" />} disabled={busy}
          onClick={(e) => openMenu(e.currentTarget, all.map((m) => ({ label: m.project.name, hint: hostDetail(m.host), disabled: !m.host.ready, checked: m === member,
            onPick: () => { setMemberId(m.host.config.id + "/" + m.project.id); setBase(""); setError(""); if (m.host !== host) start.value = lastStart(m.host); else start.value = { ...start.peek(), account: undefined }; } })))} />
        {known ? <span class="chip still">{t("Existing branch", "기존 브랜치")}</span>
          : <Chip label={t("Starting point", "시작 지점")} text={t(`From ${base || main}`, `${base || main}에서`)} disabled={busy} onClick={(e) => openMenu(e.currentTarget, bases)} />}
        <Chip label={t("Agent", "에이전트")} text={describeStart(host, start.value)} icon={<AgentMark kind={LAUNCHERS.find((l) => l.id === start.value.agent)!.kind} size={14} />} disabled={busy || !host.ready}
          open={popover.value?.kind === "task"} onClick={(e) => openPopover(e.currentTarget, t("Agent", "에이전트"), () => <StartOptions host={host} projectId={repo.id} start={start} />, { at: foot.current!.closest<HTMLElement>(".dialog")!, above: true, kind: "task" })} />
        <span class="grow" />
        <button type="submit" class="btn main" disabled={busy || !name || !!problem || incomplete}>{busy ? t("Creating…", "만드는 중…") : t("Create", "만들기")}</button>
      </div>
    </Frame>
  );
}
