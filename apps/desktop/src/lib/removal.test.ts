import assert from "node:assert/strict";
import test from "node:test";

import { setLang } from "./i18n.ts";
import { removalDetail, removalLoss } from "./removal.ts";

test("the first question says all that goes, and only that", () => {
  setLang("en");
  assert.equal(removalDetail({ branch: "feat/a", running: 0, changed: false }), "Its folder is deleted. The branch feat/a stays.");
  assert.equal(removalDetail({ branch: "feat/a", running: 2, changed: true }),
    "Its folder is deleted. 2 running sessions in it end. Changes that are not committed are lost. The branch feat/a stays.");
  // On no branch, nothing stays.
  assert.doesNotMatch(removalDetail({ branch: null, running: 1, changed: false }), /branch/);
  assert.match(removalDetail({ branch: null, running: 0, changed: true }), /Commits that are on no branch are lost too/);
  setLang("ko");
  assert.equal(removalDetail({ branch: "feat/a", running: 1, changed: false }), "작업 폴더를 지웁니다. 실행 중인 세션 1개도 끝납니다. 브랜치 feat/a는 남습니다.");
});

test("without an answer of git nothing is promised", () => {
  setLang("en");
  const text = removalDetail({ branch: "main", running: 1 });
  assert.match(text, /didn't say whether/);
  assert.match(text, /1 running session in it ends/);
});

test("what the daemon holds a task back for is asked by its kind", () => {
  setLang("en");
  const loss = (message: string, branch: string | null = "a", code = "git_failed") => removalLoss(Object.assign(new Error(message), { code }), branch);
  assert.equal(loss("the worktree contains modified or untracked files")?.question, "Discard the changes in it?");
  assert.equal(loss("fatal: 'x' contains modified or untracked files, use --force to delete it")?.detail, "You can't undo this.");
  assert.match(loss("the worktree contains modified or untracked files", null)!.detail, /on no branch/);
  const commits = loss("the worktree has commits that are on no branch", null)!;
  assert.equal(commits.question, "Discard its commits?");
  assert.equal(commits.detail.match(/no branch/g)?.length, 1);
  assert.equal(loss("a submodule in the worktree has commits that were not pushed")?.question, "Discard its commits?");
  // None of these is for the user to let go.
  assert.equal(loss("the worktree is locked: see git worktree unlock"), undefined);
  assert.equal(loss("another worktree is inside this one: /x", "a", "in_use"), undefined);
});
