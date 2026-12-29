import { test } from "node:test";
import assert from "node:assert/strict";
import { parent, tilde } from "./paths.ts";
import { setLang } from "./i18n.ts";
import { absolutePath, branchError, nameError, pathInput, repoName, repositorySource, sourceValid } from "./validation.ts";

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
