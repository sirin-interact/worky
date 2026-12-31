import assert from "node:assert/strict";
import { test } from "node:test";

import { linkProblem, qrPath, readLink, readRelay, timeLeft } from "./devices.ts";
import { setLang } from "./i18n.ts";

setLang("ko");

const link = (data: unknown) => "worky://device/" + Buffer.from(JSON.stringify(data)).toString("base64url");
const good = { v: 1, k: "k".repeat(43), s: "A".repeat(26), n: "작업실", r: ["192.0.2.7"] };

test("a pasted link says which device it leads to", () => {
  const text = link(good);
  assert.deepEqual(readLink(text), { name: "작업실" });
  assert.deepEqual(readLink(`  ${text.slice(0, 50)}\n${text.slice(50)}\n`), { name: "작업실" });
  assert.deepEqual(readLink(link({ ...good, n: "" })), { name: "기기" });
  // Bytes that are written with - and _ in a link.
  assert.deepEqual(readLink(link({ ...good, n: "~~~???>>>" })), { name: "~~~???>>>" });
});

test("anything else is said to be no link", () => {
  for (const text of ["https://example.com", "worky://device/", "worky://device/%%%", link(null), link("x"), link({ v: 1 }), "100.64.0.2:7433"]) {
    assert.deepEqual(readLink(text), { problem: "기기 링크가 아닙니다" }, text);
  }
  assert.deepEqual(readLink("worky://team/abc"), { problem: "팀 초대 링크입니다" });
  assert.deepEqual(readLink(link({ ...good, v: 2 })), { problem: "Worky를 업데이트해야 쓸 수 있는 링크입니다" });
});

test("a relay is named the way people paste it", () => {
  for (const text of ["relay.example.com", " Relay.Example.com. ", "https://relay.example.com/", "https://relay.example.com/v1/host?x", "relay://relay.example.com"]) {
    assert.deepEqual(readRelay(text, ["other.example.com"]), { name: "relay.example.com" }, text);
  }
  for (const text of ["relay", "127.0.0.1", "relay.example.com:443", "me@relay.example.com", "relay example.com", "a".repeat(57) + ".com", "worky://device/abc"]) {
    assert.deepEqual(readRelay(text, []), { problem: "릴레이 주소가 아닙니다" }, text);
  }
  assert.deepEqual(readRelay("RELAY.example.com", ["relay.example.com"]), { problem: "이미 있는 릴레이입니다" });
});

test("what is wrong with a link has words of its own", () => {
  assert.equal(linkProblem("the link has been used"), "이미 쓴 링크입니다");
  assert.equal(linkProblem("the link has ended"), "만료된 링크입니다");
  assert.equal(linkProblem("something else"), "");
});

test("the time left is rounded up and ends", () => {
  const until = "2030-01-01T00:10:00.123456789Z";
  const end = Date.parse(until);
  assert.equal(timeLeft(until, end - 600_000), "10:00");
  assert.equal(timeLeft(until, end - 580_500), "9:41");
  assert.equal(timeLeft(until, end - 1), "0:01");
  assert.equal(timeLeft(until, end), "");
});

test("a QR code becomes one path inside its margin", () => {
  assert.equal(qrPath(["110", "001"]), "M4 4h2v1h-2zM6 5h1v1h-1z");
});
