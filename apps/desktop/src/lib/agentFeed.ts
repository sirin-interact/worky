// One conversation as it is on the screen. It is open at the daemon for as long
// as it is shown, and not a moment longer: a feed that nobody shows is closed,
// and with it goes all that was read.

import { batch, signal } from "@preact/signals";
import type { AgentChanged, AgentOutput, AgentStatus, AgentStep, AgentTask } from "@worky/protocol";

import type { DaemonClient } from "./daemon.ts";
import { Pages } from "./agentPages.ts";
import type { Gap } from "./agentRows.ts";

type Client = Pick<DaemonClient, "request">;

// The daemon numbers the views of each connection. A client can have one after
// the other, and a new one knows nothing of the numbers before.
const views = new WeakMap<Client, Map<number, Feed>>();
const viewsOf = (client: Client) => views.get(client) ?? views.set(client, new Map()).get(client)!;

/** Passes an event on to the conversation it is about. */
export function agentChanged(client: Client, data: AgentChanged): void {
  viewsOf(client).get(data.view)?.changed(data);
}
export function agentOutput(client: Client, data: AgentOutput): void {
  viewsOf(client).get(data.view)?.output(data);
}
/** Forgets the views of a connection that is gone. */
export function agentsLost(client: Client): void {
  views.delete(client);
}

/** The end of what a command puts out, while somebody looks at it. */
export class Follow {
  readonly text = signal("");
  /** What reads all there is, when there is more in front of the text. */
  readonly more = signal<string | undefined>(undefined);
  readonly ended = signal(false);
  /** Something in front of the text is not here. */
  cut = false;
  readonly id: string;
  private readonly most: number;

  constructor(id: string, most: number) {
    this.id = id;
    this.most = most;
  }

  begin(out: AgentOutput): void {
    this.cut = false;
    this.text.value = "";
    this.add(out);
    this.more.value = out.more;
  }

  add({ text, skipped, ended }: AgentOutput): void {
    let all = skipped ? text : this.text.peek() + text;
    if (skipped) this.cut = true;
    if (all.length > this.most) {
      const from = all.length - this.most;
      const line = all.indexOf("\n", from);
      // From the start of a line, unless the last one alone is too long.
      all = all.slice(line >= 0 && line < all.length - 1 ? line + 1 : from);
      this.cut = true;
    }
    this.text.value = all;
    if (ended) this.ended.value = true;
  }
}

export class Feed {
  readonly items = signal<readonly (AgentStep | Gap)[]>([]);
  readonly tasks = signal<readonly AgentTask[]>([]);
  readonly status = signal<AgentStatus | undefined>(undefined);
  /** There are older steps than these. */
  readonly older = signal(false);
  readonly state = signal<"opening" | "open" | "failed">("opening");
  /** Counts the conversations that were begun here, by another one than before. */
  readonly begun = signal(0);
  /** Where the daemon wants what is sent to the agent. */
  files: string | undefined;
  /** Tells the id of a step on the screen, or nothing when that is at the end. Set by who draws it. */
  near: () => string | undefined = () => undefined;

  private readonly client: Client;
  private readonly sessionId: string;
  private readonly agentId: string | undefined;
  private readonly limit: number | undefined;
  private readonly pages = new Pages();
  private readonly follows = new Set<Follow>();
  private readonly reading = new Set<string>();
  private view = -1;
  private run = 0;
  private opening = false;
  private closed = false;

  constructor(client: Client, sessionId: string, agentId?: string, limit?: number) {
    this.client = client;
    this.sessionId = sessionId;
    this.agentId = agentId;
    this.limit = limit;
  }

  /** Opens the conversation, or opens it again: over a new connection, or because it has grown long. */
  async open(): Promise<void> {
    if (this.closed) return;
    const run = ++this.run;
    this.opening = true;
    try {
      const got = await this.client.request("agent.open", { sessionId: this.sessionId, ...(this.agentId ? { agentId: this.agentId } : {}), ...(this.limit ? { limit: this.limit } : {}) });
      if (this.closed || run !== this.run) return this.leave(got.view);
      const was = this.view;
      this.view = got.view;
      const mine = viewsOf(this.client);
      // Over a new connection the old number can be anybody's.
      if (mine.get(was) === this) {
        mine.delete(was);
        this.leave(was);
      }
      mine.set(got.view, this);
      batch(() => {
        const near = this.items.peek().length ? this.near() : undefined;
        if (near) this.pages.renew(got, near);
        else this.pages.reset(got);
        this.files = got.files;
        if (!this.agentId) {
          this.status.value = got.status;
          this.tasks.value = got.tasks ?? [];
        }
        this.state.value = "open";
        this.publish();
      });
      for (const follow of this.follows) void this.begin(follow);
    } catch (error) {
      if (!this.closed && run === this.run && !["disconnected", "timeout"].includes((error as { code?: string }).code ?? "")) this.state.value = "failed";
    } finally {
      if (run === this.run) this.opening = false;
    }
  }

  close(): void {
    this.closed = true;
    this.follows.clear();
    const mine = viewsOf(this.client);
    if (mine.get(this.view) !== this) return;
    mine.delete(this.view);
    this.leave(this.view);
  }

  private leave(view: number): void {
    this.client.request("agent.close", { view }).catch(() => {});
  }

  private publish(): void {
    this.items.value = this.pages.items();
    this.older.value = !!this.pages.before;
  }

  changed(data: AgentChanged): void {
    // An older daemon tells where files go only to who opens a view after the agent takes them.
    const takes = !this.files && !this.agentId && !this.status.peek()?.can?.includes("send_files") && !!data.status?.can?.includes("send_files");
    batch(() => {
      if (data.status) this.status.value = data.status;
      if (data.reset) {
        this.pages.reset({ steps: data.steps ?? [], before: data.before });
        this.tasks.value = data.tasks ?? [];
        this.begun.value++;
        return this.publish();
      }
      if (data.steps || data.append || data.gone) {
        this.pages.change(data);
        this.publish();
      }
      if (data.tasks || data.gone) {
        const next = new Map(this.tasks.peek().map((task) => [task.id, task]));
        for (const task of data.tasks ?? []) next.set(task.id, task);
        for (const id of data.gone ?? []) next.delete(id);
        this.tasks.value = [...next.values()];
      }
    });
    if ((this.pages.long || takes) && !this.opening) void this.open();
  }

  /** Reads the steps before the first one. */
  async readOlder(): Promise<void> {
    const cursor = this.pages.before;
    if (cursor) await this.read(cursor, (got) => this.pages.older(cursor, got));
  }

  /** Reads again what was dropped. */
  async fill(gap: string): Promise<void> {
    const cursor = this.pages.cursorOf(gap);
    if (cursor) await this.read(cursor, (got) => this.pages.fill(gap, got));
  }

  private async read(cursor: string, take: (got: { steps: AgentStep[]; before?: string }) => void): Promise<void> {
    const { view } = this;
    if (view < 0 || this.reading.has(cursor)) return;
    this.reading.add(cursor);
    try {
      const got = await this.client.request("agent.more", { view, before: cursor });
      if (this.closed) return;
      take(got);
      this.publish();
    } catch {
      // It is asked for again when the user goes on.
    } finally {
      this.reading.delete(cursor);
    }
  }

  /** Drops what is far from the screen, when there is much. */
  trim(first: string | undefined, last: string | undefined, heightOf: (steps: readonly AgentStep[]) => number): void {
    if (this.pages.trim(first, last, heightOf)) this.publish();
  }

  get size(): number { return this.pages.size().steps; }

  /** Has the output of a command come in, of which the last characters are kept. */
  follow(id: string, most: number): Follow {
    const follow = new Follow(id, most);
    this.follows.add(follow);
    if (this.view >= 0) void this.begin(follow);
    return follow;
  }

  private async begin(follow: Follow): Promise<void> {
    const { view } = this;
    try {
      const out = await this.client.request("agent.follow", { view, id: follow.id });
      if (this.follows.has(follow) && view === this.view) follow.begin(out);
    } catch {
      // Then there is no output to show, and the step has it once it is done.
    }
  }

  unfollow(follow: Follow): void {
    if (!this.follows.delete(follow) || follow.ended.peek() || this.closed || this.view < 0) return;
    if ([...this.follows].some((other) => other.id === follow.id)) return;
    this.client.request("agent.unfollow", { view: this.view, id: follow.id }).catch(() => {});
  }

  output(data: AgentOutput): void {
    for (const follow of this.follows) if (follow.id === data.id) follow.add(data);
  }
}
