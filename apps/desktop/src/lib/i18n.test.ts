import assert from "node:assert/strict";
import test from "node:test";

import { josa, many, setLang, t } from "./i18n.ts";

test("a text is given in the language that was picked", () => {
  setLang("en");
  assert.equal(t("Save", "저장"), "Save");
  assert.deepEqual([many(1, "file", "files", "파일 #개"), many(3, "file", "files", "파일 #개")], ["1 file", "3 files"]);
  setLang("ko");
  assert.equal(t("Save", "저장"), "저장");
  assert.equal(many(3, "file", "files", "파일 #개"), "파일 3개");
});

test("a Korean particle fits the word before it", () => {
  const object = (word: string) => josa(word, "을", "를");
  assert.deepEqual(["작업", "메모", "daemon.ts", "data.json", "page.html", "README.md", "v2", "v3", "server"].map(object),
    ["작업을", "메모를", "daemon.ts를", "data.json을", "page.html을", "README.md를", "v2를", "v3을", "server를"]);
  assert.deepEqual(["max", "medium", "local", "서울", "부산"].map((w) => josa(w, "으로", "로")), ["max로", "medium으로", "local로", "서울로", "부산으로"]);
});
