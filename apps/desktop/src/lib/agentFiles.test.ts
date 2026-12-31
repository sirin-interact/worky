import assert from "node:assert/strict";
import test from "node:test";

import { mayBeFile, placeOf, saidOf, sentName, showsAs, withoutPictures, type Ground } from "./agentFiles.ts";

const windows: Ground = { cwd: "C:\\work\\shop", os: "windows", home: "C:\\Users\\a" };
const linux: Ground = { cwd: "/work/shop", os: "linux", home: "/home/a" };

test("a word of the agent's leads to a file", () => {
  const cases: [Ground, string, string, number?][] = [
    [linux, "src/a.ts", "/work/shop/src/a.ts"], [linux, "./src/../b.ts:12", "/work/shop/b.ts", 12], [linux, "/tmp/x.png", "/tmp/x.png"],
    [linux, "a.ts#L10-L20", "/work/shop/a.ts", 10], [linux, "a.ts:3:7", "/work/shop/a.ts", 3], [linux, "a.ts:3-9", "/work/shop/a.ts", 3],
    [linux, "~/x.md", "/home/a/x.md"], [linux, "file:///tmp/a%20b.pdf", "/tmp/a b.pdf"], [linux, "../../../../etc/x", "/etc/x"],
    [windows, "src/a.ts:4", "C:\\work\\shop\\src\\a.ts", 4], [windows, "D:/out/x.png", "D:\\out\\x.png"], [windows, "/c/work/x.png", "C:\\work\\x.png"],
    [windows, "file:///C:/out/a%20b.pdf", "C:\\out\\a b.pdf"], [windows, "..\\other\\b.ts", "C:\\work\\other\\b.ts"], [windows, "C:\\a.ts:7", "C:\\a.ts", 7],
    [windows, "~/x.md", "C:\\Users\\a\\x.md"], [windows, "C:/../../x.md", "C:\\x.md"],
    [{ ...windows, cwd: "\\\\nas\\code\\shop" }, "a.ts", "\\\\nas\\code\\shop\\a.ts"], [{ ...windows, cwd: "\\\\nas\\code\\shop" }, "\\\\nas\\code\\shop\\b.ts", "\\\\nas\\code\\shop\\b.ts"],
  ];
  for (const [ground, text, path, line] of cases) assert.deepEqual(placeOf(text, ground), { path, ...(line ? { line } : {}) }, text);
  assert.equal(placeOf("a%20b.ts", linux, true)?.path, "/work/shop/a b.ts");
  assert.equal(placeOf("a%20b.ts", linux)?.path, "/work/shop/a%20b.ts");
});

// To look at a file on a server is to sign in there, with the user's name and password.
test("no text has the device look on a server", () => {
  for (const text of [
    "\\\\evil\\share\\x.png", "//evil/share/x.png", "\\/evil/share/x.png", "file://evil/share/x.png", "file:////evil/share/x.png", "file:///\\evil\\share\\x.png", "\\\\?\\UNC\\evil\\share\\x.png",
    "\\\\.\\pipe\\x.png", "https://evil.example/x.png", "a.txt:stream.png", "C:x.png", "\\x.png", "data:image/png;base64,x", "javascript:x.png", "%5C%5Cevil%5Cshare%5Cx.png", "%2F%2Fevil/share/x.png",
    "./..//\\\\evil\\x.png:1:2:3:x",
  ]) for (const ground of [windows, { ...windows, cwd: "\\\\nas\\code\\shop" }]) assert.equal(placeOf(text, ground, true), undefined, text);
  assert.equal(placeOf("\\\\nas\\code\\shop\\..\\..\\other\\x.png", { ...windows, cwd: "\\\\nas\\code\\shop" }), undefined);
  for (const text of ["//evil/x.png", "https://evil.example/x.png", "file://evil/x.png", "", "a\nb.ts"]) assert.equal(placeOf(text, linux, true), undefined, text);
});

test("some words look like files", () => {
  for (const text of ["src/a.ts", "package.json", "a b/c d.md", "app/[slug]/page.tsx:10", ".env", "C:\\x\\y.png", "a.tar.gz"]) assert.ok(mayBeFile(text), text);
  for (const text of ["pnpm test", "*.ts", "a", "--x.y", "foo()", "1.5", "<b>.c", "x\ny.ts", "src/"]) assert.ok(!mayBeFile(text), text);
  assert.equal(showsAs("a/chart.PNG"), "picture");
  assert.equal(showsAs("a/report.xlsx"), "file");
  assert.equal(showsAs("a/main.go"), undefined);
});

test("what went along with a message is told from its words", () => {
  const id = "s_12ab";
  assert.deepEqual(saidOf('[Image #1][Image #2] look at [Image #1]', id), { text: "look at [Image #1]", files: [] });
  const dir = "C:\\x\\files\\s_12ab\\";
  assert.deepEqual(saidOf(`see @"${dir}mfz1abcd12ef-my notes.txt" @${dir}mfz1abcd12eg-b.pdf`, id), {
    text: "see", files: [{ path: dir + "mfz1abcd12ef-my notes.txt", name: "my notes.txt" }, { path: dir + "mfz1abcd12eg-b.pdf", name: "b.pdf" }],
  });
  assert.deepEqual(saidOf("a\nb\n/x/s_12ab/mfz1abcd12ef-c d.txt", id), { text: "a\nb", files: [{ path: "/x/s_12ab/mfz1abcd12ef-c d.txt", name: "c d.txt" }] });
  for (const text of ["see @src/a.ts", "see @/x/s_9/mfz1abcd12ef-a.txt", "mail a@b.c"]) assert.deepEqual(saidOf(text, id), { text, files: [] });
  assert.equal(sentName("/x/mfz1abcd12ef-a-b.txt"), "a-b.txt");
  assert.equal(withoutPictures("The page\n[image]"), "The page");
});
