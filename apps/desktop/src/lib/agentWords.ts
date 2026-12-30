// What the agent view says with numbers, and in words of its own.

import type { AgentContextPart, AgentMode } from "@worky/protocol";

import { t } from "./i18n.ts";

/** How long something took. Under a second its tenths count, and after ten minutes only the minutes. */
export function span(ms: number): string {
  if (!(ms >= 0)) return "";
  if (ms < 950) return t(`${(Math.max(ms, 100) / 1000).toFixed(1)}s`, `${(Math.max(ms, 100) / 1000).toFixed(1)}초`);
  const seconds = Math.round(ms / 1000);
  if (seconds < 60) return t(`${seconds}s`, `${seconds}초`);
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) {
    const rest = minutes < 10 ? seconds % 60 : 0;
    return t(`${minutes}m${rest ? ` ${rest}s` : ""}`, `${minutes}분${rest ? ` ${rest}초` : ""}`);
  }
  const hours = Math.floor(minutes / 60);
  const rest = minutes % 60;
  return t(`${hours}h${rest ? ` ${rest}m` : ""}`, `${hours}시간${rest ? ` ${rest}분` : ""}`);
}

/** A number of tokens: 310, 3.1k, 21k, 1.2M. */
export function tokens(n: number): string {
  if (n < 1000) return String(n);
  const [size, unit] = n < 999_500 ? [n / 1000, "k"] : [n / 1_000_000, "M"];
  const short = size < 9.95 ? size.toFixed(1).replace(/\.0$/, "") : String(Math.round(size));
  return short + unit;
}

export function clockTime(iso: string): string {
  const at = new Date(iso);
  return Number.isNaN(at.getTime()) ? "" : [at.getHours(), at.getMinutes(), at.getSeconds()].map((n) => String(n).padStart(2, "0")).join(":");
}

/** ⏵⏵ and ⏸, which Claude Code has before the name of a mode. */
export type Sign = "plays" | "pause";
export interface ModeLook { label: string; sign?: Sign; color: string }

/** A mode the way the agent's own program shows it: its word, its mark and its colour. */
export function modeLook(agent: string, mode: AgentMode): ModeLook {
  const plain = "var(--muted)";
  if (agent === "codex") {
    // Codex has no marks, and one colour for what is out of the ordinary.
    const label = {
      ask: t("Read Only", "읽기 전용"), sandbox: t("Default", "기본 권한"), edits: t("Default", "기본 권한"), auto: t("Approve for me", "자동 검토"),
      plan: t("Plan mode", "계획 모드"), deny: t("Never asks", "묻지 않음"), all: t("Full Access", "전체 접근"),
    }[mode] ?? "";
    return { label, color: mode === "plan" || mode === "all" ? "var(--lilac)" : plain };
  }
  switch (mode) {
    case "ask": return { label: t("Manual mode", "수동 모드"), sign: "pause", color: plain };
    case "edits": return { label: t("Accept edits", "수정 자동 허용"), sign: "plays", color: "var(--mode-edits)" };
    case "sandbox": return { label: t("Free in its folder", "폴더 안에서 자동"), sign: "plays", color: "var(--mode-edits)" };
    case "plan": return { label: t("Plan mode", "계획 모드"), sign: "pause", color: "var(--mode-plan)" };
    case "auto": return { label: t("Auto mode", "자동 모드"), sign: "plays", color: "var(--mode-auto)" };
    case "deny": return { label: t("Don't ask", "허용된 것만"), sign: "plays", color: "var(--mode-all)" };
    case "all": return { label: t("Bypass permissions", "권한 확인 안 함"), sign: "plays", color: "var(--mode-all)" };
    default: return { label: "", color: plain };
  }
}

// The commands of Claude Code say what they do in English. A command of the
// user's own keeps its own words, also when it has the same name.
const COMMANDS: Record<string, string> = {
  "Start a new conversation with empty context": "대화를 비우고 새로 시작",
  "Summarize the conversation to free up context": "지금까지의 대화를 줄여서 이어 가기",
  "Show what uses the context": "컨텍스트를 무엇이 쓰고 있는지 보기",
  "Review the current diff for bugs": "바뀐 내용에서 버그 찾기",
  "Create a CLAUDE.md for the project": "프로젝트의 CLAUDE.md 만들기",
  "Review the pending changes for security": "바뀐 내용을 보안 관점에서 검토",
  "Clean up the changed code": "바뀐 코드 정리",
  "Show how to manage subagents": "하위 에이전트 관리",
  "Change settings": "설정 바꾸기",
  "Show what the session has used": "이 세션에서 쓴 양 보기",
  "Set the effort level": "추론 강도 바꾸기",
  "Show the hooks": "훅 보기",
  "Manage MCP servers": "MCP 서버 관리",
  "Edit memory files": "메모리 파일 편집",
  "Switch the model": "모델 바꾸기",
  "Manage what is allowed without asking": "묻지 않고 허용할 것 관리",
  "Manage plugins": "플러그인 관리",
  "Go on with another conversation": "다른 대화 이어 가기",
  "Go back to an earlier point": "이전 시점으로 되돌리기",
  "Show version, model and account": "버전, 모델, 계정 보기",
  "Show subagents and commands in the background": "하위 에이전트와 백그라운드 명령 보기",
  "Show the usage limits": "사용 한도 보기",
};
export const commandWords = (text: string): string => t(text, COMMANDS[text] ?? text);

/** The parts of a context in the order they are shown, each with its name and color. */
const PARTS: Record<string, { label: () => string; color: string }> = {
  system_prompt: { label: () => t("System prompt", "시스템 프롬프트"), color: "var(--part-system)" },
  system_tools: { label: () => t("System tools", "시스템 도구"), color: "var(--part-system)" },
  mcp_tools: { label: () => t("MCP tools", "MCP 도구"), color: "var(--part-mcp)" },
  custom_agents: { label: () => t("Agents", "에이전트"), color: "var(--part-skills)" },
  skills: { label: () => t("Skills", "스킬"), color: "var(--part-skills)" },
  memory_files: { label: () => t("Memory files", "메모리 파일"), color: "var(--part-memory)" },
  messages: { label: () => t("Messages", "대화"), color: "var(--part-messages)" },
  free_space: { label: () => t("Free space", "남은 공간"), color: "" },
  autocompact_buffer: { label: () => t("Kept for auto-compact", "자동 압축용 공간"), color: "" },
};

export interface Part extends AgentContextPart {
  label: string;
  /** "" for what is not filled. */
  color: string;
}

/** What to show of a context: what is in it, then what is left. One that this app does not know comes after those it does. */
export function contextParts(parts: AgentContextPart[]): Part[] {
  const known = Object.keys(PARTS);
  const place = (part: AgentContextPart) => (part.state === "used" ? 0 : 100) + (known.indexOf(part.id) + 1 || 50);
  return parts.filter((part) => part.tokens > 0).sort((a, b) => place(a) - place(b))
    .map((part) => ({ ...part, label: PARTS[part.id]?.label() ?? part.name, color: part.state === "used" ? PARTS[part.id]?.color ?? "var(--muted)" : "" }));
}

/** A share of the context: 18%, 3.3%, <0.1%. */
export function share(tokens: number, window: number): string {
  const percent = tokens * 100 / window;
  if (percent < 0.05) return "<0.1%";
  return (percent < 9.95 ? percent.toFixed(1).replace(/\.0$/, "") : Math.round(percent)) + "%";
}
