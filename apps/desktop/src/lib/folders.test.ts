import assert from "node:assert/strict";
import { test } from "node:test";

import type { Project } from "@worky/protocol";

import { isKnown, marked, splitPath, stillFit, typedAs, usualPlace } from "./folders.ts";

const project = (path: string, ...trees: string[]): Project => ({ id: path, name: path, path, worktrees: trees.map((path) => ({ path, branch: "main", main: false, title: "" })) }) as Project;

test("what is typed decides what is done with it", () => {
  for (const os of ["windows", "linux"] as const) {
    assert.equal(typedAs("  ", os), "nothing");
    for (const text of ["shop", "shop-admin", "my app", "~shop", "notes.txt"]) assert.equal(typedAs(text, os), "name", text);
    for (const text of ["~", "~/", "~/projects/x"]) assert.equal(typedAs(text, os), "path", text);
    for (const text of ["https://github.com/a/b.git", "https://github.com/", "http://x", "git@github.com:a/b.git", "ssh://git@host/x"]) assert.equal(typedAs(text, os), "address", text);
  }
  for (const text of ["C:", "C:\\", "c:/work", "\\\\server\\share\\x", "~\\x", "\"C:\\a b\""]) assert.equal(typedAs(text, "windows"), "path", text);
  assert.equal(typedAs("/srv/app", "linux"), "path");
});

test("the open folder of a path, and the name begun in it", () => {
  assert.deepEqual(splitPath("/home/me/pro", "linux"), { dir: "/home/me", rest: "pro" });
  assert.deepEqual(splitPath("/home/me/", "linux"), { dir: "/home/me", rest: "" });
  assert.deepEqual(splitPath("/", "linux"), { dir: "/", rest: "" });
  assert.deepEqual(splitPath("/home", "linux"), { dir: "/", rest: "home" });
  assert.deepEqual(splitPath("C:\\work\\a", "windows"), { dir: "C:\\work", rest: "a" });
  assert.deepEqual(splitPath("C:\\work\\", "windows"), { dir: "C:\\work", rest: "" });
  assert.deepEqual(splitPath("C:\\", "windows"), { dir: "C:\\", rest: "" });
  assert.deepEqual(splitPath("C:", "windows"), { dir: "C:\\", rest: "" });
});

test("what was looked for is marked in the name", () => {
  assert.deepEqual(marked("old-Shop", "shop"), [["old-", false], ["Shop", true]]);
  assert.deepEqual(marked("shop theme", "the shop"), [["shop", true], [" ", false], ["the", true], ["me", false]]);
  assert.deepEqual(marked("shop", "x"), [["shop", false]]);
  // A name whose syllables are in pieces is shown as it is.
  assert.deepEqual(marked("한글".normalize("NFD"), "한글"), [["한글".normalize("NFD"), false]]);
});

test("what was found before still counts while more is typed", () => {
  const folders = ["/a/shop-theme", "/a/workshop", "/a/" + "한글".normalize("NFD")].map((path) => ({ path, repo: true, branch: "" }));
  assert.deepEqual(stillFit(folders, "shop th").map((f) => f.path), ["/a/shop-theme"]);
  assert.equal(stillFit(folders, "한").length, 1);
});

test("projects that are there already, and where new ones go", () => {
  const list = [project("/home/me/projects/a", "/home/me/trees/a-fix"), project("/home/me/projects/b"), project("/srv/c")];
  assert.equal(isKnown("/home/me/trees/a-fix", list, "linux"), list[0]);
  assert.equal(isKnown("/HOME/me/projects/b", list, "linux"), undefined);
  assert.equal(isKnown("/HOME/me/projects/b", list, "darwin"), list[1]);
  assert.equal(usualPlace(list, "/home/me", "linux"), "/home/me/projects");
  assert.equal(usualPlace([], "/home/me", "linux"), "/home/me");
  // Never the top of a disk.
  assert.equal(usualPlace([project("/c")], "/home/me", "linux"), "/home/me");
});
