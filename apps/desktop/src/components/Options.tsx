// What an agent is started with, as one small list: which one, its model, how
// hard it thinks, and the command that comes of it. It has one size, whatever
// is picked in it: what an agent does not have stays in its place, dimmed.

import { useSignal, type Signal } from "@preact/signals";
import { useEffect, useMemo, useRef, useState } from "preact/hooks";

import { modelName, shellName } from "../lib/agents.ts";
import { josa, t } from "../lib/i18n.ts";
import { commandOf, installed, lastStart, lineOf, offered, rememberStart, shortName, startOf, takesRequest, type Start } from "../lib/launch.ts";
import type { Pane } from "../lib/layout.ts";
import { abilities, COMMON_EFFORTS, fit, inEffect, type Options } from "../lib/options.ts";
import { report, startLauncher, type Host, type Workspace } from "../lib/store.ts";
import { classes } from "../lib/util.ts";
import { AccountPick } from "./Accounts.tsx";
import { AgentMark, Icon } from "./Icons.tsx";
import { closePopover, openPopover } from "./Popover.tsx";
import { Switch } from "./SettingControls.tsx";

const SHELLS = ["pwsh", "powershell", "cmd", "bash", "zsh", "fish", "nu", "sh"];
/** The most rows that are in sight at once. Half a one tells that there are more. */
const ROWS = 10.5;

/** Up and down lead from line to line, left and right along one. */
function step(event: KeyboardEvent & { currentTarget: HTMLElement }) {
  const across = event.key === "ArrowLeft" || event.key === "ArrowRight";
  if (!across && event.key !== "ArrowUp" && event.key !== "ArrowDown" || event.target instanceof HTMLInputElement && across) return;
  const able = (line: Element) => (line.matches("button, input") ? [line] : [...line.querySelectorAll("button, input")]).filter((el) => !(el as HTMLButtonElement).disabled) as HTMLElement[];
  const lines = [...event.currentTarget.querySelectorAll("[data-line]")].filter((line) => able(line).length);
  const at = lines.findIndex((line) => line.contains(event.target as Node));
  if (at < 0) return;
  event.preventDefault();
  const by = event.key === "ArrowRight" || event.key === "ArrowDown" ? 1 : -1;
  if (across) {
    const row = able(lines[at]!);
    row[(row.indexOf(event.target as HTMLElement) + by + row.length) % row.length]!.focus();
    return;
  }
  const next = able(lines[(at + by + lines.length) % lines.length]!);
  (next.find((el) => el.getAttribute("aria-checked") === "true") ?? next[0]!).focus();
}

/** With `pick` there is a button that starts what is picked. */
export function StartOptions({ host, projectId, start, pick }: { host: Host; projectId: string; start: Signal<Start>; pick?: () => void }) {
  const { agent, options, shell, account, written } = start.value;
  const [typing, setTyping] = useState(false);
  const [lowered, setLowered] = useState<{ from: string; to: string }>();
  const line = useRef<HTMLInputElement>(null);
  const launchers = offered(host);
  const models = host.info?.models;
  // What is not picked is as the agent's own settings have it.
  const real = inEffect(agent, options, host.info);
  const own = inEffect(agent, {}, host.info).model;
  const able = abilities(agent, models, real.model);
  const shells = SHELLS.filter((id) => host.info?.programs[id]);
  // As many as the longest of the lists has, so that nothing moves away from under the pointer.
  const rows = useMemo(() => Math.min(ROWS, Math.max(shells.length + 1, ...launchers.filter((l) => l.id !== "shell" && installed(host, l.id)).map((l) => abilities(l.id, models).models.length + 2))), [host.config.id, models]);

  const set = (next: Partial<Start>) => { start.value = { ...start.peek(), written: undefined, ...next }; };
  const change = (next: Options) => {
    const result = fit(next, abilities(agent, models, next.model ?? own));
    set({ options: result.options });
    setLowered(result.lowered);
  };
  const pickAgent = (id: string) => {
    if (id === agent) return set({});
    start.value = startOf(host, id);
    setLowered(undefined);
    setTyping(false);
  };
  const settle = () => pick ? pick() : closePopover();
  const ready = commandOf(host, start.value)?.length !== 0;
  const row = (key: string, name: string, on: boolean, choose: () => void, aside?: string) => <button key={key} type="button" data-line data-first={on || undefined} class={classes("row", on && "on")} tabIndex={on ? 0 : -1}
    role="radio" aria-checked={on} onClick={() => { choose(); setTyping(false); }} onDblClick={() => pick?.()}
    onKeyDown={(e) => { if (e.key === "Enter" && on && pick) { e.preventDefault(); pick(); } }}><span class="cut grow">{name}</span>{aside && <span class="aside cut" aria-hidden={key ? true : undefined}>{aside}</span>}{on && <Icon name="check" size={14} color="var(--muted)" />}</button>;
  const known = !options.model || able.models.some((m) => m.id === options.model);
  const naming = typing || !able.models.length || !known;
  const efforts = able.efforts.length ? able.efforts : COMMON_EFFORTS;
  const effort = options.ultracode ? "xhigh" : real.effort;
  const fixed = agent === "shell" && !commandOf(host, start.value);

  return <div class="start-options" onKeyDown={step}>
    <div class="pick" data-line role="radiogroup" aria-label={t("Agent", "에이전트")}>{launchers.map((l) => {
      const there = installed(host, l.id);
      return <button key={l.id} type="button" role="radio" aria-checked={agent === l.id} aria-label={l.label} tabIndex={agent === l.id ? 0 : -1} disabled={!there} title={there ? undefined : t("Not installed", "설치되지 않음")}
        onClick={() => pickAgent(l.id)}><AgentMark kind={l.kind} size={14} />{shortName(l.label)}</button>;
    })}</div>
    <div class="rule" />
    <div class="models scroll" role="radiogroup" aria-label={agent === "shell" ? t("Shell", "셸") : t("Model", "모델")} style={{ height: rows * 28 + "px" }}>
      {agent === "shell" ? <>
        {row("", t("Default shell", "기본 셸"), !shell, () => set({ shell: undefined }))}
        {shells.map((id) => row(id, shellName(id), shell === id, () => set({ shell: id })))}
      </> : <>
        {row("", t("Default model", "기본 모델"), !options.model, () => change({ ...options, model: undefined }), own && modelName(own, able.models))}
        {able.models.map((m) => row(m.id, m.name, m.id === options.model, () => change({ ...options, model: m.id }), agent === "claude" && !m.id.startsWith("claude-") ? t("Latest", "최신") : undefined))}
        {naming ? <label class="row naming" data-line><input class="mono" aria-label={t("Model name", "모델 이름")} placeholder={t("Model name", "모델 이름")} value={known && able.models.length ? "" : options.model ?? ""} spellcheck={false} autoComplete="off"
          ref={(el) => { if (el && typing && !el.dataset.met) { el.dataset.met = "1"; el.focus(); } }}
          onInput={(e) => change({ ...options, model: e.currentTarget.value.trim() || undefined })}
          onKeyDown={(e) => { if (e.key === "Enter" && !e.isComposing) { e.preventDefault(); settle(); } }} /></label>
          : <button type="button" data-line class="row dim" tabIndex={-1} onClick={() => setTyping(true)}>{t("Enter a model name…", "모델 이름 입력…")}</button>}
      </>}
    </div>
    <div class="rule" />
    <div class="set" data-line><div class="pick" role="radiogroup" aria-label="Effort">{efforts.map((name, i) => (
      <button key={name} type="button" role="radio" aria-checked={effort === name} aria-label={name} tabIndex={effort ? effort === name ? 0 : -1 : i ? -1 : 0} disabled={!able.efforts.length}
        onClick={() => change({ ...options, ultracode: undefined, effort: options.effort === name && !options.ultracode ? undefined : name })}>{name === "medium" ? "med" : name}</button>
    ))}</div></div>
    <div class="set" data-line>
      <span class={classes("grow", !able.fast && "off")} title={agent === "claude" && able.fast ? t("Uses credits outside your plan", "요금제와 별도로 크레딧을 씁니다") : undefined}>Fast</span>
      <Switch label="Fast" value={!!options.fast} disabled={!able.fast} onChange={(on) => change({ ...options, fast: on || undefined })} />
      <span class={classes("grow second", !able.ultracode && "off")}>Ultracode</span>
      <Switch label="Ultracode" value={!!options.ultracode} disabled={!able.ultracode} onChange={(on) => change({ ...options, ultracode: on || undefined })} />
    </div>
    <div class="rule" />
    <AccountPick host={host} agent={agent} projectId={projectId} value={account} change={(id) => set({ account: id })} />
    {written !== undefined ? <label class="set own" data-line><input ref={line} class="mono" data-escape aria-label={t("Command", "실행 명령")} value={written} spellcheck={false} autoComplete="off"
      onInput={(e) => { start.value = { ...start.peek(), written: e.currentTarget.value }; }}
      onKeyDown={(e) => {
        if (e.isComposing) return;
        if (e.key === "Enter") { e.preventDefault(); if (commandOf(host, start.peek())?.length) settle(); }
        if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); set({}); }
      }} /></label>
      : lowered ? <div class="set own"><span class="warned cut" role="status">{t(`${lowered.from} isn't available, so it's now ${lowered.to}`, `${josa(lowered.from, "을", "를")} 지원하지 않아 ${josa(lowered.to, "으로", "로")} 바꿨습니다`)}</span></div>
      : <button type="button" class="set own" data-line disabled={fixed} title={t("Edit the command", "명령 직접 수정")} aria-label={t("Edit the command", "명령 직접 수정")}
        onClick={() => { start.value = { ...start.peek(), written: lineOf(host, start.peek()) }; requestAnimationFrame(() => line.current?.focus()); }}><code class="mono cut">{lineOf(host, start.value)}</code>{!fixed && <Icon name="pencil" size={13} />}</button>}
    {pick && <div class="set go" data-line><span class="grow" /><button type="button" class="btn main s" disabled={!ready} onClick={pick}>{t("Open", "열기")}</button></div>}
  </div>;
}

/** What is picked for a start, at first what was started last. What the device
 * turns out not to have is given up. */
export function useStart(host?: Host, first?: Start): Signal<Start> {
  const start = useSignal<Start>(first ?? (host ? lastStart(host) : { agent: "shell", options: {} }));
  useEffect(() => { if (host && !installed(host, start.peek().agent)) start.value = lastStart(host); }, [host?.info]);
  return start;
}

/** Starts what is picked, with something to do if there is any. */
export async function launch(ws: Workspace, start: Start, request = "", target: Pane = "main", files: string[] = []): Promise<boolean> {
  const command = commandOf(ws.host, start);
  if (start.written !== undefined && !command?.length) { report(t("Enter a command.", "명령을 입력하세요.")); return false; }
  if ((request || files.length) && !takesRequest(ws.host, start)) { report(t("This one can't be started with a request.", "요청을 보낼 수 없는 에이전트입니다.")); return false; }
  rememberStart(ws.host, start);
  return startLauncher(ws, start.agent, target, command, request, start.account, true, files);
}

function Launch({ ws, target }: { ws: Workspace; target: Pane }) {
  const start = useStart(ws.host);
  return <StartOptions host={ws.host} projectId={ws.projectId} start={start} pick={() => {
    closePopover(false);
    void launch(ws, start.peek(), "", target);
  }} />;
}

/** Opens an agent with other options, from a list under a button. */
export function openLaunch(ws: Workspace, trigger: HTMLElement, target: Pane = "main"): void {
  openPopover(trigger, t("Open with options", "옵션 바꿔서 열기"), () => <Launch ws={ws} target={target} />);
}
