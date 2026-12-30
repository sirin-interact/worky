import assert from "node:assert/strict";
import test from "node:test";

import type { AgentStep } from "@worky/protocol";

import { MOST, Pages, type Read } from "./agentPages.ts";
import { isGap } from "./agentRows.ts";

const at = (n: number) => new Date(Date.UTC(2026, 0, 1) + n * 1000).toISOString();
const step = (n: number, more: Partial<AgentStep> = {}): AgentStep =>
  ({ id: "s" + n, pos: n * 10, kind: "text", state: "done", at: at(n), text: { text: "step " + n, lines: 1 }, ...more });

/** A daemon that has a conversation, and gives it as workyd does. */
class Talk {
  steps: AgentStep[] = [];
  read = 0;
  add(n: number) { for (let i = 0; i < n; i++) this.steps.push(step(this.steps.length)); return this.steps.slice(-n); }
  last(limit = 60, end = this.steps.length): Read {
    this.read++;
    const from = Math.max(0, end - limit);
    return { steps: this.steps.slice(from, end), ...(from ? { before: String(from) } : {}) };
  }
  more(before: string, limit = 60): Read { return this.last(limit, Number(before)); }
}
const names = (pages: Pages) => pages.items().map((item) => (isGap(item) ? "-" : item.id));
const numbers = (from: number, to: number) => Array.from({ length: to - from }, (_, i) => "s" + (from + i));
const high = (steps: readonly unknown[]) => steps.length * 30;
const start = (n: number) => {
  const talk = new Talk();
  talk.add(n);
  const pages = new Pages();
  pages.reset(talk.last());
  const up = () => { const cursor = pages.before!; pages.older(cursor, talk.more(cursor)); };
  return { talk, pages, up };
};

test("steps stand by their place, whatever order they come in", () => {
  const pages = new Pages();
  pages.reset({ steps: [step(3), step(1)] });
  pages.change({ steps: [step(2), step(5)] });
  pages.change({ steps: [step(4), step(0)] });
  assert.deepEqual(names(pages), numbers(0, 6));
  // The same one again takes the place of what there was.
  pages.change({ steps: [step(2, { state: "failed" })] });
  assert.equal((pages.items()[2] as AgentStep).state, "failed");
  assert.equal(pages.items().length, 6);
});

test("text goes to the end of its step, after the steps of the same event", () => {
  const pages = new Pages();
  pages.reset({ steps: [step(1)] });
  const was = pages.items()[0];
  pages.change({ steps: [step(2, { state: "running", text: { text: "a", lines: 1 } })], append: [{ id: "s2", text: "b\n" }, { id: "s2", text: "c" }, { id: "gone", text: "x" }] });
  assert.deepEqual((pages.items()[1] as AgentStep).text, { text: "ab\nc", lines: 2 });
  assert.equal(pages.items()[0], was, "what did not change is the same object");
  pages.change({ steps: [step(2, { text: { text: "whole", lines: 1 } })] });
  assert.equal((pages.items()[1] as AgentStep).text!.text, "whole");
  pages.change({ gone: ["s1", "never"] });
  assert.deepEqual(names(pages), ["s2"]);
});

test("a step of a page that is not here is left out", () => {
  const { pages, talk } = start(200);
  pages.change({ steps: [talk.steps[3]!] });
  assert.deepEqual(names(pages), numbers(140, 200));
});

test("going up reads a page at a time, and there is an end to it", () => {
  const { pages, up } = start(150);
  up();
  pages.older("60", { steps: [step(999)] }); // an answer that is late
  assert.deepEqual(names(pages), numbers(30, 150));
  up();
  assert.deepEqual(names(pages), numbers(0, 150));
  assert.equal(pages.before, undefined);
});

test("no more than a number of steps is kept, and what was dropped comes back as it was", () => {
  const { pages, talk, up } = start(5000);
  let most = 0;
  while (pages.before) {
    up();
    const first = (pages.items().find((item) => !isGap(item)) as AgentStep).id;
    pages.trim(first, first, high);
    most = Math.max(most, pages.size().steps);
  }
  assert.ok(most <= MOST.steps, String(most));
  const gaps = pages.items().filter(isGap);
  assert.equal(pages.size().steps + gaps.length * 60, 5000, "every step is there or in a gap");
  assert.equal(gaps[0]!.height, 60 * 30);
  // Down again, page after page.
  let near = "s0";
  for (;;) {
    const items = pages.items();
    const gap = items.slice(items.findIndex((item) => !isGap(item) && item.id === near)).find(isGap);
    if (!gap) break;
    pages.fill(gap.gap, talk.more(pages.cursorOf(gap.gap)!));
    near = (pages.items()[items.indexOf(gap)] as AgentStep).id;
    pages.trim(near, near, high);
    assert.ok(pages.size().steps <= MOST.steps);
  }
  const end = names(pages);
  const kept = end.lastIndexOf("-") + 1;
  assert.deepEqual(end.slice(kept), numbers(5000 - (end.length - kept), 5000));
});

test("at the end, a page that has grown is read anew", () => {
  const { pages, talk } = start(100);
  pages.change({ steps: talk.add(MOST.tail) });
  assert.ok(pages.long);
  pages.renew(talk.last());
  assert.deepEqual(names(pages), numbers(340, 400));
  assert.equal(pages.before, "340");
  assert.ok(!pages.long);
});

test("further up nothing moves when the last page is read anew, and the way down has no hole", () => {
  const { pages, talk, up } = start(400);
  up();
  up();
  pages.change({ steps: talk.add(500) });
  const near = "s300"; // in a page that was read
  const before = names(pages).slice(0, names(pages).indexOf(near) + 1);
  pages.renew(talk.last(), near);
  assert.deepEqual(names(pages).slice(0, before.length), before);
  assert.ok(pages.size().steps < 300);
  while (names(pages).includes("-")) {
    const gap = pages.items().filter(isGap)[0]!;
    pages.fill(gap.gap, talk.more(pages.cursorOf(gap.gap)!));
  }
  assert.deepEqual(names(pages), numbers(220, 900));
});

test("the page that followed is kept where the user looks at it", () => {
  const { pages, talk } = start(100);
  pages.change({ steps: talk.add(700) });
  pages.renew(talk.last(), "s120");
  assert.deepEqual(names(pages), [...numbers(40, 220), "-", ...numbers(740, 800)]);
  // Far from it, it goes into the gap, which then leads back to what is known.
  for (const cursor of ["40"]) pages.older(cursor, talk.more(cursor));
  while (names(pages).includes("-")) {
    const gap = pages.items().filter(isGap)[0]!;
    pages.fill(gap.gap, talk.more(pages.cursorOf(gap.gap)!));
  }
  assert.deepEqual(names(pages), numbers(0, 800));
});

test("after a lost connection nothing is there twice", () => {
  const { pages, talk } = start(30);
  // What was seen while it was written has had another id.
  pages.change({ steps: [step(30, { id: "live" })] });
  talk.add(2);
  pages.renew(talk.last(), "s5");
  assert.deepEqual(names(pages), numbers(0, 32));

  const long = start(300);
  long.pages.change({ steps: [step(300, { id: "live" })] });
  long.talk.add(200);
  long.pages.renew(long.talk.last(), "s250");
  while (names(long.pages).includes("-")) {
    const gap = long.pages.items().filter(isGap)[0]!;
    long.pages.fill(gap.gap, long.talk.more(long.pages.cursorOf(gap.gap)!));
  }
  assert.deepEqual(names(long.pages), [...numbers(240, 300), "live", ...numbers(301, 500)]);
});
