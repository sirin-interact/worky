// The app's icons. All of them are drawn with one weight of line, whatever
// their size, in the colour of the text around them.

import { STATUS_LABEL, type AgentKind, type Status } from "../lib/agents.ts";
import { t } from "../lib/i18n.ts";
import { viewerOf, type ViewerId } from "../lib/viewers.ts";
import { paths, type IconName } from "./iconPaths.ts";
import { FACE, MARKS } from "./marks.ts";

export type { IconName };

interface IconProps {
  name: IconName;
  size?: number;
  color?: string;
}

export function Icon({ name, size = 16, color = "currentColor" }: IconProps) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke={color} stroke-width="1.5"
      stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <path d={paths[name]} />
    </svg>
  );
}

const AGENT_COLOR: Record<string, string> = { claude: "var(--coral)", codex: "var(--soft)", agy: "var(--sky)", gemini: "var(--sky)" };

/** The mark of an agent, or of a plain terminal. */
export function AgentMark({ kind, size = 16 }: { kind: Pick<AgentKind, "id">; size?: number }) {
  const mark = MARKS[kind.id];
  if (!mark) return <Icon name={kind.id === "shell" ? "square-terminal" : "bot"} size={size} color="var(--muted)" />;
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill={AGENT_COLOR[kind.id]} aria-hidden="true">
      <path d={mark} />
    </svg>
  );
}

/** What a task or a session is doing. Each state has a shape of its own. */
export function StateMark({ status, size = 13 }: { status: Status | "off" | "none"; size?: number }) {
  if (status === "idle") return null;
  const label = status === "off" ? t("Disconnected", "연결 끊김") : status === "none" ? t("Not running", "실행 전") : STATUS_LABEL[status]();
  return (
    <svg class="mark" width={size} height={size} viewBox="0 0 16 16" fill="none" role="img" aria-label={label}>
      <title>{label}</title>
      {status === "wait" && <circle cx="8" cy="8" r="4.2" fill="var(--wait)" />}
      {status === "run" && <>
        <circle cx="8" cy="8" r="5.2" stroke="var(--run)" stroke-opacity=".28" stroke-width="2" />
        <path class="turn" d="M8 2.8a5.2 5.2 0 0 1 5.2 5.2" stroke="var(--run)" stroke-width="2" stroke-linecap="round" />
      </>}
      {status === "done" && <path d="m3.2 8.4 3.2 3.2 6.4-7" stroke="var(--done)" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" />}
      {(status === "off" || status === "none") && <circle cx="8" cy="8" r="4.6" stroke="var(--dim)" stroke-width="1.6" />}
    </svg>
  );
}

const VIEWER_ICON: Record<ViewerId, [IconName, string]> = {
  markdown: ["file-text", "lilac"], svg: ["image", "mint"], html: ["file-code", "coral"], table: ["table", "mint"],
  json: ["braces", "apricot"], notebook: ["notebook-text", "apricot"], image: ["image", "mint"], pdf: ["file-text", "coral"],
  video: ["film", "sky"], audio: ["music", "sky"], font: ["type", "lilac"],
};
const CODE = /\.(?:[cm]?[jt]sx?|go|rs|py|rb|java|kt|swift|c|h|cc|cpp|hpp|cs|php|lua|sh|bash|zsh|ps1|sql|vue|svelte|dart|zig)$/i;
const SHEET = /\.(?:css|scss|sass|less)$/i;
const SETTINGS = /\.(?:ya?ml|toml|ini|env|conf|lock)$/i;

/** A file by its kind. */
export function FileMark({ path, size = 15 }: { path: string; size?: number }) {
  const viewer = viewerOf(path);
  const [name, color] = viewer ? VIEWER_ICON[viewer.id]
    : CODE.test(path) ? ["file-code", "sky"] as const
    : SHEET.test(path) ? ["file-code", "lilac"] as const
    : SETTINGS.test(path) ? ["sliders-horizontal", "apricot"] as const
    : ["file", "dim"] as const;
  return <Icon name={name} size={size} color={`var(--${color})`} />;
}

/** The mark of Worky's logo, in the colours of the text around it. */
export function Logo({ width }: { width: number }) {
  return (
    <svg class="logo" width={width} height={Math.round(width * 0.65)} viewBox="-2 -6 124 82" aria-hidden="true">
      <path d={FACE} fill="currentColor" />
      <g fill="var(--main)"><circle cx="44" cy="34" r="5" /><circle cx="76" cy="34" r="5" /></g>
    </svg>
  );
}

const EYES: Partial<Record<Status, string>> = { run: "M40 26l10 9-10 9M66 44h16", done: "M35 38q8-15 16 0M69 38q8-15 16 0", idle: "M36 35h14M70 35h14" };

/** Worky's face. In the app it has its place on the home screen, and only there. */
export function Face({ status, width }: { status: Status; width: number }) {
  const color = { wait: "#ffbd7d", run: "#93c7ff", done: "#d3fa79", idle: "var(--edge)" }[status];
  return (
    <svg width={width} height={Math.round(width * 0.65)} viewBox="-2 -6 124 82" aria-hidden="true">
      <path d={FACE} fill={color} />
      {EYES[status]
        ? <path d={EYES[status]} fill="none" stroke="#171619" stroke-width="6.5" stroke-linecap="round" stroke-linejoin="round" />
        : <g fill="#171619"><circle cx="44" cy="34" r="7.5" /><circle cx="76" cy="34" r="7.5" /></g>}
    </svg>
  );
}
