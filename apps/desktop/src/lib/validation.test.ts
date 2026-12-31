import { test } from "node:test";
import assert from "node:assert/strict";
import { parent, tilde } from "./paths.ts";
import { setLang } from "./i18n.ts";
import { absolutePath, branchError, messageFor, nameError, pathInput, repoName, repositorySource, sourceValid } from "./validation.ts";

setLang("ko");

test("clone and sync resolve local Git sources on the selected host only", () => {
  assert.equal(repositorySource('"D:/dev/새 프로젝트"', "windows", "D:\\home"), "D:\\dev\\새 프로젝트");
  assert.equal(repositorySource("~/repo", "windows", "C:\\dev"), "C:\\dev\\repo");
  assert.equal(repositorySource("~/repo", "linux", "/dev"), "/dev/repo");
  for (const source of ["ssh://user@host/org/repo", "git@host:owner/repo.git", "https://example.org/repo"]) {
    assert.equal(repositorySource(source, "windows", "D:\\home"), source);
  }
});

test("folder picker validates paths using the host OS", () => {
  assert.equal(pathInput('"D:/dev/한글"', "windows"), "D:\\dev\\한글");
  assert.ok(absolutePath("\\\\server\\share", "windows"));
  assert.ok(!absolutePath("C:folder", "windows"));
  for (const n of ["con.txt", "COM1", ".", "..", "test/", "a*", "file.", ".GiT"]) assert.ok(nameError(n, "windows"));
  assert.equal(nameError("문서 01.md", "windows"), "");
  assert.equal(nameError("a*", "linux"), "");
});

test("host home shortcuts round-trip, including drive and network share roots", () => {
  assert.equal(pathInput("~/코드", "windows", "C:\\Users\\dev"), "C:\\Users\\dev\\코드");
  assert.equal(pathInput("~\\notes", "windows", "Z:\\"), "Z:\\notes");
  assert.equal(pathInput("~/code", "linux", "/"), "/code");
  assert.equal(pathInput("~another", "linux", "/home/me"), "~another");
  assert.equal(tilde("/code", "/", "linux"), "~/code");
  assert.equal(parent("\\\\server\\projects\\", "windows"), null);
  assert.equal(parent("\\\\server\\projects\\app", "windows"), "\\\\server\\projects");
});

test("repository fields reject ambiguous Git refs and URLs", () => {
  for (const n of ["", "a.lock", "a//b", "a..b", "hi there", "-b", "end.", "@{1}", "a:b", "a[b", "a\\b"]) assert.ok(branchError(n), n);
  assert.equal(branchError("feat/세션-관리"), "");
  assert.equal(repoName("git@host:org/desk.git"), "desk");
  assert.equal(repoName("D:\\dev\\repo"), "repo");
  for (const s of ["https://host/org/repo.git", "git@host:org/repo", "ssh://git@host/name", "D:\\repo"]) assert.ok(sourceValid(s, "windows"));
  for (const s of ["ext::run", "https://token@host/project", "file:///repo", "http://test/repo"]) assert.equal(sourceValid(s, "windows"), false);
});

test("what a daemon or the shell has against something is said in the user's words", () => {
  const said = (code: string, message: string) => messageFor(Object.assign(new Error(message), { code }));
  // Only a file is changed by another program.
  assert.equal(said("conflict", '"C:\\a.txt" changed on disk'), "다른 프로그램이 파일을 변경했습니다.");
  assert.equal(said("conflict", "run has changed; reload before continuing"), "그사이 작업이 진행되었습니다. 다시 시도하세요.");
  assert.equal(said("conflict", "question already answered"), "이미 답했거나 끝난 질문입니다.");
  assert.equal(said("conflict", "commandId already used with different parameters"), "그사이 바뀌었습니다. 다시 시도하세요.");
  // The daemon counts bytes, and an older one takes fewer.
  assert.equal(said("invalid_request", "enter an answer of up to 8192 bytes"), "답변이 너무 깁니다. 한글 2700자 이내로 줄이세요.");
  assert.equal(said("invalid_request", "message exceeds 1024 JSON-encoded bytes"), "답변이 너무 깁니다. 한글 300자 이내로 줄이세요.");
  assert.equal(said("already_exists", 'there is a branch "Feat/Login", and this system does not tell upper from lower case'), "이미 있는 Feat/Login 브랜치와 대소문자만 달라서 쓸 수 없습니다.");
  // The shell adds the reason in a second line, if it knows one.
  assert.equal(messageFor("workyd stopped while starting\n"), "workyd가 시작하다가 종료되었습니다.");
  assert.equal(messageFor("workyd stopped while starting\nload projects: no room"), "workyd가 시작하다가 종료되었습니다. (load projects: no room)");
});
