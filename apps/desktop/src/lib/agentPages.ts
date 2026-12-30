// The part of a conversation that is kept here. It can have thousands of steps:
// the last ones follow what happens, older ones are read as the user goes up,
// and what is far from the screen is dropped and read again when it is needed.

import type { AgentChanged, AgentStep } from "@worky/protocol";

import type { Gap } from "./agentRows.ts";

/** How much is kept, in steps and in characters. */
export const MOST = { steps: 600, chars: 3_000_000, tail: 300 };
/** What a line is taken to be high before it was drawn. */
const LINE = 36;

interface Page {
  key: string;
  /** What reads it: the steps that end before this place. The last page has none, and follows. */
  cursor?: string;
  /** Null while it is dropped. */
  steps: AgentStep[] | null;
  /** How high it was, or is taken to be. */
  height: number;
  /** Something may be missing in front of it: it reaches back to what is known, however far that is. */
  open?: boolean;
}

const weigh = (step: AgentStep): number => 200 + (step.text?.text.length ?? 0) +
  (step.tool ? (step.tool.input?.text.length ?? 0) + (step.tool.output?.text.length ?? 0) + (step.tool.patch?.text.length ?? 0) : 0);
const byPos = (a: AgentStep, b: AgentStep) => a.pos - b.pos;
/** The place of the last step that is so, or -1. */
function lastAt(steps: readonly AgentStep[], is: (step: AgentStep) => boolean): number {
  let at = steps.length - 1;
  while (at >= 0 && !is(steps[at]!)) at--;
  return at;
}

export interface Read {
  steps: AgentStep[];
  before?: string;
}

export class Pages {
  private pages: Page[] = [];
  private count = 0;
  private readonly weights = new WeakMap<AgentStep, number>();
  /** Leads to the steps before all of these, if there are any. */
  before: string | undefined;

  private page(steps: AgentStep[] | null, cursor?: string, height = 0): Page {
    return { key: "page-" + ++this.count, cursor, steps, height };
  }

  private get tail(): Page | undefined { return this.pages.at(-1); }

  /** Everything, in order. What is dropped is a gap. */
  items(): (AgentStep | Gap)[] {
    return this.pages.flatMap((page): (AgentStep | Gap)[] => page.steps ?? [{ gap: page.key, height: page.height }]);
  }

  size(): { steps: number; chars: number } {
    let steps = 0;
    let chars = 0;
    for (const page of this.pages) for (const step of page.steps ?? []) {
      let weight = this.weights.get(step);
      if (weight === undefined) this.weights.set(step, weight = weigh(step));
      steps++;
      chars += weight;
    }
    return { steps, chars };
  }

  /** Begins anew with the last steps. */
  reset({ steps, before }: Read): void {
    this.pages = [this.page([...steps].sort(byPos))];
    this.before = before;
  }

  /** Takes in what has changed. */
  change({ steps = [], append = [], gone = [] }: Pick<AgentChanged, "steps" | "append" | "gone">): void {
    const tail = this.tail;
    if (!tail) return this.reset({ steps });
    const next = new Map<Page, AgentStep[]>();
    const of = (page: Page) => next.get(page) ?? next.set(page, [...page.steps!]).get(page)!;
    const find = (id: string): [Page, number] | undefined => {
      for (const page of [...this.pages].reverse()) {
        const at = (next.get(page) ?? page.steps)?.findIndex((step) => step.id === id) ?? -1;
        if (at >= 0) return [page, at];
      }
    };
    for (const step of steps) {
      const known = find(step.id);
      if (known) {
        const [page, at] = known;
        const list = of(page);
        const moved = list[at]!.pos !== step.pos;
        list[at] = step;
        if (moved) list.sort(byPos);
        continue;
      }
      const list = of(tail);
      // One from before is in a page that was dropped, or was never read. It is new when that is.
      if (list.length && step.pos < list[0]!.pos && (this.pages.length > 1 || this.before)) continue;
      const at = lastAt(list, (other) => other.pos <= step.pos) + 1;
      list.splice(at, 0, step);
    }
    for (const { id, text } of append) {
      const known = find(id);
      if (!known) continue;
      const [page, at] = known;
      const was = of(page)[at]!;
      const all = (was.text?.text ?? "") + text;
      of(page)[at] = { ...was, text: { ...was.text, text: all, lines: all.split("\n").length } };
    }
    for (const id of gone) {
      const known = find(id);
      if (known) of(known[0]).splice(known[1], 1);
    }
    for (const [page, list] of next) page.steps = list;
  }

  /** Puts older steps in front. */
  older(cursor: string, { steps, before }: Read): void {
    if (cursor !== this.before) return;
    this.before = before;
    this.pages.unshift(this.page(steps, cursor));
  }

  /** What reads a gap again. */
  cursorOf(key: string): string | undefined {
    const page = this.pages.find((page) => page.key === key);
    return page && !page.steps ? page.cursor : undefined;
  }

  /** Fills a gap. */
  fill(key: string, { steps, before }: Read): void {
    const at = this.pages.findIndex((page) => page.key === key);
    const page = this.pages[at];
    if (!page || page.steps) return;
    if (!page.open) { page.steps = steps; return; }
    // What comes after the last step that is known. A step can have another id
    // since the connection was lost, and its time says then where it belongs.
    const known = new Set(this.pages.flatMap((other) => other.steps ?? []).map((step) => step.id));
    const last = this.pages.slice(0, at).filter((other) => other.steps?.length).at(-1)?.steps!.at(-1);
    const same = lastAt(steps, (step) => step.id === last?.id);
    const from = !last ? 0 : (same >= 0 ? same : lastAt(steps, (step) => known.has(step.id) || step.at <= last.at)) + 1;
    page.steps = steps.slice(from);
    page.open = false;
    if (!from && before && steps.length) {
      const rest = this.page(null, before, LINE * 20);
      rest.open = true;
      this.pages.splice(at, 0, rest);
    }
  }

  /**
   * Goes on from the last steps as they are now, which were just read. What the
   * user looks at stays where it is, with a gap behind it. `near` is the id of a
   * step on the screen, or nothing when that is at the end.
   */
  renew(read: Read, near?: string): void {
    const at = near ? this.pages.findIndex((page) => page.steps?.some((step) => step.id === near)) : -1;
    if (at < 0) return this.reset(read);
    const page = this.pages[at]!;
    const fresh = this.page([...read.steps].sort(byPos));
    const kept = this.pages.slice(0, at + 1);
    if (!page.cursor) {
      // Of the page that followed, what is on the screen and a little more is enough.
      const steps = page.steps!;
      const most = steps.findIndex((step) => step.id === near) + 100;
      const joint = steps.findIndex((step) => step.id === fresh.steps![0]?.id);
      if (joint < 0 && !read.before) return this.reset(read);
      page.steps = steps.slice(0, joint < 0 ? most : Math.min(joint, most));
      if (joint >= 0 && joint <= most) {
        this.pages = [...kept.filter((page) => page.steps?.length !== 0), fresh];
        return;
      }
    }
    if (read.before) {
      const between = this.page(null, read.before, LINE * 20);
      between.open = true;
      kept.push(between);
    }
    this.pages = [...kept, fresh];
  }

  /** Whether the last page has grown so much that it is time to renew. */
  get long(): boolean { return (this.tail?.steps?.length ?? 0) > MOST.tail; }

  /**
   * Drops pages while there is more than enough, the ones farthest from the
   * screen first. `first` and `last` are the ids of steps on the screen, and
   * `heightOf` says how high the lines of some steps are. True when there was any.
   */
  trim(first: string | undefined, last: string | undefined, heightOf: (steps: readonly AgentStep[]) => number): boolean {
    const at = (id: string | undefined, other: number) => {
      const found = id === undefined ? -1 : this.pages.findIndex((page) => page.steps?.some((step) => step.id === id));
      return found < 0 ? other : found;
    };
    const from = at(first, this.pages.length - 1);
    const to = Math.max(from, at(last, from));
    let dropped = false;
    for (;;) {
      const { steps, chars } = this.size();
      if (steps <= MOST.steps && chars <= MOST.chars) return dropped;
      // One without a way back to it can only go into an open gap behind it.
      const far = this.pages.map((page, i) => ({ page, i, away: i < from ? from - i : i > to ? i - to : 0 }))
        .filter(({ page, i, away }) => away > 1 && page.steps && i < this.pages.length - 1 && (page.cursor || this.pages[i + 1]!.open))
        .sort((a, b) => b.away - a.away)[0];
      if (!far) return dropped;
      const { page, i } = far;
      page.height = heightOf(page.steps!);
      dropped = true;
      if (page.cursor) { page.steps = null; continue; }
      this.pages[i + 1]!.height += page.height;
      this.pages.splice(i, 1);
      return this.trim(first, last, heightOf) || dropped;
    }
  }
}
