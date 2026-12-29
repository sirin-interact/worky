// The dialog that makes a task, or starts something in one with other options.
// It has one size and one layout, whatever is picked in it: what an agent does
// not have stays in its place, dimmed.

import type { GitBranch } from "@worky/protocol";
import { useEffect, useMemo, useRef, useState } from "preact/hooks";

import { LAUNCHERS, shellName } from "../lib/agents.ts";
import { josa, t } from "../lib/i18n.ts";
import { installed, offered, startsWith } from "../lib/launch.ts";
import { abilities, COMMON_EFFORTS, fit, type Options } from "../lib/options.ts";
import { canRequest } from "../lib/requests.ts";
import { agentCommand, optionsFor, overrides, prefs, rememberOptions, setPref } from "../lib/preferences.ts";
import {
  allWorkspaces, clientOf, closedProjects, current, dialog, filter, groups, parallelEdits, projects, query, select, startLauncher, workspaceKey, type WorkspaceRef,
} from "../lib/store.ts";
import { ago, joinCommand, splitCommand } from "../lib/util.ts";
import { branchError, messageFor } from "../lib/validation.ts";
import { AccountPick } from "./Accounts.tsx";
import { close, Field, Frame, hostDetail, Select, Suggest } from "./Form.tsx";
import { AgentMark, Icon } from "./Icons.tsx";
import { ParallelHint } from "./QuickTask.tsx";
import { openMenu } from "./Menu.tsx";

const SHELLS = ["pwsh", "powershell", "cmd", "bash", "zsh", "fish", "nu", "sh"];

export function NewTask({ project, workspace }: { project?: string; workspace?: WorkspaceRef }) {
  const all = groups.value.flatMap((g) => g.members);
  const here = workspace ?? current.peek();
  const [memberId, setMemberId] = useState(() => {
    const found = all.find((m) => m.host.config.id === here?.hostId && m.project.id === here?.projectId && (!project || m.project.name === project)) ??
      all.find((m) => m.project.name === project) ?? all[0];
    return found && found.host.config.id + "/" + found.project.id;
  });
  const member = all.find((m) => m.host.config.id + "/" + m.project.id === memberId);
  const task = workspace && allWorkspaces.value.find((w) => w.key === workspaceKey(workspace));
  const host = member?.host;
  const hostId = host?.config.id ?? "";

  const [branch, setBranch] = useState("");
  const [base, setBase] = useState("");
  const [branches, setBranches] = useState<GitBranch[]>([]);
  const [empty, setEmpty] = useState(false);
  const usable = (id: string) => !!host && installed(host, id);
  const launchers = offered(host);
  const [wanted, setAgent] = useState(prefs.peek().launcher);
  const agent = [wanted, ...LAUNCHERS.map((l) => l.id)].find((id) => usable(id)) ?? "shell";
  const [options, setOptions] = useState<Options>(() => (host ? optionsFor(host, agent) : {}));
  const [typing, setTyping] = useState(false);
  const [lowered, setLowered] = useState<{ from: string; to: string }>();
  const [shell, setShell] = useState("");
  const [account, setAccount] = useState<string>();
  const [edited, setEdited] = useState<string | null>(null);
  const [request, setRequest] = useState("");
  const submitted = useRef(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    setBranches([]);
    setEmpty(false);
    if (!member?.host.ready || workspace) return;
    let live = true;
    clientOf(member.host.config.id).request("git.branches", { path: member.project.path })
      .then((result) => { if (live) { setBranches(result.branches); setEmpty(!result.branches.length); } })
      .catch((e) => { if (live) setError(messageFor(e)); });
    return () => { live = false; };
  }, [member?.project.id, member?.host.clientId, member?.host.ready]);

  const able = abilities(agent, host?.info?.models, options.model);
  const command = useMemo(() => {
    if (!host) return [];
    if (agent === "shell") return shell ? [shell] : agentCommand(host, "shell", {});
    return agentCommand(host, agent, options);
  }, [host, agent, shell, options]);

  if (!member || !host) return (
    <Frame title={t("New task", "새 작업")} action={t("Add project", "프로젝트 추가")} onSubmit={() => (dialog.value = { kind: "project" })}>
      <p>{t("Add a project first.", "먼저 프로젝트를 추가하세요.")}</p>
    </Frame>
  );

  const repo = member.project;
  const name = branch.trim();
  const known = branches.find((b) => !b.remote && b.name === name);
  const main = repo.worktrees.find((w) => w.main)?.branch ?? "HEAD";
  const prompt = request.trim();
  const parallel = account ? undefined : parallelEdits(host, prompt);
  const accepts = edited === null && canRequest(host, agent, command, !!overrides(hostId)[agent]);
  const problem = prompt && !accepts ? t("Use a built-in agent or clear the request.", "기본 에이전트를 선택하거나 요청을 비우세요.")
    : workspace && !task ? t("This task is no longer available.", "이 작업을 더 이상 사용할 수 없습니다.")
    : !host.ready ? t("The device is disconnected.", "기기와의 연결이 끊겼습니다.")
    : workspace ? ""
    : empty ? t("Make the first commit in this project first.", "프로젝트에 첫 커밋을 먼저 만드세요.")
    : name && (branchError(name) || (repo.worktrees.some((w) => w.branch === name) ? t("Another task uses this branch.", "다른 작업에서 사용 중인 브랜치입니다.") : ""));

  // Branches nobody works on yet. One that is only on a remote gets a local
  // branch of the same name, which starts from it and follows it.
  const local = new Set(branches.filter((b) => !b.remote).map((b) => b.name));
  const suggested = branches.flatMap((b) => {
    const name = b.remote ? b.name.slice(b.name.indexOf("/") + 1) : b.name;
    if (repo.worktrees.some((w) => w.branch === name) || (b.remote && (local.has(name) || name === "HEAD"))) return [];
    const age = ago(b.committedAt, Date.now());
    return [{ value: name, hint: b.remote ? t("Remote", "원격") + " · " + age : age, icon: <Icon name="git-branch" size={14} color="var(--dim)" />, onPick: () => setBase(b.remote ? b.name : "") }];
  });

  const change = (next: Options) => {
    const result = fit(next, abilities(agent, host.info?.models, next.model));
    setOptions(result.options);
    setLowered(result.lowered);
    setEdited(null);
  };
  const pickAgent = (id: string) => {
    setAgent(id);
    setAccount(undefined);
    setOptions(optionsFor(host, id));
    setLowered(undefined);
    setTyping(false);
    setEdited(null);
  };

  const submit = async () => {
    if (submitted.current || busy || problem || (!workspace && !name)) return;
    const run = edited === null ? command : splitCommand(edited);
    if (edited !== null && !run?.length) return setError(t("Enter a command.", "명령을 입력하세요."));
    submitted.current = true;
    setBusy(true);
    setPref("launcher", agent);
    if (agent !== "shell") rememberOptions(hostId, agent, options);
    if (task) {
      if (await startLauncher(task, agent, "main", run, prompt, account)) close();
      else { submitted.current = false; setBusy(false); }
      return;
    }
    setError("");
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
      select({ hostId, projectId: repo.id, path: worktree.path });
      close();
      const ws = allWorkspaces.peek().find((w) => w.key === key);
      if (ws) await startLauncher(ws, agent, "main", run, prompt, account);
    } catch (e) {
      submitted.current = false;
      setError(messageFor(e));
      setBusy(false);
    }
  };

  const model = able.models.find((m) => m.id === options.model);
  const modelItems = [
    { label: t("Default model", "기본 모델"), checked: !options.model, onPick: () => change({ ...options, model: undefined }) },
    ...able.models.map((m) => ({ label: m.name, hint: m.efforts.length ? t(`Up to ${m.efforts.at(-1)}`, `${m.efforts.at(-1)}까지`) : undefined,
      checked: m.id === options.model, onPick: () => change({ ...options, model: m.id }) })),
    null,
    { label: t("Enter a model name", "모델 이름 직접 입력"), onPick: () => setTyping(true) },
  ];
  const shells = SHELLS.filter((id) => host.info?.programs[id]);
  const shellItems = [{ label: t("Default shell", "기본 셸"), checked: !shell, onPick: () => { setShell(""); setEdited(null); } },
    ...shells.map((id) => ({ label: shellName(id), checked: shell === id, onPick: () => { setShell(id); setEdited(null); } }))];
  const efforts = able.efforts.length ? able.efforts : COMMON_EFFORTS;
  const effort = options.ultracode ? "xhigh" : options.effort;
  const line = edited ?? joinCommand(command ?? [startsWith(host, "shell") || t("Default shell", "기본 셸")]);
  const say = error || (name || workspace || empty || !host.ready ? problem : "");
  const baseItems = [{ label: main, checked: !base, onPick: () => setBase("") },
    ...branches.filter((b) => b.name !== main).slice(0, 40).map((b) => ({ label: b.name, hint: b.remote ? t("Remote", "원격") : undefined, checked: b.name === base, onPick: () => setBase(b.name) }))];

  return (
    <Frame title={workspace ? t("Start in this task", "이 작업에서 시작") : t("New task", "새 작업")} size="task"
      action={workspace ? t("Start", "시작") : t("Create", "만들기")} busy={busy} busyText={t("Creating…", "만드는 중…")}
      disabled={!!problem || (!workspace && !name)} onSubmit={() => void submit()}
      footer={say ? <span class="task-problem" role="alert">{say}</span>
        : edited === null ? <button type="button" class="task-command" title={t("Edit the command", "명령 직접 수정")} disabled={agent === "shell" && !command} onClick={() => setEdited(line)}>
          <code class="mono cut">{line}</code><Icon name="pencil" size={13} /></button>
        : <input class="task-command mono" aria-label={t("Command", "실행 명령")} value={edited} spellcheck={false} ref={(el) => { if (el && document.activeElement !== el && !el.dataset.met) { el.dataset.met = "1"; el.focus(); } }}
          onInput={(e) => setEdited(e.currentTarget.value)} onKeyDown={(e) => { if (e.key === "Escape") { e.preventDefault(); setEdited(null); } }} />}>
      <div class="pair">
        <Field label={t("Project", "프로젝트")}>
          <Select label={t("Project", "프로젝트")} value={repo.name} disabled={!!workspace} icon={<Icon name="folder-git-2" color="var(--apricot)" />}
            aside={all.some((m) => m.host !== host) ? hostDetail(host) : undefined}
            items={all.map((m) => ({ label: m.project.name, hint: hostDetail(m.host), disabled: !m.host.ready, checked: m === member,
              onPick: () => { setMemberId(m.host.config.id + "/" + m.project.id); setBase(""); setError(""); setAccount(undefined); setOptions(optionsFor(m.host, agent)); } }))} />
        </Field>
        <Field label={t("Branch", "브랜치")} aside={workspace ? undefined : known ? <span class="base">{t("Existing", "기존 브랜치")}</span>
          : <button type="button" class="base" title={t("Starting point", "시작 지점")} onClick={(e) => openMenu(e.currentTarget, baseItems)}>
            <span>{t("From ", "")}</span><span class="cut">{base || main}</span><span>{t("", "에서 분기")}</span><Icon name="chevron-down" size={12} /></button>}>
          {workspace ? <div class="box"><Icon name="git-branch" color="var(--mint)" /><span class="cut">{task?.branch}</span></div> :
            <Suggest first label={t("Branch", "브랜치")} value={branch} change={(v) => { setBranch(v); setError(""); }} icon={<Icon name="git-branch" color="var(--mint)" />} placeholder="feat/login" bad={!!name && !!problem}
              fresh={{ hint: t("New branch", "새 브랜치"), icon: <Icon name="plus" size={14} color="var(--dim)" /> }} options={suggested} />}
        </Field>
      </div>
      <Field label={t("Agent", "에이전트")} aside={<AccountPick host={host} agent={agent} projectId={repo.id} value={account} change={setAccount} />}>
        <div class="tiles" style={{ gridTemplateColumns: `repeat(${launchers.length}, minmax(0, 1fr))` }}>{launchers.map((l) => (
          <button key={l.id} type="button" class="tile" aria-pressed={agent === l.id} disabled={!usable(l.id)} title={usable(l.id) ? undefined : t("Not installed", "설치되지 않음")}
            aria-label={l.label} onClick={() => pickAgent(l.id)}><AgentMark kind={l.kind} size={15} />{launchers.length > 4 ? l.label.replace(/ (Code|CLI)$/, "") : l.label}</button>
        ))}</div>
      </Field>
      <div class="pair">
        {agent === "shell"
          ? <Field label={t("Shell", "셸")}><Select label={t("Shell", "셸")} value={shell ? shellName(shell) : t("Default shell", "기본 셸")} items={shellItems} /></Field>
          : <Field label={t("Model", "모델")}>
            {typing ? <label class="box"><input aria-label={t("Model", "모델")} value={options.model ?? ""} placeholder={t("Default model", "기본 모델")} spellcheck={false} ref={(el) => { if (el && !el.dataset.met) { el.dataset.met = "1"; el.focus(); } }}
              onInput={(e) => change({ ...options, model: e.currentTarget.value.trim() || undefined })}
              onKeyDown={(e) => { if (e.key === "Escape") { e.preventDefault(); setTyping(false); } }} />
              <button type="button" class="ib s" aria-label={t("Back to the list", "목록에서 고르기")} onClick={() => setTyping(false)}><Icon name="chevrons-up-down" size={14} /></button></label>
              : <Select label={t("Model", "모델")} value={model?.name ?? options.model ?? t("Default model", "기본 모델")} items={modelItems} />}
          </Field>}
        <Field label={t("Mode", "모드")}>
          <div class="tiles two">
            <button type="button" class="tile" aria-pressed={!!options.fast} disabled={!able.fast} title={agent === "claude" && able.fast ? t("Uses credits outside your plan", "요금제와 별도로 크레딧을 씁니다") : undefined}
              onClick={() => change({ ...options, fast: !options.fast || undefined })}>Fast</button>
            <button type="button" class="tile" aria-pressed={!!options.ultracode} disabled={!able.ultracode}
              onClick={() => change({ ...options, ultracode: !options.ultracode || undefined })}>Ultracode</button>
          </div>
        </Field>
      </div>
      <Field label="Effort" aside={lowered && <span class="lowered" role="status">{t(`${lowered.from} isn't available, so it's now ${lowered.to}`, `${josa(lowered.from, "을", "를")} 지원하지 않아 ${josa(lowered.to, "으로", "로")} 바꿨습니다`)}</span>}>
        <div class="pick" role="radiogroup" aria-label="Effort">{efforts.map((step) => (
          <button key={step} type="button" role="radio" aria-checked={effort === step} disabled={!able.efforts.length}
            onClick={() => change({ ...options, ultracode: undefined, effort: effort === step && !options.ultracode ? undefined : step })}>{step}</button>
        ))}</div>
      </Field>
      {(!!host.taskAgents?.length || request) && <Field label={t("Request", "작업 요청")} aside={<span>{t("Optional", "선택")}</span>}>
        <textarea class="box" rows={3} value={request} aria-label={t("Request", "작업 요청")} data-first={workspace && accepts ? "" : undefined}
          disabled={!accepts && !request}
          placeholder={accepts ? t("Describe the change, or leave blank to open a terminal", "요청을 입력하거나 비워 두고 터미널만 열 수 있어요")
            : t("Choose a supported agent to send a request", "요청을 보내려면 지원하는 에이전트를 선택하세요")}
          onInput={(e) => setRequest(e.currentTarget.value)}
          onKeyDown={(e) => {
            if (e.key !== "Enter" || e.shiftKey || e.isComposing || e.keyCode === 229) return;
            e.preventDefault();
            if (!e.repeat && prompt) void submit();
          }} />
        {accepts && parallel && <ParallelHint count={parallel.length} />}
      </Field>}
    </Frame>
  );
}
