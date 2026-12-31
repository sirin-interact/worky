import assert from "node:assert/strict";
import test, { type TestContext } from "node:test";

import { DaemonClient } from "./daemon.ts";

const MINUTE = 60_000;
const settle = async () => { for (let i = 0; i < 5; i++) await Promise.resolve(); };

/** A daemon at the other end of a connection. */
class Socket {
  static OPEN = 1;
  static all: Socket[] = [];
  readyState = 1;
  binaryType = "";
  sent: { id: number; method: string }[] = [];
  onopen?: () => void;
  onmessage?: (event: { data: string }) => void;
  onclose?: (event: { code: number; reason: string }) => void;
  constructor() { Socket.all.push(this); }
  send(text: string): void { this.sent.push(JSON.parse(text)); }
  close(): void { this.readyState = 3; this.onclose?.({ code: 1000, reason: "" }); }
  answer(method: string, result: unknown): void {
    this.onmessage?.({ data: JSON.stringify({ id: this.sent.filter((one) => one.method === method).at(-1)!.id, result }) });
  }
}

async function connect(context: TestContext) {
  context.mock.timers.enable({ apis: ["setTimeout"] });
  Object.assign(globalThis, { window: globalThis, WebSocket: Socket });
  Socket.all = [];
  const client = new DaemonClient({ url: "ws://local", token: "t", onState: () => {}, onEvent: () => {} });
  client.start();
  const [socket] = Socket.all as [Socket];
  socket.onopen!();
  socket.answer("hello", { protocol: 1, clientId: "c", daemon: { name: "workyd", version: "" }, host: { os: "linux", hostname: "" } });
  await settle();
  assert.equal(client.state, "open");
  /** What became of a request so far. */
  const ask = (method: Parameters<DaemonClient["request"]>[0]) => {
    const asked = { was: "waiting" };
    (client.request as (method: string, params: object) => Promise<unknown>)(method, {})
      .then(() => { asked.was = "answered"; }, (error: { code: string }) => { asked.was = error.code; });
    return asked;
  };
  const pass = async (ms: number) => { context.mock.timers.tick(ms); await settle(); };
  return { client, socket, ask, pass };
}

test("what git may take long for is waited for as long as the daemon does", async (context) => {
  const { socket, ask, pass } = await connect(context);
  const slow = (["git.commit", "git.stage", "git.unstage", "git.discard", "worktree.create", "worktree.remove"] as const).map(ask);
  await pass(16 * MINUTE);
  assert.deepEqual(slow.map((one) => one.was), slow.map(() => "waiting"));
  const pull = ask("git.sync");
  await pass(13 * MINUTE);
  socket.answer("git.commit", { head: "h" });
  await settle();
  assert.equal(slow[0]!.was, "answered");
  await pass(15 * MINUTE); // 10 for the remote, 15 for the files, and the questions around them
  assert.equal(pull.was, "waiting");
});

test("a slow git costs its own request, and nobody the connection", async (context) => {
  const { client, socket, ask, pass } = await connect(context);
  const slow = ask("git.status");
  await pass(5 * MINUTE);
  assert.equal(slow.was, "timeout");
  assert.equal(socket.sent.at(-1)!.method, "session.list");
  const other = ask("session.rename");
  socket.answer("session.list", { sessions: [] });
  await settle();
  await pass(MINUTE);
  assert.equal(client.state, "open");
  socket.answer("git.status", {}); // nobody waits for it any more
  socket.answer("session.rename", {});
  await settle();
  assert.equal(other.was, "answered");
  assert.equal(Socket.all.length, 1);
});

test("a connection that says nothing at all is ended", async (context) => {
  const { client, socket, ask, pass } = await connect(context);
  const first = ask("git.status"), second = ask("git.diff"), waiting = ask("git.commit");
  await pass(5 * MINUTE);
  assert.deepEqual([first.was, second.was, waiting.was], ["timeout", "timeout", "waiting"]);
  assert.equal(socket.sent.filter((one) => one.method === "session.list").length, 1);
  await pass(20_000);
  assert.equal(client.state, "closed");
  assert.equal(waiting.was, "disconnected");
  await pass(1000);
  assert.equal(Socket.all.length, 2);
});

test("a request that may have opened something ends the connection, which closes it", async (context) => {
  for (const method of ["terminal.attach", "fs.watch", "agent.open", "agent.send"] as const) {
    context.mock.timers.reset();
    const { client, ask, pass } = await connect(context);
    const opened = ask(method as "fs.watch");
    await pass(1.5 * MINUTE);
    assert.equal(opened.was, "timeout");
    assert.equal(client.state, "closed", method);
  }
});
