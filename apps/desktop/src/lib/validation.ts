import type { HostOS } from "@worky/protocol";

import { linkProblem } from "./devices.ts";
import { josa, t } from "./i18n.ts";

export function pathInput(input: string, os: HostOS, home = ""): string {
  let text = input.trim().replace(/^"(.*)"$/, "$1");
  if (home && (text === "~" || text.startsWith("~/") || os === "windows" && text.startsWith("~\\"))) {
    text = text === "~" ? home : home.replace(/[\\/]+$/, "") + text.slice(1);
  }
  return os === "windows" ? text.replaceAll("/", "\\") : text;
}

export function absolutePath(text: string, os: HostOS): boolean {
  if (/[\x00-\x1f]/.test(text)) return false;
  return os === "windows" ? /^(?:[a-z]:[\\/]|\\\\[^\\]+\\[^\\]+)/i.test(text) : text.startsWith("/");
}

export function nameError(name: string, os: HostOS): string {
  if (!name.trim()) return t("Enter a name.", "이름을 입력하세요.");
  if (name === "." || name === ".." || /[\\/\x00-\x1f]/.test(name)) return t("Enter a name, not a path.", "경로가 아닌 이름을 입력하세요.");
  if (/^\.git$/i.test(name)) return t(".git is reserved for Git.", ".git은 Git이 쓰는 이름입니다.");
  if (os === "windows" && (/[<>:"|?*]|[. ]$/.test(name) || /^(con|prn|aux|nul|com[1-9]|lpt[1-9])(\.|$)/i.test(name))) {
    return t("Windows doesn't allow this name.", "Windows에서 쓸 수 없는 이름입니다.");
  }
  return "";
}

export function branchError(name: string): string {
  if (!name) return t("Enter a branch name.", "브랜치 이름을 입력하세요.");
  if (name === "@" || name === "HEAD" || name.startsWith("-") || name.endsWith(".") ||
      /[\x00-\x20\x7f~^:?*[\x5c]|\.\.|@\{/.test(name) ||
      name.split("/").some((part) => !part || part.startsWith(".") || part.endsWith(".lock"))) {
    return t("Git doesn't allow this branch name.", "Git에서 쓸 수 없는 브랜치 이름입니다.");
  }
  return "";
}

/** Of a branch whose name, or a folder in it, another one has but for upper and lower case. */
export const caseProblem = (other: string): string =>
  t(`There is a branch ${other} already, and this system doesn't tell upper from lower case.`, `이미 있는 ${other} 브랜치와 대소문자만 달라서 쓸 수 없습니다.`);

export function repoName(input: string): string {
  return input.trim().replace(/[\\/]+$/, "").split(/[\\/:]/).at(-1)?.replace(/\.git$/i, "") ?? "";
}

/** Convert local paths using the selected host's rules. URLs and
 * scp-style sources must keep their forward slashes on Windows. */
export function repositorySource(raw: string, os: HostOS, home: string): string {
  const value = raw.trim().replace(/^"(.*)"$/, "$1");
  const local = absolutePath(value, os) || value.startsWith("~/") || os === "windows" && value.startsWith("~\\");
  return local ? pathInput(value, os, home) : value;
}

export function sourceValid(text: string, os: HostOS): boolean {
  const src = text.trim();
  if (absolutePath(src, os)) return true;
  if (/\s|[?#]/.test(src)) return false;
  if (!src.includes("://")) return /^(?:[\w.][\w.-]*@)?[a-z0-9][\w.-]*:[\w.~/-]+$/i.test(src);
  try {
    const url = new URL(src);
    return (url.protocol === "https:" && !url.username || url.protocol === "ssh:") &&
      !url.password && !url.hostname.startsWith("-") && !!url.hostname && url.pathname.length > 1;
  } catch { return false; }
}

/** What a team's list has against a change, in the user's words. */
export function teamProblem(detail: string): string {
  const owner = /^(.+) works on it$/.exec(detail)?.[1];
  if (owner) return t(`${owner} is on it.`, `${josa(owner, "이", "가")} 맡고 있습니다.`);
  if (detail.includes("someone else has changed the text")) return t("Someone else changed this meanwhile.", "그사이 다른 사람이 내용을 바꿨습니다.");
  if (detail === "it is done") return t("It's already done.", "이미 완료된 일입니다.");
  if (detail === "no such item") return t("It was removed from the list.", "목록에서 삭제된 일입니다.");
  if (detail.includes("host is not connected") || detail.includes("connection was lost before the host")) return t("This needs the host's computer to be connected.", "팀장 PC가 연결되어 있어야 합니다.");
  if (detail.includes("host does not answer")) return t("The host's computer doesn't respond. It has to be on and in the same network.", "팀장 PC가 응답하지 않습니다. PC가 켜져 있고 같은 네트워크에 있는지 확인하세요.");
  if (detail.includes("the host is connected")) return t("The host's computer is connected again.", "팀장 PC가 다시 연결되어 있습니다.");
  if (detail.includes("this is not an invitation")) return t("This isn't an invitation link.", "초대 링크가 아닙니다.");
  if (detail.includes("no valid invitation")) return t("The invitation has expired. Ask for a new link.", "초대 링크가 만료되었습니다. 새 링크를 받으세요.");
  if (detail.includes("this device keeps the list itself")) return t("This computer keeps this list itself.", "이 PC에서 관리하는 목록입니다.");
  if (detail.includes("the list is full") || detail.includes("open items, which is the most")) return t("The list is full. Remove what isn't needed.", "목록이 가득 찼습니다. 필요 없는 일을 삭제하세요.");
  if (detail.includes("the text is too long")) return t("The text is too long.", "내용이 너무 깁니다.");
  if (detail.includes("changes wait for the host")) return t("Too many changes are waiting for the host.", "팀장 PC로 보낼 변경이 너무 많이 쌓였습니다.");
  if (detail.includes("not a member any more")) return t("You're no longer in this team.", "더 이상 이 팀의 구성원이 아닙니다.");
  if (detail.includes("the host could not save it")) return t("The host's computer couldn't save it. Check its disk space.", "팀장 PC가 저장하지 못했습니다. 디스크 공간을 확인하세요.");
  return "";
}

export function messageFor(error: unknown): string {
  const code = (error as { code?: string } | null)?.code ?? "";
  const detail = error instanceof Error ? error.message : String(error);
  const syncErrors: Record<string, string> = {
    "invalid Git remote name or address": t("Check the remote's name and address. Credentials aren't allowed in it.", "원격 이름과 주소를 확인하세요. 주소에 인증 정보를 넣을 수 없습니다."),
    "could not add Git remote": t("The remote couldn't be added. The name may be taken.", "원격을 추가하지 못했습니다. 이미 있는 이름인지 확인하세요."),
    "Git remote changed": t("The branch or the remote changed. Check it again.", "브랜치나 원격이 변경되었습니다. 다시 확인하세요."),
    "Git sync needs a branch with a commit": t("The branch has no commits.", "브랜치에 커밋이 없습니다."),
    "Git pull needs a clean worktree": t("Commit or stash your changes first.", "변경 사항을 먼저 커밋하거나 스태시하세요."),
    "Git push needs matching branch names": t("Only a branch of the same name can be pushed to.", "이름이 같은 원격 브랜치에만 푸시할 수 있습니다."),
    "Git fetch failed": t("Fetching failed. Check the network and Git's credentials on this device.", "가져오지 못했습니다. 네트워크와 이 기기의 Git 인증을 확인하세요."),
    "Git push failed": t("Pushing failed. The remote may have new commits, or Git's credentials don't allow it.", "푸시하지 못했습니다. 원격에 새 커밋이 있거나 권한이 없을 수 있습니다."),
    "Git fast-forward failed": t("This needs a merge. Do it from a terminal.", "병합이 필요합니다. 터미널에서 진행하세요."),
  };
  if (Object.hasOwn(syncErrors, detail)) return syncErrors[detail];
  // From the desktop shell. The second line is for whoever looks into it, such
  // as the reason that is in the log.
  const [what, more] = detail.split("\n", 2) as [string, string?];
  const shellErrors: Record<string, string> = {
    "credential store unavailable": t("The system's credential store can't be opened.", "시스템의 자격 증명 저장소를 열 수 없습니다."),
    "workyd cannot be started": t("workyd couldn't be started.", "workyd를 시작하지 못했습니다."),
    "workyd stopped while starting": t("workyd stopped while it was starting.", "workyd가 시작하다가 종료되었습니다."),
    "workyd does not answer": t("workyd doesn't respond.", "workyd가 응답하지 않습니다."),
    "workyd does not stop": t("workyd couldn't be ended.", "workyd를 종료하지 못했습니다."),
    "workyd listens elsewhere": t("workyd listens on an address that the app can't connect to.", "workyd가 앱에서 연결할 수 없는 주소를 쓰고 있습니다."),
    "no token of workyd": t("workyd's token can't be read.", "workyd의 토큰을 읽을 수 없습니다."),
  };
  if (Object.hasOwn(shellErrors, what)) return shellErrors[what] + (more ? ` (${more})` : "");
  const known = teamProblem(detail) || linkProblem(detail);
  if (known) return known;
  const longest = Number(/(?:up to|exceeds) (\d+) (?:JSON-encoded )?bytes/.exec(detail)?.[1]);
  // Counted the way people do: a letter of Korean takes three bytes.
  if (longest) return t(`The answer is too long. Keep it under ${longest} characters.`, `답변이 너무 깁니다. 한글 ${Math.floor(longest / 300) * 100}자 이내로 줄이세요.`);
  const other = /there is a branch "(.+?)"/.exec(detail)?.[1];
  if (other) return caseProblem(other);
  if (detail.includes("run has changed") || detail.includes("stale or missing attempt")) return t("The run has moved on meanwhile. Try again.", "그사이 작업이 진행되었습니다. 다시 시도하세요.");
  if (/question (?:is no longer active|already answered)|decision no longer pending|answered decision/.test(detail)) return t("This question has been answered or is over.", "이미 답했거나 끝난 질문입니다.");
  if (detail.includes("worktree is locked")) return t("Git keeps this worktree locked. Unlock it in a terminal first.", "Git에서 잠근 워크트리입니다. 터미널에서 잠금을 먼저 푸세요.");
  if (detail.includes("another worktree is inside")) return t("Another task's folder is inside this one.", "이 폴더 안에 다른 작업의 폴더가 있습니다.");
  if (detail.includes("another repository is in the place")) return t("Another repository is in this folder now.", "이 폴더에는 이제 다른 저장소가 있습니다.");
  if (detail.includes("submodule in the worktree has commits")) return t("A submodule in it has commits that were not pushed.", "서브모듈에 푸시하지 않은 커밋이 있습니다.");
  if (detail.includes("commits that are on no branch")) return t("It has commits that are on no branch.", "어느 브랜치에도 없는 커밋이 있습니다.");
  if (detail.includes("clone interrupted")) return t("Cloning was interrupted. Check the network and the folder.", "복제가 중단되었습니다. 네트워크와 대상 폴더를 확인하세요.");
  if (detail.includes("file too large for a preview")) return t("The file is too large to compare.", "파일이 너무 커서 비교할 수 없습니다.");
  if (detail.includes("Claude settings already supplied")) return t("Turn off the usage link to use your own Claude settings file.", "직접 만든 Claude 설정 파일을 쓰려면 사용량 연동을 끄세요.");
  if (detail.includes("Claude status line requires")) return t("The usage link needs the claude program itself.", "사용량 연동은 claude 실행 파일에서만 됩니다.");
  if (detail.includes("use the terminal for shell expressions")) return t("This command has characters a .cmd launcher can't take. Run it in a terminal.", ".cmd 실행 파일이 받을 수 없는 문자가 있습니다. 터미널에서 실행하세요.");
  if (detail.includes("Antigravity CLI not found")) return t("Antigravity CLI isn't installed on this device.", "이 기기에 Antigravity CLI가 없습니다.");
  if (detail.includes("Codex CLI not found")) return t("Codex CLI isn't installed on this device.", "이 기기에 Codex CLI가 없습니다.");
  if (detail.startsWith("no account")) return t("This tab's account was removed. Pick another one below.", "이 탭의 계정이 삭제되었습니다. 아래에서 다른 계정을 고르세요.");
  if (detail.includes("cannot tell whether")) return t("This command can't be continued. Use Run again in the tab's menu.", "이어서 실행할 수 없는 명령입니다. 탭 메뉴의 다시 실행을 쓰세요.");
  if (detail.includes("could not clone")) return t("Cloning failed. Check the address, the network and Git's credentials on this device.", "복제하지 못했습니다. 주소, 네트워크, 이 기기의 Git 인증을 확인하세요.");
  if (detail.includes("git is not installed")) return t("Git isn't installed on this device.", "이 기기에 Git이 없습니다.");
  if (detail.includes("could not persist")) return t("The project list couldn't be saved. Check the disk space.", "프로젝트 목록을 저장하지 못했습니다. 디스크 공간을 확인하세요.");
  if (detail.includes("could not read Codex")) return t("Codex didn't report its usage. Check that you're signed in.", "Codex 사용량을 읽지 못했습니다. 로그인 상태를 확인하세요.");
  if (detail.includes("Author identity unknown")) return t("Git doesn't know who you are. Set user.name and user.email.", "Git 작성자 정보가 없습니다. user.name과 user.email을 설정하세요.");
  if (detail.includes("already checked out") || detail.includes("already used by worktree")) return t("Another task uses this branch.", "다른 작업에서 사용 중인 브랜치입니다.");
  if (detail.includes("invalid reference") || detail.includes("not a valid object name")) return t("The starting point doesn't exist.", "시작 지점을 찾을 수 없습니다.");
  return ({
    unauthorized: t("The token isn't right.", "토큰이 맞지 않습니다."),
    unsupported_protocol: t("Worky and workyd have versions that don't fit together.", "Worky와 workyd의 버전이 서로 맞지 않습니다."),
    disconnected: t("The connection to the device was lost.", "기기와의 연결이 끊겼습니다."),
    timeout: t("The device didn't answer in time.", "기기가 제때 응답하지 않았습니다."),
    conflict: /changed on disk|changed while opening|editor transfer/.test(detail) ? t("Another program changed the file.", "다른 프로그램이 파일을 변경했습니다.")
      : t("This has changed meanwhile. Try again.", "그사이 바뀌었습니다. 다시 시도하세요."),
    permission_denied: t("You don't have permission for this.", "권한이 없습니다."),
    not_found: t("It isn't there any more.", "찾을 수 없습니다."),
    already_exists: t("Something with this name already exists.", "같은 이름이 이미 있습니다."),
    not_a_repository: t("This folder isn't in a Git repository.", "Git 저장소가 아닌 폴더입니다."),
    in_use: t("It's in use by a running session.", "실행 중인 세션에서 사용하고 있습니다."),
    busy: t("The device is busy. Try again in a moment.", "기기가 바쁩니다. 잠시 뒤 다시 시도하세요."),
    unknown_method: t("Update workyd on the device to do this.", "기기의 workyd를 업데이트해야 합니다."),
    spawn_failed: t("The program couldn't be started. ", "프로그램을 시작하지 못했습니다. ") + detail,
  } as Record<string, string>)[code] ?? detail;
}
