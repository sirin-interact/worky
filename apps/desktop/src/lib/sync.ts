import type { GitRemote, GitSyncParams } from "@worky/protocol";

import { t } from "./i18n.ts";

export type SyncAction = GitSyncParams["action"];
export const remoteAddress = (remote: GitRemote, action: SyncAction) =>
  action === "push" ? remote.pushUrl : remote.fetchUrl;

export function syncBlock(remote: GitRemote, action: SyncAction, unsaved: boolean) {
  if (!remoteAddress(remote, action)) {
    return t("The remote needs a single HTTPS, SSH or local address without credentials.", "원격 주소는 인증 정보가 없는 HTTPS, SSH 또는 로컬 경로 하나여야 합니다.");
  }
  if (action === "fetch") return "";
  if (!remote.branch) return t("No branch is checked out.", "체크아웃된 브랜치가 없습니다.");
  if (!remote.head) return t("Make the first commit first.", "첫 커밋을 먼저 만드세요.");
  if (action === "pull") {
    if (unsaved) return t("Save the files you're editing first.", "저장하지 않은 파일이 있습니다. 먼저 저장하세요.");
    if (remote.dirty) return t("Commit or stash your changes first.", "변경 사항을 먼저 커밋하거나 스태시하세요.");
  } else {
    if (remote.target !== remote.branch) return t("The upstream branch has another name. Push from a terminal.", "업스트림 브랜치의 이름이 다릅니다. 터미널에서 푸시하세요.");
    if (remote.pushUrl !== remote.fetchUrl) return "";
    if (remote.known && remote.behind > 0 && !remote.ahead) return t("The remote has new commits. Pull first.", "원격에 새 커밋이 있습니다. 먼저 풀하세요.");
  }
  if (remote.known && remote.behind > 0 && remote.ahead > 0) return t("Both sides have commits of their own. Merge from a terminal.", "양쪽에 서로 다른 커밋이 있습니다. 터미널에서 병합하세요.");
  return "";
}

/** What there is to do between a branch and a remote. Only one of these is the main button. */
export type SyncStep = SyncAction | "merge";
export function syncStep(remote: GitRemote): SyncStep {
  const { branch, head, known, ahead, behind } = remote;
  if (!branch || !head) return "fetch";
  // Where commits go elsewhere than they come from, what is here says nothing of what is there.
  if (remote.pushUrl !== remote.fetchUrl) return known && behind > 0 && !ahead ? "pull" : "push";
  if (!known) return remote.tracking ? "fetch" : "push";
  if (behind > 0) return ahead > 0 ? "merge" : "pull";
  return ahead > 0 ? "push" : "fetch";
}

export function remoteNameValid(value: string) {
  return /^[a-z0-9_][a-z0-9_.-]{0,99}$/i.test(value) &&
    !value.includes("..") && !value.endsWith(".") && !value.endsWith(".lock");
}
