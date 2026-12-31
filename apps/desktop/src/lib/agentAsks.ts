// What an agent asks, in the words of the app, and what makes an answer to it.

import type { AgentAnswerParams, AgentAsk, AgentChoice, AgentQuestion, AgentTask } from "@worky/protocol";

import { josa, t } from "./i18n.ts";
import { empty } from "./agentRows.ts";

/** Whether it can be answered here. Of a kind that came later than this app, only the terminal knows how. */
export function answersHere(ask: AgentAsk): boolean {
  if (!ask.here) return false;
  if (ask.kind === "question") return !!ask.questions?.length;
  return ["permission", "plan", "trust"].includes(ask.kind) && !!ask.choices?.length;
}

/**
 * Whether nothing can be sent before an ask has its answer. One of a subagent that
 * only the terminal can answer does not hold up the agent, and may have its answer
 * already: nothing tells of that before what was allowed is done.
 */
export const holdsUp = (ask: AgentAsk): boolean => !ask.optional && (ask.here || !ask.taskId);

/**
 * Which one is shown. The one that is there stays for as long as it is open, so
 * that none changes places with another under a finger. Only one that the agent
 * can go on without makes room for one that it waits for.
 */
export function askToShow(asks: readonly AgentAsk[], shown: string | undefined): AgentAsk | undefined {
  const same = asks.find((ask) => ask.id === shown);
  if (same && holdsUp(same)) return same;
  return asks.find(holdsUp) ?? (same?.optional ? undefined : same) ?? asks.find((ask) => !ask.optional) ?? same ?? asks[0];
}

export function askTitle(ask: AgentAsk): string {
  const { tool } = ask;
  const kind: string = ask.kind;
  if (kind === "trust") return t("May the agent start in this folder?", "이 폴더에서 에이전트를 시작할까요?");
  if (kind === "plan") return t("Go ahead with this plan?", "이 계획대로 진행할까요?");
  if (kind === "question") return t("The agent asks", "에이전트가 묻습니다");
  if (kind !== "permission") return tool ? `${tool.name} ${tool.what}`.trim() : t("The terminal waits for an answer", "터미널에서 답을 기다립니다");
  const name = tool?.name ?? "";
  const what = tool?.what ?? "";
  switch (tool?.type) {
    case "command": return t(`Run this ${name} command?`, `${name} 명령을 실행할까요?`);
    case "edit": return what ? t(`Change ${what}?`, `${josa(what, "을", "를")} 바꿀까요?`) : t("Make these changes?", "이렇게 바꿀까요?");
    case "read": return what ? t(`Read ${what}?`, `${josa(what, "을", "를")} 읽을까요?`) : t("Read this file?", "이 파일을 읽을까요?");
    case "web": case "search": return t(`Look this up with ${name}?`, `${josa(name, "으로", "로")} 찾아볼까요?`);
    case "mcp": return t(`Use ${name} for this?`, `${josa(name, "을", "를")} 사용할까요?`);
    case "agent": return t("Start this subagent?", "하위 에이전트를 시작할까요?");
    default: return name ? t(`Use ${name}?`, `${josa(name, "을", "를")} 사용할까요?`) : t("May the agent do this?", "이대로 진행할까요?");
  }
}

/** A sentence with one part of it set off. */
export type Words = [before: string, strong?: string, after?: string];

const MODES: Partial<Record<NonNullable<AgentChoice["mode"]>, () => string>> = {
  ask: () => t("Yes, and ask before each edit", "예, 파일을 바꿀 때마다 확인받기"),
  edits: () => t("Yes, and accept edits from now on", "예, 앞으로 파일 수정은 묻지 않기"),
  auto: () => t("Yes, in auto mode", "예, 자동 모드로 진행"),
  sandbox: () => t("Yes, and anything in its folder", "예, 폴더 안에서는 묻지 않기"),
  all: () => t("Yes, and never ask again", "예, 앞으로 아무것도 묻지 않기"),
};

/** What a choice does. A client has to put it in words that leave no doubt. */
export function choiceWords(choice: AgentChoice, ask: AgentAsk): Words {
  const kind: string = ask.kind;
  if (kind === "trust") {
    if (choice.decision === "deny") return [t("No, end the session", "아니요, 세션 끝내기")];
    return choice.rule ? [t("Yes, and don't ask about this folder again", "예, 이 폴더는 앞으로 묻지 않기")] : [t("Yes, but without the settings in the folder", "예, 폴더의 설정은 빼고 시작")];
  }
  if (choice.decision === "deny") {
    if (kind === "plan") return [choice.reply ? t("No, and say what to change", "아니요, 고칠 점 알려 주기") : t("No, keep planning", "아니요, 계획 더 세우기")];
    return [choice.reply ? t("No, and say what to do instead", "아니요, 다르게 할 점 알려 주기") : t("No", "아니요")];
  }
  if (choice.rule) {
    const starts = /^(.*?)(?: |:)\*$/.exec(choice.rule);
    const long = choice.scope === "session" ? t(" in this session", " 이 세션에서") : choice.scope === "user" ? t(" in any project", " 모든 프로젝트에서") : "";
    if (starts) return [t("Yes, and don't ask again for commands that start with ", "예, "), starts[1], t(long, `${josa(starts[1]!, "으로", "로").slice(starts[1]!.length)} 시작하는 명령은${long || " 앞으로"} 묻지 않기`)];
    return [t("Yes, and don't ask again about ", "예, "), choice.rule, t(long, `${josa(choice.rule, "은", "는").slice(choice.rule.length)}${long || " 앞으로"} 묻지 않기`)];
  }
  if (choice.mode) return [MODES[choice.mode]?.() ?? t("Yes", "예")];
  return [t("Yes", "예")];
}

/** What Escape leads to: the no that takes a word about it. It is only gone to, and never given. */
export const noOf = (choices: readonly AgentChoice[]): number => choices.findIndex((choice) => choice.decision === "deny" && choice.reply);

/** What has been picked for one question. */
export interface Pick {
  options: string[];
  text?: string;
}
export type Picks = Record<string, Pick | undefined>;

export const isAnswered = (pick: Pick | undefined): boolean => !!pick && (pick.options.length > 0 || !!pick.text?.trim());

/** The next question without an answer, from this one on and then from the start. */
export function nextOpen(questions: readonly AgentQuestion[], picks: Picks, from: number): number {
  for (let i = 1; i <= questions.length; i++) {
    const at = (from + i) % questions.length;
    if (!isAnswered(picks[questions[at]!.id])) return at;
  }
  return -1;
}

/** One answer for every question, or nothing while there is one without. */
export function answersOf(questions: readonly AgentQuestion[], picks: Picks): AgentAnswerParams["answers"] | null {
  if (!questions.every((question) => isAnswered(picks[question.id]))) return null;
  return questions.map(({ id, many }) => {
    const { options, text } = picks[id]!;
    const own = text?.trim();
    return { questionId: id, options: many ? options : own ? [] : options.slice(0, 1), ...(own ? { text: own } : {}) };
  });
}

/** The subagent that asks, by its name. */
export const askerOf = (ask: AgentAsk, tasks: readonly AgentTask[]): string => (ask.taskId ? tasks.find((task) => task.id === ask.taskId)?.name ?? "" : "");

/** What the agent says about it, on the line of its title. A plan and a folder have a place of their own. */
export const aboutAsk = (ask: AgentAsk): string => (ask.kind === "permission" && !empty(ask.text) ? ask.text!.text.trim().split("\n")[0]! : "");
