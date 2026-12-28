import { test } from "node:test";
import assert from "node:assert/strict";
import { parent, tilde } from "./paths.ts";
import { setLang } from "./i18n.ts";
import { absolutePath, branchError, endpoint, nameError, pathInput, privateRoute, repoName, repositorySource, sourceValid } from "./validation.ts";

setLang("ko");

test("an address says whether others on the way could read what is sent", () => {
  for (const safe of ["wss://example.com", "100.79.0.5:7433", "127.0.0.1:7433", "localhost:1", "[::1]:7433", "[fd7a:115c:a1e0::5]:7433", "box.tail1234.ts.net:7433"]) {
    assert.ok(privateRoute(endpoint(safe)), safe);
  }
  for (const open of ["192.168.0.7:7433", "100.128.0.1:7433", "100.63.0.1:1", "dev-box:7433", "example.com"]) assert.ok(!privateRoute(endpoint(open)), open);
});

test("remote connections cannot contain credentials or an unexpected transport", () => {
  assert.equal(endpoint("dev:7433"), "ws://dev:7433/v1/ws");
  assert.equal(endpoint("wss://example.com/proxy/"), "wss://example.com/proxy/v1/ws");
  assert.equal(endpoint("[::1]:7433"), "ws://[::1]:7433/v1/ws");
  for (const bad of ["", "http://dev", "ws://user:password@box", "dev:bad", "dev?a=b", "a b"]) assert.throws(() => endpoint(bad));
});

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
