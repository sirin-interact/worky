// The agents on each device: how they are started, and whether Worky shows
// how much of their limits is used.

import { useEffect, useRef, useState } from "preact/hooks";

import type { Launcher } from "../lib/agents.ts";
import { t } from "../lib/i18n.ts";
import { detected, offered } from "../lib/launch.ts";
import { agentTarget, configure, launcherCommand, openSettings, overrides, setShowsUsage, showsUsage } from "../lib/preferences.ts";
import { now, readPrograms, report, say, sleepAfter, supports, type Host } from "../lib/store.ts";
import { canIntegrateClaude, remaining } from "../lib/usage.ts";
import { HINT, providers, readings, refreshUsage } from "../lib/usageFeed.ts";
import { ago } from "../lib/util.ts";
import { AccountSettings } from "./Accounts.tsx";
import { AgentMark, Icon } from "./Icons.tsx";
import { Copy, Row, Section, Switch, Toggle, useSettingsHost } from "./SettingControls.tsx";

export function CommandField({ host, id, label, placeholder }: { host: Host; id: string; label: string; placeholder: string }) {
  const saved = overrides(host.config.id)[id] ?? "";
  const [command, set] = useState(saved);
  useEffect(() => { if (command.trim() !== saved) set(saved); }, [saved]);
  return <label class="box s setting-input"><input aria-label={label} class="mono" placeholder={placeholder} spellcheck={false} value={command}
    onInput={(e) => { set(e.currentTarget.value); configure(host.config.id, id, e.currentTarget.value); }} /></label>;
}

function Agent({ launcher, host }: { launcher: Launcher; host: Host }) {
  const provider = launcher.id;
  const known = providers.find((p) => p === provider);
  const [open, setOpen] = useState(false);
  const entry = useRef<HTMLDivElement>(null);
  const target = agentTarget.value;
  const id = host.config.id;
  useEffect(() => {
    if (target?.provider !== provider || target.hostId !== id) return;
    setOpen(true);
    const frame = requestAnimationFrame(() => entry.current?.scrollIntoView({ block: "nearest" }));
    return () => cancelAnimationFrame(frame);
  }, [target, id, provider]);
  const found = host.info?.programs[provider];
  const custom = overrides(id)[provider];
  const feed = known && readings.value[id]?.[known];
  const rows = (feed?.rows ?? []).filter((row) => !row.resetsAt || row.resetsAt > now.value);
  const fits = provider !== "claude" || canIntegrateClaude(launcherCommand(id, "claude"));
  const possible = fits && detected(host, provider);
  const linked = possible && showsUsage(id, provider);
  const able = !known ? false : provider === "claude" ? !!host.info?.claudeStatusLine : provider === "codex" || provider === "agy" ? supports(host, `usage.${provider}`) : true;
  const link = (on: boolean) => { setShowsUsage(id, provider, on); void refreshUsage(host, provider === "gemini" ? "import" : "refresh"); };
  return <div ref={entry} class="agent-entry">
    <button type="button" class="setting-row entry" aria-expanded={open} onClick={() => setOpen(!open)}>
      <span class="setting-icon"><AgentMark kind={launcher.kind} size={18} /></span>
      <span class="setting-name"><span class="cut">{launcher.label}</span><small class="cut">{custom || found || (host.info ? t("Not installed", "설치되지 않음") : "")}</small></span>
      {!!rows.length && <span class="state-text num">{rows.map((r) => `${r.label} ${r.percent}%`).join(" · ")}</span>}
      <Icon name={open ? "chevron-down" : "chevron-right"} color="var(--dim)" />
    </button>
    {open && <div class="agent-more">
      <Row title={t("Command", "실행 명령")}><CommandField host={host} id={provider} label={t(`${launcher.label} command`, `${launcher.label} 실행 명령`)} placeholder={provider} /></Row>
      {able && <Row title={t("Show usage", "사용량 표시")} detail={feed?.error && linked ? <span class="warned">{feed.error}</span>
        : rows.length ? rows.map((r) => `${r.label} ${r.percent}% · ${t("resets in", "초기화까지")} ${remaining(r, now.value)}`).join(", ") + (feed?.at ? " · " + ago(new Date(feed.at).toISOString(), now.value) : "")
        : !fits ? t("Only with the claude program itself", "claude 실행 파일에서만 됨") : linked && known ? HINT[known]?.() : undefined}>
        <Switch label={t(`Show ${launcher.label}'s usage`, `${launcher.label} 사용량 표시`)} value={linked} disabled={!possible} onChange={link} /></Row>}
      {provider === "claude" && host.info?.sleepAfter !== undefined && <Row title={t("Sleep after 30 idle minutes", "30분 쉬면 재우기")}>
        <Switch label={t("Put an idle Claude Code to sleep", "쉬는 Claude Code 재우기")} title={t("Gives its memory back. It wakes with its conversation when you open it.", "메모리를 돌려줍니다. 탭을 열면 하던 대화로 깨어납니다.")}
          value={host.info.sleepAfter > 0} onChange={(on) => void sleepAfter(id, on ? 30 : 0)} /></Row>}
      {provider === "claude" && host.info?.claudeStatusLine && linked && <Row title={t("Status line for other sessions", "다른 세션에 쓸 상태 표시줄 명령")}><Copy text={host.info.claudeStatusLine} label={t("Copy", "복사")} /></Row>}
    </div>}
  </div>;
}

export function AgentSettings() {
  const [host, chooser] = useSettingsHost(agentTarget.value);
  const [busy, setBusy] = useState(false);
  useEffect(() => { if (host) void refreshUsage(host); }, [host?.clientId]);
  const scan = async (h: Host) => {
    setBusy(true);
    try { await readPrograms(h.config.id); await refreshUsage(h, "refresh"); say(t("Checked", "다시 확인했습니다")); }
    catch (e) { report(e); } finally { setBusy(false); }
  };
  return <>
    <Section title={t("Agents", "에이전트")} action={<>{chooser}{host && <button type="button" class="ib" disabled={busy} aria-label={t("Look again", "다시 확인")} title={t("Look again", "다시 확인")} onClick={() => void scan(host)}><Icon name="refresh-cw" size={15} /></button>}</>}>
      {host ? offered(host).filter((l) => l.id !== "shell").map((l) => <Agent host={host} key={host.config.id + l.id} launcher={l} />)
        : <Row title={t("No device is connected", "연결된 기기가 없습니다")}><button type="button" class="btn line s" onClick={() => openSettings("hosts")}>{t("Devices", "기기 설정")}</button></Row>}
    </Section>
    <AccountSettings host={host} />
    <Section title={t("Sidebar", "사이드바")}><Toggle field="showUsage" title={t("Usage at the bottom", "아래에 사용량 표시")} /></Section>
  </>;
}
