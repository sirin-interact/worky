import { signal } from "@preact/signals";
import type { Run, RunPlan, RunReceipt, RunTask } from "@worky/protocol";
import type { DaemonClient } from "./daemon.ts";
import { load, save } from "./util.ts";

export const activeRuns = signal<Record<string, Run[]>>({});
const feeds = new Map<string, RunFeed>();

/** The key of the task each run was started from, by the id of the run. The daemon only knows the commit. */
export const origins = signal<Record<string, string>>(load("runOrigins", {}));
export function rememberOrigin(runId: string, task: string): void {
  origins.value = { ...Object.fromEntries(Object.entries(origins.peek()).slice(-50)), [runId]: task };
  save("runOrigins", origins.peek());
}

export function needsAnswer(task: RunTask): boolean {
  const d = task.attempt?.decision;
  return !!d && !d.answer && (task.status === "waiting_input" ||
    (task.status === "running" && !!d.async) ||
    (task.status === "awaiting_approval" && !!d.artifactId && d.artifactId === task.attempt?.outputSHA));
}

// One feed per connection. Hints may precede a response, arrive in bursts or
// skip intermediate states. Fetch the authoritative snapshot once per burst.
export class RunFeed {
  private readonly latest = new Map<string, Run>();
  private readonly wanted = new Map<string, number>();
  private readonly reading = new Set<string>();
  private closed = false;
  private readonly client: Pick<DaemonClient, "request">;
  private readonly publish: (runs: Run[]) => void;
  private readonly fail: (err: unknown) => void;
  constructor(client: Pick<DaemonClient, "request">, publish: (runs: Run[]) => void, fail: (err: unknown) => void) {
    this.client = client;
    this.publish = publish;
    this.fail = fail;
  }

  async start(openOnly = false) {
    try {
      await this.client.request("run.subscribe");
      let before: number | undefined;
      do {
        if (this.closed) return;
        const page = await this.client.request("run.list", { before, ...(openOnly ? { openOnly } : {}) });
        for (const r of page.runs) {
          if (!r.released && (r.status === "attention" || r.status === "running" || r.scoped)) this.changed({ runId: r.id, seq: r.seq });
        }
        before = page.next;
      } while (before);
    } catch (err) { if (!this.closed) this.fail(err); }
  }

  changed({ runId, seq }: RunReceipt) {
    if (this.closed || seq <= (this.latest.get(runId)?.seq ?? 0)) return;
    this.wanted.set(runId, Math.max(this.wanted.get(runId) ?? 0, seq));
    if (!this.reading.has(runId)) void this.refresh(runId);
  }

  private async refresh(runId: string) {
    this.reading.add(runId);
    try {
      while (!this.closed && this.wanted.has(runId)) {
        this.wanted.delete(runId);
        const r = await this.client.request("run.get", { runId });
        if (this.closed) return;
        if ((this.wanted.get(runId) ?? 0) > r.seq) continue;
        this.wanted.delete(runId);
        if (r.released || (!r.scoped && !["running", "attention"].includes(r.status))) this.latest.delete(runId);
        else this.latest.set(runId, r);
        this.publish([...this.latest.values()]);
      }
    } catch (err) { if (!this.closed) this.fail(err); }
    finally { this.reading.delete(runId); }
  }

  stop() { this.closed = true; }
}

export function watchRuns(id: string, client?: DaemonClient, fail: (err: unknown) => void = () => {}) {
  feeds.get(id)?.stop();
  feeds.delete(id);
  if (activeRuns.peek()[id]) {
    const next = { ...activeRuns.peek() };
    delete next[id];
    activeRuns.value = next;
  }
  if (!client?.hello?.storeId || !client.hello.capabilities?.includes("orchestration.v1")) return;
  const feed = new RunFeed(client, (runs) => { activeRuns.value = { ...activeRuns.peek(), [id]: runs }; }, fail);
  feeds.set(id, feed);
  void feed.start(client.hello.capabilities.includes("run.list.openOnly"));
}

// An ambiguous timeout must never cause a second launch. Recover the
// original receipt by id instead of resubmitting with a different key.
export async function submitPlan(client: DaemonClient, plan: RunPlan): Promise<RunReceipt> {
  const hello = client.hello;
  const storeId = hello?.storeId;
  if (!storeId || !hello?.capabilities?.includes("run.strictPaths")) throw new Error("Run support unavailable");
  const commandId = crypto.randomUUID();
  const created = await client.request("run.create", { commandId, storeId, plan }).catch(async (err) => {
    if (err?.code !== "timeout" || client.hello !== hello) throw err;
    return client.request("command.get", { commandId });
  });
  if (client.hello !== hello) throw new Error("Device reconnected. Check the saved task.");
  const startId = crypto.randomUUID();
  return client.request("run.start", { commandId: startId, storeId, runId: created.runId, expectedSeq: created.seq }).catch(async (err) => {
    if (err?.code !== "timeout" || client.hello !== hello) throw err;
    return client.request("command.get", { commandId: startId });
  });
}

/**
 * Stops a run. The daemon takes nothing that was decided on an older state of
 * it. A run goes on while its user makes up their mind, which changes nothing
 * about stopping it.
 */
export async function cancelRun(client: Pick<DaemonClient, "request">, storeId: string, run: Pick<Run, "id" | "seq">): Promise<RunReceipt> {
  for (let { seq } = run, left = 5; ; left--) {
    try {
      return await client.request("run.cancel", { storeId, commandId: crypto.randomUUID(), runId: run.id, expectedSeq: seq });
    } catch (error) {
      if ((error as { code?: string }).code !== "conflict" || !left) throw error;
      const now = await client.request("run.get", { runId: run.id });
      // It ended by itself, or somebody else was first.
      if (now.status === "succeeded" || now.status === "cancelled") return { runId: now.id, seq: now.seq };
      seq = now.seq;
    }
  }
}

export function runChanged(hostId: string, hint: RunReceipt) {
  feeds.get(hostId)?.changed(hint);
}
