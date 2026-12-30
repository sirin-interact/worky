import type { Client, Session, Snapshot, Summary } from './protocol'

// Only accepted server replies advance the widget timestamp. A send can finish
// after the screen was unmounted, before the next foreground poll.
export class Activity {
  private enabled = false
  private last?: { running: number; waiting: number; time: number }
  private sessions = new Map<string, Summary>()
  private instance?: string
  private client: Client
  private onError: (e: unknown) => void
  private chain = Promise.resolve()
  constructor(client: Client, onError: (e: unknown) => void) {
    this.client = client
    this.onError = onError
  }
  private enqueue(task: () => Promise<void>) {
    const client = this.client
    this.chain = this.chain
      .then(async () => {
        if (!client.closed && client.bridge) await task()
      })
      .catch((e) => {
        this.last = undefined
        this.onError(e)
      })
    return this.chain
  }
  configure(enabled: boolean) {
    this.enabled = enabled
    this.client.monitorSends = enabled
      ? (id) => {
          // A queued message in a busy session does not start another session.
          let expected = 1
          for (const item of this.sessions.values())
            if (item.id !== id && (item.busy || item.monitorPending)) expected++
          return expected
        }
      : undefined
    this.last = undefined
    if (!enabled) return this.enqueue(() => this.client.bridge!.stopMonitoring())
  }
  synced(data: Snapshot) {
    this.instance = data.instance
    this.sessions = new Map(data.list.map((x) => [x.id, x]))
    return this.publish()
  }
  sent(session: Session, instance?: string) {
    if (instance !== this.instance || (!session.busy && !session.monitorPending)) return
    const old = this.sessions.get(session.id)
    if (!old || (old.version ?? -1) > (session.version ?? -1)) return
    this.sessions.set(session.id, session)
    return this.publish()
  }
  resume() {
    this.last = undefined
  }
  private publish() {
    let running = 0,
      waiting = 0
    for (const item of this.sessions.values()) {
      if (item.busy || item.monitorPending) running++
      if (item.waiting) waiting++
    }
    const now = Date.now()
    if (
      this.last &&
      this.last.running === running &&
      this.last.waiting === waiting &&
      now - this.last.time < 60000
    )
      return
    this.last = { running, waiting, time: now }
    const enabled = this.enabled
    return this.enqueue(async () => {
      if (this.enabled === enabled) await this.client.bridge!.report(running, waiting, enabled)
    })
  }
}
