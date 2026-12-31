// What stands under the input: what the agent may do without asking, and its
// model. Each opens a menu that changes it, where the agent can be told to from
// here. How full its context is stands there too, see AgentContext.

import type { AgentMode, AgentStatus } from "@worky/protocol";
import { useRef } from "preact/hooks";

import { modelName } from "../lib/agents.ts";
import { modeLook, type Sign } from "../lib/agentWords.ts";
import { t } from "../lib/i18n.ts";
import { abilities, CLAUDE_VERSIONS, fit, NEWEST, type Told } from "../lib/options.ts";
import { openMenu, type MenuItem } from "./Menu.tsx";

/** The marks that Claude Code has for its modes. Fonts draw them as pictures of their own. */
function ModeSign({ sign, color = "currentColor" }: { sign: Sign; color?: string }) {
  return (
    <svg width="14" height="14" viewBox="0 0 14 14" fill={color} aria-hidden="true">
      <path d={sign === "plays" ? "M1.5 3v8l5.5-4zM7.5 3v8l5.5-4z" : "M3.5 3h2.4v8H3.5zM8.1 3h2.4v8H8.1z"} />
    </svg>
  );
}

const inTerminal = () => t("Changed in the terminal", "터미널에서 바꿉니다");

interface Props {
  agent: string;
  status: AgentStatus;
  /** A change is on its way. */
  waits: boolean;
}

export function ModeButton({ agent, status, waits, set }: Props & { set: (mode: AgentMode) => void }) {
  const look = status.mode && modeLook(agent, status.mode);
  const inside = look ? <>{look.sign && <ModeSign sign={look.sign} />}{look.label}</> : t("Permissions", "권한");
  const color = look ? look.color : undefined;
  if (!status.can.includes("set_mode") || !status.modes.length) return look ? <span class="mode" style={{ color }} title={inTerminal()}>{inside}</span> : null;
  return (
    <button type="button" class="mode" style={{ color }} aria-haspopup="menu" title={t("Permissions (Shift+Tab in the terminal)", "권한 (터미널에서는 Shift+Tab)")} disabled={waits}
      onClick={(e) => openMenu(e.currentTarget, status.modes.map((mode) => {
        const { label, sign, color } = modeLook(agent, mode);
        return { label, icon: sign && <ModeSign sign={sign} color={color} />, checked: mode === status.mode, onPick: () => { if (mode !== status.mode) set(mode); } };
      }))}>{inside}</button>
  );
}

export function ModelButton({ agent, status, waits, told, versions, set }: Props & { told: Told; /** Whether one version can be picked, and not only the newest of a kind. */ versions: boolean; set: (model: string, effort?: string) => void }) {
  const button = useRef<HTMLButtonElement>(null);
  const all = abilities(agent, told.models);
  const model = status.model && modelName(status.model, all.models);
  const words = [model, status.effort].filter(Boolean).join(" · ");
  if (!status.can.includes("set_model") || !all.models.length) return words ? <span class="cut" title={inTerminal()}>{words}</span> : null;
  const whole = status.model.replace(/\[1m\]$/, "").replace(/-\d{8}$/, "");
  const exact = all.models.find((m) => m.id === whole);
  const older = agent === "claude" && !!exact && whole.startsWith("claude-") && !NEWEST.includes(whole);
  // Claude Code tells the whole name of a model, and the first list has only its kind.
  const kinds = agent === "claude" ? all.models.filter((m) => !CLAUDE_VERSIONS.includes(m)) : all.models;
  const is = older ? undefined : kinds.find((m) => m.id === status.model) ?? kinds.find((m) => whole.startsWith(`claude-${m.id}-`));
  const able = abilities(agent, told.models, exact?.id ?? is?.id);
  const items: (MenuItem | null)[] = kinds.map((m) => ({
    label: modelName(m.id, all.models), checked: m === is,
    onPick: () => {
      if (m === is) return;
      const effort = fit({ effort: status.effort || undefined }, abilities(agent, told.models, m.id)).options.effort;
      set(m.id, effort === status.effort ? undefined : effort);
    },
  }));
  if (agent === "claude" && versions) items.push({
    label: t("Other versions…", "다른 버전…"), hint: older ? modelName(whole) : undefined, checked: older,
    // Claude Code takes them by their names only, and keeps the last one it was given so.
    onPick: () => button.current && openMenu(button.current, [
      { label: t("New sessions will start with it too", "새 세션의 기본 모델도 바뀝니다"), disabled: true, onPick: () => {} }, null,
      ...CLAUDE_VERSIONS.filter((m) => !NEWEST.includes(m.id)).map((m) => ({ label: m.name, checked: m === exact, onPick: () => { if (m !== exact) set(m.id); } })),
    ]),
  });
  // The effort goes with a model, so that has to be known.
  if (status.model && able.efforts.length) {
    items.push(null, ...able.efforts.map((effort) => ({ label: effort, checked: effort === status.effort, onPick: () => { if (effort !== status.effort) set(status.model, effort); } })));
  }
  return <button ref={button} type="button" class="cut" aria-haspopup="menu" title={t("Model and effort", "모델과 effort")} disabled={waits}
    onClick={(e) => openMenu(e.currentTarget, items)}><span class="cut">{words || t("Model", "모델")}</span></button>;
}
