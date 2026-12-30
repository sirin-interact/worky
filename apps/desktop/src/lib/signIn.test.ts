import assert from "node:assert/strict";
import { test } from "node:test";

import { plainText, readSignIn } from "./signIn.ts";

const page = "https://claude.example/oauth/authorize?code=true&client_id=9d1c&state=a_b-c";

test("the address and the question for a code are read from what the agent prints", () => {
  const output = `\x1b[?25l\x1b[2J\x1b[m\x1b[HOpening browser to sign in…\r\nIf the browser didn't open, visit: \x1b[4m${page}\x1b[24m\r\n\r\nPaste code here if prompted > `;
  assert.deepEqual(readSignIn(output), { address: page, codes: 1 });
  // A wrong code is asked for again, with another address.
  assert.deepEqual(readSignIn(output + "abc\r\nInvalid code.\r\nVisit: " + page + "2\r\nPaste code here if prompted > "), { address: page + "2", codes: 2 });
});

test("an address that is still on its way is not taken, and neither is any other", () => {
  assert.equal(readSignIn("visit: " + page).address, "");
  assert.equal(readSignIn("Read https://example.com/docs first\r\n").address, "");
  assert.equal(readSignIn("http://localhost:1455/auth \n").address, "");
  assert.deepEqual(readSignIn("Starting local login server on http://localhost:1455.\r\nnavigate to this URL:\r\n\r\nhttps://auth.example.com/oauth/authorize?x=1\r\n"),
    { address: "https://auth.example.com/oauth/authorize?x=1", codes: 0 });
});

test("what only moves the cursor becomes blanks and lines", () => {
  assert.equal(plainText("a\x1b[3Cb\x1b[2;1Hc\x1b[1;32md\x1b[0m\x1b]0;title\x07e"), "a   b\ncde");
  assert.equal(plainText("\x1b]8;;https://x.example/login\x1b\\open\x1b]8;;\x1b\\ \x1b(Bnow"), "open now");
});
