import assert from "node:assert/strict";
import test from "node:test";

import { commandWords, contextParts, share, span, tokens } from "./agentWords.ts";
import { setLang } from "./i18n.ts";

test("a time is as exact as it has to be", () => {
  setLang("ko");
  assert.deepEqual([20, 100, 420, 1000, 41_400, 64_000, 180_000, 750_000, 3_900_000, 7_200_000].map(span),
    ["0.1초", "0.1초", "0.4초", "1초", "41초", "1분 4초", "3분", "12분", "1시간 5분", "2시간"]);
  setLang("en");
  assert.deepEqual([300, 64_000, 3_900_000].map(span), ["0.3s", "1m 4s", "1h 5m"]);
  assert.equal(span(NaN), "");
});

test("tokens are short", () => {
  assert.deepEqual([310, 1000, 3120, 9960, 21_000, 148_400, 999_600, 1_240_000].map(tokens), ["310", "1k", "3.1k", "10k", "21k", "148k", "1M", "1.2M"]);
});

test("a command that is known speaks the user's language, another one its own", () => {
  setLang("ko");
  assert.equal(commandWords("Change settings"), "설정 바꾸기");
  assert.equal(commandWords("Deploy the shop"), "Deploy the shop");
  setLang("en");
  assert.equal(commandWords("Change settings"), "Change settings");
});

test("the parts of a context are in one order, with what is left at the end", () => {
  setLang("ko");
  const part = (id: string, state = "used", tokens = 10) => ({ id, name: "Name of " + id, state, tokens });
  const parts = contextParts([part("system_prompt"), part("memory_files"), part("skills"), part("something_new"), part("mcp_tools", "used", 0), part("messages"), part("autocompact_buffer", "kept"), part("free_space", "free")]);
  assert.deepEqual(parts.map((part) => part.label), ["시스템 프롬프트", "스킬", "메모리 파일", "대화", "Name of something_new", "남은 공간", "자동 압축용 공간"]);
  assert.deepEqual(parts.filter((part) => !part.color).map((part) => part.id), ["free_space", "autocompact_buffer"]);
  setLang("en");
  assert.deepEqual([10, 432, 2395, 39_700, 40_000, 71_300].map((n) => share(n, 400_000)), ["<0.1%", "0.1%", "0.6%", "9.9%", "10%", "18%"]);
});
