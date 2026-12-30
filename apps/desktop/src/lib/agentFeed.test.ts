import assert from "node:assert/strict";
import test from "node:test";

import type { AgentStatus, AgentStep } from "@worky/protocol";

import { agentChanged, agentOutput, agentsLost, Feed, Follow } from "./agentFeed.ts";
import { isGap } from "./agentRows.ts";

const step = (n: number, more: Partial<AgentStep> = {}): AgentStep => ({ id: "s" + n, pos: n, kind: "text", state: "done", at: new Date(n * 1000).toISOString(), text: { text: String(n), lines: 1 }, ...more });
const status = (conversation: string) => ({ conversation, asks: [], queue: [] }) as unknown as AgentStatus;
const ids = (feed: Feed) => feed.items.value.map((item) => (isGap(item) ? "-" : item.id)).join(" ");

/** Answers only when it is told to, so that answers and events can cross. */
class Slow {
  calls: { method: string; params: any; answer: (result: unknown) => Promise<void>; refuse: (code: string) => Promise<void> }[] = [];
  request = (method: string, params: any) => new Promise<any>((resolve, reject) => {
    const settle = () => new Promise<void>((next) => setTimeout(next));
    this.calls.push({ method, params, answer: (result) => { resolve(result); return settle(); }, refuse: (code) => { reject(Object.assign(new Error(code), { code })); return settle(); } });
  });
  last(method: string) { return this.calls.filter((call) => call.method === method).at(-1)!; }
  count(method: string) { return this.calls.filter((call) => call.method === method).length; }
}
const made = async () => {
  const client = new Slow();
  const feed = new Feed(client as any, "session");
  void feed.open();
  await client.last("agent.open").answer({ view: 1, status: status("c1"), steps: [step(1), step(2)], before: "b", tasks: [] });
  return { client, feed };
};

test("a feed follows its own conversation, and no other", async () => {
  const { client, feed } = await made();
  assert.equal(ids(feed), "s1 s2");
  assert.ok(feed.older.value);
  agentChanged(client as any, { view: 1, steps: [step(3, { state: "running" })], append: [{ id: "s3", text: "!" }] });
  agentChanged(client as any, { view: 2, steps: [step(9)] });
  assert.equal(ids(feed), "s1 s2 s3");
  assert.equal((feed.items.value[2] as AgentStep).text!.text, "3!");
  // Another conversation has begun.
  agentChanged(client as any, { view: 1, reset: true, status: status("c2"), steps: [step(20)] });
  assert.equal(ids(feed), "s20");
  assert.equal(feed.status.value!.conversation, "c2");
  assert.equal(feed.begun.value, 1);
  assert.ok(!feed.older.value);
});

test("a feed that is not shown any more is closed, also when it was only just being opened", async () => {
  const { client, feed } = await made();
  feed.close();
  assert.deepEqual(client.last("agent.close").params, { view: 1 });
  agentChanged(client as any, { view: 1, steps: [step(3)] });
  assert.equal(ids(feed), "s1 s2");

  const early = new Feed(client as any, "session");
  void early.open();
  early.close();
  await client.last("agent.open").answer({ view: 7, steps: [step(1)] });
  assert.deepEqual(client.last("agent.close").params, { view: 7 });
  assert.equal(ids(early), "");
});

test("over a new connection it opens again, and leaves the numbers of the old one alone", async () => {
  const { client, feed } = await made();
  agentsLost(client as any);
  const other = new Feed(client as any, "other");
  void other.open();
  await client.last("agent.open").answer({ view: 1, steps: [step(50)] });
  void feed.open();
  await client.last("agent.open").answer({ view: 2, status: status("c1"), steps: [step(1), step(2), step(3)] });
  assert.equal(client.count("agent.close"), 0);
  agentChanged(client as any, { view: 1, steps: [step(51)] });
  assert.equal(ids(other), "s50 s51");
  assert.equal(ids(feed), "s1 s2 s3");
});

test("the same page is not asked for twice, and a failure can be made good", async () => {
  const { client, feed } = await made();
  void feed.readOlder();
  void feed.readOlder();
  assert.equal(client.count("agent.more"), 1);
  await client.last("agent.more").refuse("unavailable");
  void feed.readOlder();
  assert.equal(client.count("agent.more"), 2);
  await client.last("agent.more").answer({ steps: [step(0)] });
  assert.equal(ids(feed), "s0 s1 s2");
  assert.ok(!feed.older.value);
});

test("a conversation that cannot be shown is told from a connection that is gone", async () => {
  const client = new Slow();
  const feed = new Feed(client as any, "session");
  void feed.open();
  await client.last("agent.open").refuse("disconnected");
  assert.equal(feed.state.value, "opening");
  void feed.open();
  await client.last("agent.open").refuse("not_found");
  assert.equal(feed.state.value, "failed");
});

test("an output is followed while it is looked at, and only its end is kept", async () => {
  const { client, feed } = await made();
  const follow = feed.follow("s2", 20);
  await client.last("agent.follow").answer({ view: 1, id: "s2", text: "one\n", more: "f/1" });
  agentOutput(client as any, { view: 1, id: "s2", text: "two\n" });
  assert.equal(follow.text.value, "one\ntwo\n");
  assert.equal(follow.more.value, "f/1");
  agentOutput(client as any, { view: 1, id: "s2", text: "three\nfour\nfive\n" });
  assert.equal(follow.text.value, "three\nfour\nfive\n");
  assert.ok(follow.cut);
  agentOutput(client as any, { view: 1, id: "s2", text: "later\n", skipped: true });
  assert.equal(follow.text.value, "later\n");
  feed.unfollow(follow);
  assert.deepEqual(client.last("agent.unfollow").params, { view: 1, id: "s2" });
  agentOutput(client as any, { view: 1, id: "s2", text: "more\n" });
  assert.equal(follow.text.value, "later\n");

  const wide = new Follow("x", 5);
  wide.add({ view: 1, id: "x", text: "0123456789" });
  assert.equal(wide.text.value, "56789");
});

test("a conversation that has grown long is read anew, once", async () => {
  const { client, feed } = await made();
  const steps = Array.from({ length: 400 }, (_, i) => step(10 + i));
  agentChanged(client as any, { view: 1, steps });
  agentChanged(client as any, { view: 1, steps: [step(500)] });
  assert.equal(client.count("agent.open"), 2);
  assert.equal(client.last("agent.open").params.sessionId, "session");
  await client.last("agent.open").answer({ view: 2, status: status("c1"), steps: steps.slice(-60), before: "x" });
  assert.equal(feed.size, 60);
  assert.deepEqual(client.last("agent.close").params, { view: 1 });
});
