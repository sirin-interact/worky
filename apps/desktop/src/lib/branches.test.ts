import assert from "node:assert/strict";
import { test } from "node:test";

import { inOtherCase, onRemote, ownName } from "./branches.ts";

const local = (name: string) => ({ name, remote: false });
const remote = (name: string) => ({ name, remote: true });

test("a name that only one remote has starts there", () => {
  const list = [local("main"), remote("origin/main"), remote("origin/feat/login"), remote("origin/fix"), remote("fork/fix")];
  assert.deepEqual(list.map(ownName), ["main", "main", "feat/login", "fix", "fix"]);
  assert.equal(onRemote(list, "feat/login"), "origin/feat/login");
  assert.equal(onRemote(list, "login"), undefined);
  assert.equal(onRemote(list, "fix"), undefined);
  assert.equal(onRemote(list, ""), undefined);
});

test("a name that differs in case alone is taken where files are", () => {
  const list = [local("Feat/Login"), local("main"), remote("origin/Docs")];
  assert.equal(inOtherCase(list, "feat/login", "windows"), "Feat/Login");
  assert.equal(inOtherCase(list, "MAIN", "darwin"), "main");
  assert.equal(inOtherCase(list, "feat/login", "linux"), undefined);
  assert.equal(inOtherCase(list, "Feat/Login", "windows"), undefined);
  assert.equal(inOtherCase(list, "docs", "windows"), undefined);
  assert.equal(inOtherCase(list, "feat/other", "windows"), "Feat/Login");
  assert.equal(inOtherCase(list, "Feat/other", "windows"), undefined);
});
