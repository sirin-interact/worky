// What stands under the input: what the agent may do without asking, how full
// its context is, and its model. Each opens a menu that changes it, where the
// agent can be told to from here.

import type { AgentMode, AgentStatus } from "@worky/protocol";

import { modelName } from "../lib/agents.ts";
import { modeLook, tokens, type Sign } from "../lib/agentWords.ts";
import { t } from "../lib/i18n.ts";
import { abilities, fit, type Told } from "../lib/options.ts";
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

export function ModelButton({ agent, status, waits, told, set }: Props & { told: Told; set: (model: string, effort?: string) => void }) {
  const all = abilities(agent, told.models);
  const model = status.model && modelName(status.model, all.models);
  const words = [model, status.effort].filter(Boolean).join(" · ");
  if (!status.can.includes("set_model") || !all.models.length) return words ? <span class="cut" title={inTerminal()}>{words}</span> : null;
  // Claude Code tells the whole name of a model, and the list has only its kind.
  const is = all.models.find((m) => m.id === status.model) ?? all.models.find((m) => status.model.startsWith(`claude-${m.id}-`));
  const able = abilities(agent, told.models, is?.id);
  const items: (MenuItem | null)[] = all.models.map((m) => ({
    label: modelName(m.id, all.models), checked: m === is,
    onPick: () => {
      if (m === is) return;
      const effort = fit({ effort: status.effort || undefined }, abilities(agent, told.models, m.id)).options.effort;
      set(m.id, effort === status.effort ? undefined : effort);
    },
  }));
  // The effort goes with a model, so that has to be known.
  if (status.model && able.efforts.length) {
    items.push(null, ...able.efforts.map((effort) => ({ label: effort, checked: effort === status.effort, onPick: () => { if (effort !== status.effort) set(status.model, effort); } })));
  }
  return <button type="button" class="cut" aria-haspopup="menu" title={t("Model and effort", "모델과 effort")} disabled={waits}
    onClick={(e) => openMenu(e.currentTarget, items)}><span class="cut">{words || t("Model", "모델")}</span></button>;
}

export function ContextButton({ status, commands, send }: { status: AgentStatus; commands: ReadonlySet<string>; send: (command: string) => void }) {
  if (!status.context) return null;
  const { tokens: used, usedPercent } = status.context;
  const words = t(`${Math.round(usedPercent)}% context`, `컨텍스트 ${Math.round(usedPercent)}%`);
  const count = t(`${tokens(used)} tokens`, `${tokens(used)} 토큰`);
  // While it works they would wait, and come when nobody thinks of them any more.
  const disabled = !!status.now?.turn;
  const items: (MenuItem | null)[] = [];
  if (commands.has("compact")) items.push({ label: t("Shorten the conversation", "대화 줄이기"), hint: "/compact", disabled, onPick: () => send("/compact") });
  if (commands.has("clear")) items.push({ label: t("Start over", "대화 비우기"), hint: "/clear", disabled, danger: true, onPick: () => send("/clear") });
  if (!items.length) return <span class="num" title={count}>{words}</span>;
  return <button type="button" class="num" aria-haspopup="menu" title={count} onClick={(e) => openMenu(e.currentTarget, [{ label: count, disabled: true, onPick: () => {} }, null, ...items])}>{words}</button>;
}
