import { randomUUID } from 'node:crypto'
import path from 'node:path'

const norm = (p) => (process.platform === 'win32' ? path.normalize(p).toLowerCase() : path.normalize(p))
const program = (s) =>
  (s.command?.[0] || '')
    .split(/[\\/]/)
    .pop()
    .toLowerCase()
    .replace(/\.(cmd|exe|bat)$/, '')
const denied = () => Error('등록한 PC 프로젝트에서 사용할 수 없는 작업입니다.')
const text = (t) => (t?.text || '').replace(/\x1b\[[0-9;:]*m/g, '')
const time = (at) => Date.parse(at) || 0
const pcId = (id) => 'pc:' + id
const okId = (id) => typeof id === 'string' && /^[a-zA-Z0-9_-]{8,64}$/.test(id)
const clip = (s, n = 6000) => (s?.length > n ? s.slice(0, n) + '\n… PC에서 전체 보기' : s)
function decision(task) {
  const a = task.attempt,
    d = a?.decision
  if (!d || d.answer) return
  if (
    d.artifactId
      ? task.status === 'awaiting_approval' && d.artifactId === a.outputSHA
      : task.status === 'waiting_input' || (task.status === 'running' && d.async)
  ) {
    return { id: d.id, artifactId: d.artifactId, question: d.question, manual: d.manual }
  }
}
const incomplete = (a) => [a.text, a.tool?.input, a.tool?.patch].some((part) => !!part?.more)
const blocksStop = (a) => !a.optional && (!a.taskId || !a.here)
const movable = (s) => program(s) === 'claude' && !!s.conversation && !s.managed
const summary = (s, cwd, status, last, offline = false) => {
  const ended = s.status === 'exited'
  const waiting =
    ended || offline
      ? 0
      : Math.max(
          Number(s.state === 'waiting'),
          (status?.asks?.filter((a) => !a.optional).length ??
            s.agents?.filter((a) => a.waiting).length ??
            0) + Number(!!s.question),
        )
  return {
    id: pcId(s.id),
    desktop: true,
    cwd,
    agent: program(s),
    name: s.title || s.name || program(s),
    updated: Math.max(time(s.createdAt), time(s.stateAt), time(s.activityAt), time(last?.at)),
    model: status?.model || s.model,
    effort: status?.effort || '',
    last: clip(text(last?.text) || last?.title, 150),
    account: s.account,
    limited: !!s.limited,
    asleep: !!s.asleep,
    managed: !!s.managed,
    resumable: !!(s.asleep || s.conversation),
    readable: !!s.readable,
    ready: !ended && !offline,
    offline,
    waiting,
    busy: !ended && !offline && !!(waiting || status?.now || s.state === 'working' || s.activity === 'busy'),
  }
}
function steps(rows) {
  if (!rows) return []
  return rows.slice(-120).map((x) => {
    const tool = x.tool
    const truncated = !!(x.text?.more || tool?.output?.more || tool?.patch?.more)
    if (['text', 'prompt'].includes(x.kind))
      return {
        id: x.id,
        mine: x.kind === 'prompt',
        truncated,
        text: clip(text(x.text) || x.title || (x.images ? '[사진]' : ''), 24000),
      }
    return {
      id: x.id,
      at: time(x.at),
      status: x.state,
      truncated,
      title: clip(x.title || [tool?.name, tool?.what].filter(Boolean).join(' · ') || x.kind, 400),
      output: clip(
        [
          text(x.text),
          text(tool?.patch),
          text(tool?.output),
          tool?.todos?.map((t) => t.state + ' · ' + t.text).join('\n'),
        ]
          .filter(Boolean)
          .join('\n'),
      ),
    }
  })
}
function models(agent, info, status) {
  const choices =
    info?.models?.[agent]?.map((m) => ({
      id: m.id,
      label: m.name,
      efforts: m.efforts || [],
      default: m.effort,
    })) || []
  if (!choices.some((m) => m.id === status.model))
    choices.unshift({
      id: status.model,
      label: status.model || 'PC 기본값',
      efforts: status.effort ? [status.effort] : [],
    })
  return choices.map((m) => ({ ...m, image: status.can?.includes('send_files') }))
}
export function applyChange(view, delta) {
  if (delta.reset) Object.assign(view, { steps: [], tasks: [], status: undefined })
  if (delta.status) view.status = delta.status
  for (const name of ['steps', 'tasks']) {
    const old = new Map((view[name] || []).map((x) => [x.id, x]))
    for (const x of delta[name] || []) old.set(x.id, x)
    for (const id of delta.gone || []) old.delete(id)
    if (name === 'steps') {
      for (const a of delta.append || []) {
        const row = old.get(a.id)
        if (row) row.text = { ...row.text, text: (row.text?.text || '') + a.text }
      }
      view.steps = [...old.values()].sort((a, b) => a.pos - b.pos).slice(-120)
    } else view.tasks = [...old.values()].slice(-100)
  }
}

// The phone only receives a projection of the daemon. Never forward arbitrary
// method names, shell commands, account credentials or paths from a request.
export class Companion {
  views = new Map()
  watching = new Map()
  items = new Map()
  constructor(workspace, trees, changed) {
    this.w = workspace
    this.trees = trees
    this.changed = changed
    workspace.onDisconnect = () => {
      this.views.clear()
      this.offline = true
      this.info = null
      this.dirty()
    }
    workspace.onEvent = ({ event, data }) => {
      if (event === 'agent.changed') {
        for (const entry of this.views.values())
          if (entry.data?.view === data.view) {
            if (data.status || data.reset) entry.acceptedUntil = 0
            applyChange(entry.data, data)
            this.dirty()
          }
      }
      if (event === 'session.closed') {
        this.drop(pcId(data.sessionId))
        if (this.items.delete(pcId(data.sessionId))) this.dirty()
      }
    }
    this.timer = setInterval(() => {
      for (const [device, watch] of this.watching) if (Date.now() - watch.used > 12000) this.focus(device)
      for (const [id, v] of this.views) if (Date.now() - v.used > 12000) this.drop(id)
    }, 5000).unref()
  }
  async sync(device, id, answering, registered) {
    await this.refresh()
    // A device can be revoked while session.list is in flight.
    if (!registered()) return
    this.focus(device, answering && this.items.has(id) ? id : undefined)
    if (this.items.has(id)) await this.open(id).catch(() => null)
    return registered() ? this.project(id) : undefined
  }
  focus(device, id) {
    if (device === undefined) {
      this.watching.clear()
      for (const [key, v] of this.views) if (v.answers) this.drop(key)
      return
    }
    const old = this.watching.get(device)?.id
    if (id) this.watching.set(device, { id, used: Date.now() })
    else this.watching.delete(device)
    if (old && old !== id && ![...this.watching.values()].some((v) => v.id === old)) this.drop(old)
    if (id && old !== id && this.views.has(id) && !this.views.get(id).answers) this.drop(id)
  }
  dirty() {
    this.version = (this.version || 0) + 1
    this.changed()
  }
  dispose() {
    clearInterval(this.timer)
    this.views.clear()
  }
  drop(id) {
    const v = this.views.get(id)
    if (this.views.delete(id)) this.dirty()
    if (v?.data) v.ask('agent.close', { view: v.data.view }).catch(() => {})
  }
  rpc(...args) {
    return this.w.rpc(...args)
  }
  has(name) {
    return !!this.w.hello?.capabilities?.includes(name)
  }
  allowed(item) {
    return !!item && this.trees().some((t) => t.cwd === item.cwd)
  }
  async refresh() {
    for (const [id, item] of this.items)
      if (!this.allowed(item)) {
        this.drop(id)
        this.items.delete(id)
        this.dirty()
      }
    if (!this.w.config.enabled || (this.retryAt > Date.now() && !this.w.link)) return
    if (this.loading) return this.loading
    this.loading = this.scan().finally(() => {
      this.loading = null
    })
    return this.loading
  }
  async scan() {
    try {
      const { sessions } = await this.rpc('session.list', {}, 4000)
      const map = new Map(this.trees().map((t) => [norm(t.cwd), t.cwd]))
      const items = new Map()
      for (const s of sessions || []) {
        const cwd = map.get(norm(s.worktree || s.cwd))
        if (!cwd || !['codex', 'claude', 'agy', 'gemini'].includes(program(s))) continue
        const id = pcId(s.id)
        const prev = this.items.get(id)?.s
        if (
          !s.readable ||
          prev?.account !== s.account ||
          prev?.status !== s.status ||
          this.items.get(id)?.cwd !== cwd
        )
          this.drop(id)
        const saved =
          prev?.conversation === s.conversation && prev?.account === s.account && prev?.status === s.status
            ? this.items.get(id)?.saved
            : null
        items.set(id, { s, cwd, saved })
      }
      for (const id of this.views.keys()) if (!items.has(id)) this.drop(id)
      this.items = items
      this.retryAt = 0
      const key = JSON.stringify([
        this.features(),
        this.list(false),
        [...items.values()].map(({ s }) => [s.question, s.conversation]),
      ])
      if (key !== this.key) {
        this.key = key
        this.dirty()
      }
    } catch (e) {
      this.retryAt = Date.now() + 5000
      if (!this.offline) {
        this.offline = true
        this.dirty()
      }
      return
    }
    if (this.offline) {
      this.offline = false
      this.dirty()
    }
  }
  safeSend() {
    return this.has('agent.send.expectedConversation') && this.has('agent.send.expectedTurn')
  }
  safeMove() {
    return this.has('session.move') && this.has('session.move.expectedAccount')
  }
  features() {
    const h = this.w.hello
    if (!h || this.offline) return
    return {
      agents:
        this.safeSend() && this.has('agent.open')
          ? (h.taskAgents || []).filter((x) => ['claude', 'codex'].includes(x))
          : [],
      accounts: this.has('account.list'),
      teams: this.has('team.list'),
      runs: !!h.storeId,
    }
  }
  list(withVersion = true) {
    return [...this.items.entries()].map(([id, { s, cwd }]) => {
      const v = this.views.get(id)?.data
      const item = this.items.get(id)
      if (v?.status) {
        const last = v.steps?.at(-1)
        item.saved = {
          model: v.status.model,
          effort: v.status.effort,
          last: last && { at: last.at, text: { text: clip(text(last.text) || last.title, 150) } },
        }
      }
      const row = summary(
        s,
        cwd,
        v?.status || (item.saved && { ...item.saved, model: s.model || item.saved.model }),
        v?.steps?.at(-1) || item.saved?.last,
        !!this.offline,
      )
      if (row.ready && this.views.get(id)?.acceptedUntil > Date.now()) row.monitorPending = true
      if (withVersion) row.version = this.version
      return row
    })
  }
  async open(id) {
    const { s } = this.items.get(id)
    if (this.offline || !s.readable || !this.has('agent.open')) return
    const old = this.views.get(id)
    if (old) {
      old.used = Date.now()
      return old.pending
    }
    const link = this.w.link
    const entry = {
      used: Date.now(),
      answers: this.has('agent.open.answers') && [...this.watching.values()].some((w) => w.id === id),
    }
    this.views.set(id, entry)
    entry.pending = (async () => {
      const { ask } = await link
      if (this.views.get(id) !== entry) return
      entry.ask = ask
      const data = await ask('agent.open', {
        sessionId: s.id,
        limit: 120,
        ...(entry.answers ? { answers: true } : {}),
      })
      if (this.views.get(id) !== entry) {
        await ask('agent.close', { view: data.view })
        return
      }
      entry.data = data
      this.dirty()
      if (!this.info) {
        const info = await ask('host.info', {}).catch(() => null)
        if (this.views.get(id) !== entry) return
        this.info = info
        this.dirty()
      }
      return data
    })().catch((e) => {
      if (this.views.get(id) === entry) this.views.delete(id)
      throw e
    })
    return entry.pending
  }
  async detail(id) {
    if (!this.allowed(this.items.get(id))) return
    await this.open(id).catch(() => null)
    return this.project(id)
  }
  // Read the session and its view together, after any asynchronous work.
  project(id) {
    const item = this.items.get(id)
    if (!this.allowed(item)) return
    const { s, cwd } = item
    const data = this.offline ? undefined : this.views.get(id)?.data
    const status = data?.status
    const row = summary(s, cwd, status, data?.steps?.at(-1), !!this.offline)
    const updateRequired = !!status && !this.safeSend()
    const can = row.ready
      ? (status?.can || []).filter(
          (name) => !updateRequired || !['send', 'send_now', 'send_files'].includes(name),
        )
      : []
    return {
      ...row,
      monitorPending: row.ready && this.views.get(id)?.acceptedUntil > Date.now(),
      version: this.version,
      terminalId: s.id,
      conversation: status?.conversation,
      moveConversation: s.conversation,
      updateRequired,
      canMoveAccount: !this.offline && movable(s) && this.safeMove(),
      offline: !!this.offline,
      readable: !!status,
      model: status?.model || row.model || '',
      models: status
        ? models(row.agent, this.info, {
            ...status,
            can: data.files ? can : can.filter((c) => c !== 'send_files'),
            model: status.model || row.model || '',
          })
        : [],
      modes: status?.modes,
      mode: status?.mode,
      can,
      runId: status?.now?.turn,
      doing: status?.now?.doing,
      context: status?.context,
      steer: can.includes('send_now'),
      draftOnPc: !!status?.draft,
      queue: (status?.queue || []).map(({ id, text, fixed }) => ({ id, text, fixed })),
      messages: [],
      steps: [],
      timeline: steps(data?.steps || []),
      tasks: (data?.tasks || []).map(({ id, title, name, state, tokens, tools, type }) => ({
        id,
        title,
        name,
        state,
        tokens,
        tools,
        type,
      })),
      pending: [
        ...(s.question && s.status === 'running'
          ? [
              {
                key: 'direct:' + s.question.id,
                label: 'PC 작업',
                detail: '',
                native: true,
                here: true,
                choices: [],
                questions: [{ id: s.question.id, question: s.question.message }],
              },
            ]
          : []),
        ...(status?.asks || []).map((a) => ({
          key: a.id,
          label: a.tool?.name || a.kind,
          detail: [text(a.text), a.tool?.what, text(a.tool?.input), text(a.tool?.patch)]
            .filter(Boolean)
            .join('\n'),
          native: true,
          here: a.here,
          taskId: a.taskId,
          incomplete: incomplete(a),
          optional: a.optional,
          options: a.choices,
          questions: a.questions?.map((q) => ({ ...q, question: q.text })),
          choices: [],
        })),
      ],
    }
  }
  async act(b) {
    await this.refresh()
    const item = this.items.get(b.id)
    if (!this.allowed(item) || this.offline) throw denied()
    const { s } = item,
      sessionId = s.id
    const call = (method, p = {}) => this.rpc(method, { sessionId, ...p })
    if (b.op === 'connect') {
      if (s.status !== 'exited' || s.managed || (!s.asleep && !s.conversation)) throw denied()
      await call('session.restart', { resume: true })
    } else if (b.op === 'answer' && s.question && b.key === 'direct:' + s.question.id) {
      const reply = b.value?.answers?.[0]
      if (
        reply?.questionId !== s.question.id ||
        typeof reply.text !== 'string' ||
        !reply.text.trim() ||
        Buffer.byteLength(reply.text) > 1024
      )
        throw denied()
      await call('session.answer', { decisionId: s.question.id, choice: reply.text })
    } else if (b.op === 'moveAccount') {
      if (
        !this.safeMove() ||
        !movable(s) ||
        b.fromConversation !== s.conversation ||
        b.fromAccount !== s.account ||
        b.confirmed !== true
      )
        throw denied()
      await this.account(b.account, program(s))
      const current = this.items.get(b.id)
      if (
        !this.allowed(current) ||
        this.offline ||
        current.s.conversation !== s.conversation ||
        current.s.account !== s.account ||
        !movable(current.s)
      )
        throw denied()
      await call('session.move', {
        account: b.account,
        expectedAccount: b.fromAccount,
        expectedConversation: b.fromConversation,
      })
      this.drop(b.id)
    } else {
      if (s.status === 'exited' && b.op !== 'taskDetail') throw denied()
      const v = await this.open(b.id)
      const status = v?.status
      if (!this.allowed(this.items.get(b.id)) || this.offline || this.views.get(b.id)?.data !== v)
        throw denied()
      if (!status) throw Error('PC 터미널에서 계속하세요.')
      const can = (x) => status.can?.includes(x)
      if (b.op === 'send') {
        if (
          !['start', 'queue', 'steer'].includes(b.mode) ||
          !can('send') ||
          !okId(b.requestId) ||
          typeof b.text !== 'string' ||
          !b.text.trim() ||
          Buffer.byteLength(b.text) > 65536
        )
          throw denied()
        const expectedTurn = b.mode === 'start' ? '' : b.runId
        const checkTarget = () => {
          const current = this.views.get(b.id)?.data
          const latest = current?.status
          if (
            this.offline ||
            !this.safeSend() ||
            current !== v ||
            !b.conversation ||
            latest?.conversation !== b.conversation ||
            !this.allowed(this.items.get(b.id)) ||
            !latest?.can?.includes('send') ||
            typeof expectedTurn !== 'string' ||
            (b.mode !== 'start' && !expectedTurn) ||
            (latest.now?.turn || '') !== expectedTurn ||
            (b.mode === 'steer' && !latest.can.includes('send_now')) ||
            (b.photo && (!latest.can.includes('send_files') || !current.files))
          )
            throw Error('작업이 바뀌었어요. 다시 확인하세요.')
          if (
            (b.model && latest.model && b.model !== latest.model) ||
            (b.effort && latest.effort && b.effort !== latest.effort)
          )
            throw Error('PC 모델 설정이 바뀌었어요. 다시 확인하세요.')
          if (latest.draft) throw Error('PC에 보내지 않은 입력이 있어요. 터미널에서 먼저 확인하세요.')
        }
        checkTarget()
        const files = []
        if (b.photo) {
          if (
            typeof b.photo !== 'string' ||
            b.photo.length > 6000000 ||
            !can('send_files') ||
            !v.files ||
            !/^data:image\/jpeg;base64,[A-Za-z0-9+/]+=*$/.test(b.photo)
          )
            throw denied()
          const bytes = Buffer.from(b.photo.split(',')[1], 'base64')
          const upload = randomUUID(),
            file = path.join(v.files, upload + '.jpg')
          for (let offset = 0; offset < bytes.length; offset += 65536)
            await this.rpc('fs.save', {
              path: file,
              upload,
              exclusive: true,
              offset,
              size: bytes.length,
              data: bytes.subarray(offset, offset + 65536).toString('base64'),
            })
          files.push(file)
        }
        checkTarget()
        const entry = this.views.get(b.id)
        const prior = entry.data.status
        await call('agent.send', {
          id: b.requestId,
          text: b.text,
          now: b.mode === 'steer',
          files,
          expectedConversation: b.conversation,
          expectedTurn,
        })
        // Native monitoring must survive suspension before the first status
        // event. Do not overwrite a completion already observed during the RPC.
        if (entry.data.status === prior && !prior.now) entry.acceptedUntil = Date.now() + 6000
        this.dirty()
        return this.project(b.id) || { id: b.id, version: this.version, busy: false }
      } else if (
        b.op === 'handBack' &&
        this.has('agent.handBack') &&
        status.asks?.some((a) => a.here && a.id === b.key)
      ) {
        await call('agent.handBack', { askId: b.key })
      } else if (b.op === 'answer') {
        const a = status.asks?.find((a) => a.id === b.key && a.here)
        if (!a || incomplete(a)) throw Error('이미 처리됐거나 터미널에서만 답할 수 있어요.')
        const { choice, text, answers } = b.value || {}
        if (a.kind !== 'question' && !a.choices?.some((x) => x.id === choice)) throw denied()
        await call('agent.answer', {
          askId: a.id,
          ...(a.kind === 'question' ? { answers } : { choice, text }),
        })
      } else if (
        b.op === 'stop' &&
        !status.asks?.some(blocksStop) &&
        can('interrupt') &&
        b.runId &&
        b.runId === status.now?.turn
      )
        await call('agent.interrupt', { turn: b.runId })
      else if (b.op === 'cancel' && status.queue?.some((x) => !x.fixed && x.id === b.key))
        await call('agent.takeBack', { id: b.key })
      else if (b.op === 'choose' && can('set_model')) {
        const m = models(program(s), this.info, status).find((x) => x.id === b.model)
        if (!m || !m.id || (b.effort && !m.efforts.includes(b.effort))) throw denied()
        await call('agent.setModel', { model: m.id, effort: b.effort || undefined })
      } else if (b.op === 'taskDetail' && v.tasks?.some((t) => t.id === b.task && t.type === 'agent')) {
        const { ask } = await this.w.link
        const sub = await ask('agent.open', { sessionId, agentId: b.task, limit: 60 })
        try {
          return { timeline: steps(sub.steps) }
        } finally {
          await ask('agent.close', { view: sub.view }).catch(() => {})
        }
      } else throw denied()
    }
    this.dirty()
    return {}
  }
  async accounts() {
    if (!this.has('account.list')) throw denied()
    const { accounts } = await this.rpc('account.list', {})
    return (accounts || []).map(({ id, agent, name, email, state, plan }) => ({
      id,
      agent,
      name: name || email || agent,
      state,
      plan,
    }))
  }
  async account(id, agent) {
    const a = (await this.accounts()).find((a) => a.id === id && (!agent || a.agent === agent))
    if (!a || (agent && a.state === 'signed_out')) throw denied()
    return a
  }

  async board(b) {
    if (!this.trees().some((t) => t.cwd === b.cwd)) throw denied()
    const { projects } = await this.rpc('project.list', {})
    const p = projects?.find((p) => p.worktrees?.some((t) => norm(t.path) === norm(b.cwd)))
    if (!p) throw Error('PC에 등록한 프로젝트에서 열어 주세요.')
    if (b.op === 'runDetail' || b.op === 'retryTask' || b.op === 'runAnswer') {
      if (!this.w.hello?.storeId || typeof b.run !== 'string') throw denied()
      const run = await this.rpc('run.get', { runId: b.run })
      if (run.projectId !== p.id) throw denied()
      if (b.op === 'retryTask' || b.op === 'runAnswer') {
        const task = run.tasks.find((t) => t.id === b.task)
        if (
          !task?.attempt ||
          task.attempt.id !== b.attempt ||
          task.attempt.generation !== b.generation ||
          !okId(b.commandId) ||
          !b.confirmed
        )
          throw denied()
        const command = {
          storeId: this.w.hello.storeId,
          commandId: b.commandId,
          runId: run.id,
          taskId: task.id,
          attemptId: task.attempt.id,
          generation: task.attempt.generation,
        }
        if (b.op === 'retryTask') {
          if (task.status !== 'failed') throw denied()
          return this.rpc('task.retry', command)
        }
        const d = decision(task)
        if (
          !d ||
          d.id !== b.decision ||
          d.artifactId !== b.artifact ||
          typeof b.choice !== 'string' ||
          !b.choice.trim() ||
          (d.artifactId && !['approve', 'reject'].includes(b.choice))
        )
          throw denied()
        return this.rpc('decision.resolve', {
          ...command,
          decisionId: d.id,
          artifactId: d.artifactId,
          choice: b.choice,
        })
      }
      return {
        title: run.title,
        status: run.status,
        limited: run.limited,
        updates: run.updates?.slice(-20),
        tasks: (run.tasks || []).map((t) => ({
          id: t.id,
          name: t.name,
          status: t.status,
          reason: t.reason,
          attempt: t.attempt && {
            id: t.attempt.id,
            generation: t.attempt.generation,
            decision: decision(t),
            verify: t.verify?.join(' '),
            verifyLog: clip(t.attempt.verifyLog),
            moreChanges: !!t.attempt.moreChanges || t.attempt.changes?.length > 40,
            summary: clip(t.attempt.summary),
            changes: t.attempt.changes?.slice(0, 40),
            outputSHA: t.attempt.outputSHA,
            sessionId: this.items.has(pcId(t.attempt.sessionId)) ? pcId(t.attempt.sessionId) : undefined,
          },
        })),
      }
    }
    const teams = this.has('team.list')
      ? ((await this.rpc('team.list', {})).teams || []).filter((t) => t.projectId === p.id)
      : []
    const team = teams.find((t) => t.id === b.team)
    if (b.op === 'teamAction') {
      const { kind, itemId, title, body, text, branch, expect, id } = b.command || {}
      if (
        !team ||
        !id ||
        !/^[a-zA-Z0-9]{8,64}$/.test(id) ||
        !['add', 'edit', 'claim', 'release', 'done', 'reopen', 'note'].includes(kind)
      )
        throw denied()
      return this.rpc('team.do', {
        teamId: team.id,
        command: { kind, itemId, title, body, text, branch, expect, id },
      })
    }
    const selected = team || teams[0]
    const delta = selected ? await this.rpc('team.get', { teamId: selected.id, epoch: 0, since: 0 }) : null
    if (b.before != null && (!Number.isSafeInteger(b.before) || b.before < 0)) throw denied()
    const { runs, next } = this.w.hello?.storeId
      ? await this.rpc('run.list', { projectId: p.id, ...(b.before ? { before: b.before } : {}) })
      : { runs: [] }
    return {
      teams: teams.map(({ id, name, status }) => ({ id, name, status })),
      team: selected && {
        id: selected.id,
        me: selected.me,
        status: selected.status,
        pending: selected.pending?.map((x) => x.error || '동기화 대기'),
        items: (delta.items || []).map((i) => ({ ...i, notes: i.notes || [] })),
        members: (delta.members || []).map(({ id, name }) => ({
          id,
          name,
          online: id === selected.me || selected.online?.includes(id),
        })),
      },
      next,
      runs: (runs || []).filter((r) => r.projectId === p.id),
    }
  }
  async create(b) {
    await this.refresh()
    if (!this.features()?.agents.includes(b.agent) || !this.trees().some((t) => t.cwd === b.cwd))
      throw denied()
    if (b.account) await this.account(b.account, b.agent)
    const { session } = await this.rpc('session.create', {
      cwd: b.cwd,
      cols: 100,
      rows: 30,
      command: [b.agent],
      account: b.account || undefined,
    })
    this.dirty()
    return { id: pcId(session.id) }
  }
}
