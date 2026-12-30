import { demo } from './core/demo.mjs'
import { decodeLink } from './core/pairing.mjs'
import { toByteArray } from 'base64-js'

export const agents = { codex: 'Codex', claude: 'Claude', gemini: 'Gemini', agy: 'Antigravity' }
export type Agent = keyof typeof agents
export type Tree = {
  project: string
  cwd: string
  title?: string
  branch: string
  foreign?: boolean
  projectId?: string
}
export type Summary = {
  desktop?: boolean
  monitorPending?: boolean
  offline?: boolean
  model?: string
  effort?: string
  limited?: boolean
  asleep?: boolean
  managed?: boolean
  resumable?: boolean
  readable?: boolean
  account?: string
  id: string
  agent: Agent
  name: string
  cwd: string
  last?: string
  busy: boolean
  waiting: number
  ready: boolean
  version?: number
  updated: number
}
export type Model = { id: string; label: string; efforts: string[]; image?: boolean; default?: string }
export type Approval = {
  native?: boolean
  here?: boolean
  taskId?: string
  incomplete?: boolean
  optional?: boolean
  options?: { id: string; decision: string; rule?: string; scope?: string; mode?: string; reply?: boolean }[]
  key: string
  label: string
  detail: string
  choices: string[]
  questions?: {
    question: string
    id: string
    many?: boolean
    other?: boolean
    options?: { id?: string; label: string; text?: string }[]
  }[]
}
export type Line =
  | { text: string; mine?: boolean; at?: number; id?: string; truncated?: boolean }
  | { at: number; title: string; output?: string; status: string; id?: string; truncated?: boolean }
export type Session = Summary & {
  can?: string[]
  terminalId?: string
  conversation?: string
  moveConversation?: string
  draftOnPc?: boolean
  canMoveAccount?: boolean
  updateRequired?: boolean
  doing?: string
  context?: { tokens: number; usedPercent: number }
  timeline?: Line[]
  tasks?: {
    id: string
    type: string
    title: string
    name: string
    state: string
    tokens?: number
    tools?: number
  }[]
  model: string
  effort: string
  models: Model[]
  runId?: string
  steer: boolean
  accepted?: string[]
  messages: { text: string; mine?: boolean; at?: number; id?: string }[]
  steps: { title: string; at: number; status: string; output?: string }[]
  pending: Approval[]
  queue: { id: string; text: string; effort?: string; fixed?: boolean; retry?: boolean }[]
}
export type Snapshot = {
  features?: { agents: Agent[]; teams: boolean; runs: boolean; accounts: boolean }
  host: string
  instance?: string
  revision: number
  trees: Tree[]
  list: Summary[]
  active?: Session
  pty?: boolean
  watch?: unknown
}
export type Bridge = {
  connected(): Promise<boolean>
  pair(address: string, code: string): Promise<string>
  request(body: string): Promise<{ status: number; body: string; route: string }>
  requestMonitored?(body: string, expected: number): Promise<{ status: number; body: string; route: string }>
  clear(): Promise<void>
  report(running: number, waiting: number, enabled: boolean): Promise<void>
  stopMonitoring(): Promise<void>
  alerts(): Promise<boolean>
}
export type Draft = {
  text: string
  photo: string
  mode: 'queue' | 'steer'
  model: string
  effort: string
  ref: null | { text: string }
  answers: Map<string, Map<string, string>>
  choosing?: boolean
  sending?: boolean
}
export function draft(): Draft {
  return { text: '', photo: '', mode: 'queue', model: '', effort: '', ref: null, answers: new Map() }
}

export class ApiError extends Error {
  constructor(message: string, status: number) {
    super(message)
    this.status = status
  }
  status: number
}
export class Client {
  bridge: Bridge | null
  sample: boolean
  route = ''
  closed = false
  monitorSends?: (id: string) => number
  private nativeSync?: Promise<unknown>
  revoked = () => {}
  constructor(bridge: Bridge | null, sample = false) {
    this.bridge = bridge
    this.sample = sample
  }
  async pair(link: string, code?: string) {
    if (!this.bridge) throw Error('PC 연결은 Worky 전용 앱에서 사용할 수 있어요.')
    const target =
      code === undefined
        ? decodeLink(link, (raw: string) => {
            if (raw.length % 4 === 1) throw Error()
            return String.fromCharCode(...toByteArray(raw.padEnd(Math.ceil(raw.length / 4) * 4, '=')))
          })
        : { address: link.trim(), code: code.trim() }
    this.route = await this.bridge.pair(target.address, target.code)
  }
  async api<T>(op: string, args: object = {}, path?: (route: string) => void): Promise<T> {
    if (this.closed) throw Error('연결이 종료됐어요.')
    const request = { ...args, op }
    if (this.sample) return (await demo(request)) as T
    if (!this.bridge) throw Error('PC 연결 모듈을 찾지 못했어요.')
    const body = JSON.stringify(request)
    const bridge = this.bridge
    // Both native transports persist routes before returning the sync reply.
    // Serialize these requests, while allowing sends and PTY traffic to proceed.
    const issue = () => {
      if (this.closed) throw Error('연결이 종료됐어요.')
      if ((op === 'send' || op === 'resumeQueue') && this.monitorSends && bridge.requestMonitored)
        return bridge.requestMonitored(body, this.monitorSends('id' in args ? String(args.id) : ''))
      return bridge.request(body)
    }
    const pending = op === 'sync' && this.nativeSync ? this.nativeSync.then(issue, issue) : issue()
    if (op === 'sync') this.nativeSync = pending
    let r
    try {
      r = await pending
    } finally {
      if (this.nativeSync === pending) this.nativeSync = undefined
    }
    if (this.closed) throw Error('이전 연결의 응답입니다.')
    if (r.status === 401) {
      this.closed = true
      this.revoked()
      throw Error('기기 등록이 해제됐어요.')
    }
    let data
    try {
      data = JSON.parse(r.body)
    } catch {
      throw Error('PC에서 올바른 응답을 받지 못했어요.')
    }
    if (r.status !== 200) throw new ApiError(data?.error || 'PC 연결을 확인하세요.', r.status)
    if (r.route) path?.(r.route)
    return data
  }
  async disconnect(localOnly = false) {
    if (!this.sample && !localOnly) await this.api('forget')
    if (!this.sample) await this.bridge?.clear()
    this.closed = true
  }
}

// A different conversation can share the exact same server revision.
// Only a full sync for that conversation can replace the selected thread.
export class Sync {
  private serial = 0
  private busy = false
  private selected?: string
  private last?: Snapshot
  invalidate() {
    this.serial++
    this.busy = false
  }
  async read(client: Client, id: string, force = false, refresh = false, watch?: string, answering = false) {
    if (this.busy && !force) return
    const n = ++this.serial
    this.busy = true
    try {
      const cached = this.selected === id && !force ? this.last : undefined
      let route = client.route
      const result = await client.api<Snapshot & { same?: boolean }>(
        'sync',
        {
          id,
          instance: cached?.instance,
          revision: cached?.revision ?? -1,
          refresh,
          watch,
          ...(answering ? { answering: true } : {}),
        },
        (value) => {
          route = value
        },
      )
      if (n !== this.serial) return
      if (!result.same) {
        this.selected = id
        this.last = result
      }
      client.route = route
      return { state: this.last, watch: result.watch, route }
    } catch (error) {
      if (n === this.serial) throw error
    } finally {
      if (n === this.serial) this.busy = false
    }
  }
}
