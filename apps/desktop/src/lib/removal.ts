// What is asked before a task is deleted: everything that goes with it, before
// anything has ended, and once more where the daemon finds something else.

import { josa, many, t } from "./i18n.ts";
import { messageFor } from "./validation.ts";

/** What is known of a task that is to be deleted. */
export interface Leaving {
  /** Null while it is on no branch. */
  branch: string | null;
  /** How many of its sessions run. */
  running: number;
  /** Whether it has changes that are not committed. Undefined when git did not say. */
  changed?: boolean;
}

const forGood = () => t("You can't undo this.", "버린 내용은 복구할 수 없습니다.");
/** Only a branch keeps commits. git is not asked for these once the user lets the rest go. */
const loose = () => t("Commits that are on no branch are lost too.", "어느 브랜치에도 없는 커밋도 사라집니다.");

export function removalDetail({ branch, running, changed }: Leaving): string {
  return [
    t("Its folder is deleted.", "작업 폴더를 지웁니다."),
    running && many(running, "running session in it ends.", "running sessions in it end.", "실행 중인 세션 #개도 끝납니다."),
    changed && t("Changes that are not committed are lost.", "커밋하지 않은 변경 사항은 사라집니다."),
    changed && !branch && loose(),
    changed === undefined && t("Git didn't say whether it has changes that are not committed.", "커밋하지 않은 변경 사항이 있는지는 확인하지 못했습니다."),
    branch && t(`The branch ${branch} stays.`, `브랜치 ${josa(branch, "은", "는")} 남습니다.`),
  ].filter(Boolean).join(" ");
}

/** What to ask when the daemon keeps a task for what would be lost with it, or nothing when it is about something else. */
export function removalLoss(error: Error & { code?: string }, branch: string | null): { question: string; detail: string } | undefined {
  if (error.code !== "git_failed") return;
  if (/modified|untracked|dirty/i.test(error.message)) return {
    question: t("Discard the changes in it?", "커밋하지 않은 변경 사항을 버릴까요?"), detail: [!branch && loose(), forGood()].filter(Boolean).join(" "),
  };
  const onNone = error.message.includes("commits that are on no branch");
  if (onNone || error.message.includes("commits that were not pushed")) return {
    question: t("Discard its commits?", "커밋도 버릴까요?"), detail: [messageFor(error), !branch && !onNone && loose(), forGood()].filter(Boolean).join(" "),
  };
}
