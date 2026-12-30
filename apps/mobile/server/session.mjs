import { randomUUID } from 'node:crypto'
import { providers } from './providers.mjs'

export class Session {
  constructor(data, change) {
    Object.assign(
      this,
      {
        id: randomUUID(),
        remote: null,
        name: '새 대화',
        updated: Date.now(),
        messages: [],
        steps: [],
        pending: [],
        queue: [],
        accepted: [],
        busy: false,
        models: [],
        version: 0,
      },
      data,
    )
    this.listeners = new Map()
    this.submissions = new Map()
    this.change = change
    if (data?.interrupted) {
      const count = data.interrupted.queued
      const text = 'PC 연결이 종료되어 마지막 작업의 완료 여부를 확인할 수 없어요.' +
        (count ? ' 대기 중이던 예약 ' + count + '건은 자동 실행되지 않아요.' : '')
      this.messages = [...this.messages, { text, at: Date.now() }]
    }
  }
  snapshot() {
    const { id, name, updated, agent, cwd, remote, messages, steps, model, effort } = this
    return {
      id,
      name,
      updated,
      agent,
      cwd,
      remote,
      accepted: this.accepted.slice(),
      ...(this.busy || this.queue.length ? { interrupted: { queued: this.queue.length } } : {}),
      model,
      effort,
      messages: messages.slice(-200),
      steps: steps.slice(-100),
    }
  }
  view(detail = true) {
    const { id, name, updated, agent, cwd, model, effort, busy, version, models, pending } = this
    return {
      id,
      name,
      updated,
      agent,
      cwd,
      model,
      effort,
      busy,
      version,
      ready: !!this.driver,
      limited: !!this.limited,
      waiting: pending.length,
      last: this.messages.at(-1)?.text?.slice(0, 150),
      ...(detail
        ? {
            messages: this.messages.slice(-200),
            steps: this.steps.slice(-100),
            models,
            pending,
            runId: this.runId,
            accepted: this.accepted.slice(),
            queue: this.queue.map(({ id, text, effort, retry }) => ({ id, text, effort, retry })),
            steer: !!this.driver?.steer,
          }
        : {}),
    }
  }
  touch() {
    this.updated = Date.now()
    this.version++
    this.change?.()
  }
  async connect(Driver = providers[this.agent]) {
    if (this.driver) return
    if (this.connecting) return this.connecting
    const d = new Driver()
    this.connecting = (async () => {
      try {
        const models = await d.init(this)
        const model = models.find((x) => x.id === this.model) || models.find((x) => x.preferred) || models[0]
        if (!model) throw Error('사용 가능한 모델이 없어요. PC 로그인을 확인하세요.')
        this.model = model.id
        this.models = models
        if (!model.efforts.includes(this.effort))
          this.effort = model.efforts.includes(model.default)
            ? model.default
            : model.efforts.includes('medium')
              ? 'medium'
              : model.efforts[0] || ''
        this.driver = d
        this.touch()
      } catch (e) {
        d.close()
        throw e
      } finally {
        this.connecting = null
      }
    })()
    return this.connecting
  }
  validate(m) {
    const model = this.models.find((v) => v.id === m.model)
    if (!model || (m.effort && !model.efforts.includes(m.effort)))
      throw Error('지원하지 않는 모델 또는 생각 수준입니다.')
    if (typeof m.text !== 'string' || !m.text.trim() || m.text.length > 32000)
      throw Error('메시지는 1~32000자여야 합니다.')
    if (
      m.photo &&
      (!model.image ||
        typeof m.photo !== 'string' ||
        m.photo.length > 6000000 ||
        !/^data:image\/(jpeg|png|webp);base64,[a-zA-Z0-9+/]+=*$/.test(m.photo))
    )
      throw Error('사진 형식이나 용량을 확인하세요.')
  }
  checkRun(runId) {
    // Older clients do not send an ID. A new client targets the turn it saw,
    // even if the next turn uses exactly the same model and effort.
    if (runId !== undefined && runId !== this.runId)
      throw Error('실행 중인 작업이 바뀌었어요. 현재 작업을 확인한 뒤 다시 시도하세요.')
  }
  async send(input) {
    const { requestId } = input
    if (requestId === undefined) return this.submit(input)
    if (typeof requestId !== 'string' || !/^[0-9a-f]{32}$/.test(requestId))
      throw Error('잘못된 전송 ID입니다.')
    // A lost response can turn a retry of "start" into "queue". Check the
    // original submission before interpreting the new state of the session.
    if (this.accepted.includes(requestId)) return
    if (this.submissions.has(requestId)) return this.submissions.get(requestId)
    const pending = this.submit(input)
    this.submissions.set(requestId, pending)
    try {
      await pending
      this.accepted.push(requestId)
      if (this.accepted.length > 64) this.accepted.shift()
      this.touch()
    } finally {
      this.submissions.delete(requestId)
    }
  }
  async submit(input) {
    if (!this.driver) throw Error('연결을 먼저 복구하세요.')
    if (this.limited && this.queue.length) throw Error('보류된 예약을 재개하거나 취소하세요.')
    if (this.choosing) throw Error('모델 변경이 끝난 뒤 전송하세요.')
    const { model, effort, text, photo, mode } = input
    if (mode === 'steer' || mode === 'queue') this.checkRun(input.runId)
    const m = { model, effort, text, photo, id: randomUUID() }
    this.validate(m)
    if (this.busy) {
      if (mode === 'queue' && !this.stopping && this.queue.length < 8) {
        this.queue.push(m)
        this.touch()
        return
      }
      if (
        mode !== 'steer' ||
        !this.driver.steer ||
        this.starting ||
        this.stopping ||
        model !== this.model ||
        effort !== this.effort
      )
        throw Error('현재 작업에는 이 지시를 보낼 수 없습니다. 다음 작업으로 예약하세요.')
      await this.driver.steer(m)
      this.message(m)
      return
    }
    if (mode !== 'start') throw Error('현재 작업이 끝났어요. 다시 확인 후 전송하세요.')
    await this.start(m, false)
  }
  async resumeQueue(key) {
    if(!this.driver || this.busy || this.choosing || !this.limited || !this.queue.length || key !== this.queue[0].id) throw Error("예약 상태가 바뀌었어요.")
    await this.start(this.queue.shift(), true)
  }
  async start(m, queued) {
    this.limited = false
    const driver = this.driver
    this.busy = true
    this.runId = m.id
    this.starting = m.id
    this.stopping = false
    const entry = this.message(m)
    this.activeReservation = queued ? { message: m, entry } : null
    try {
      // ACP only advertises the current model's thought levels. Reserve this
      // turn before switching models so no other send can pass it in the queue.
      if (driver.selectModel) await driver.selectModel(m.model)
      if (this.starting !== m.id || driver !== this.driver)
        throw Error('작업을 시작하기 전에 연결이 종료됐어요. 연결 상태를 확인하세요.')
      // For a previously inactive ACP model there was no level to pick at
      // queue time. The model switch has now published the actual selection.
      if (driver.selectModel && !m.effort) m.effort = this.effort || ''
      if (queued || driver.selectModel) this.validate(m)
      this.model = m.model
      this.effort = m.effort
      entry.effort = m.effort
      this.touch()
      await driver.start(m)
    } catch (err) {
      if (this.starting === m.id)
        this.finish((queued ? '예약 요청을 시작하지 못했어요. ' : '') + (err?.message || '작업 시작 실패'))
      if (!queued) throw err
    } finally {
      if (this.starting === m.id) this.starting = false
    }
  }
  message(m) {
    const text = (m.photo ? '[사진] ' : '') + m.text
    if (!this.messages.length) this.name = m.text.split('\n')[0].slice(0, 40)
    const entry = { mine: true, text, effort: m.effort, model: m.model }
    this.append(entry)
    this.touch()
    return entry
  }
  append(entry) {
    entry.at = Date.now()
    this.messages.push(entry)
    if (this.messages.length > 200) this.messages.splice(0, this.messages.length - 200)
  }
  delta(text, id) {
    // A steering message can arrive between chunks of one Codex item.
    // ACP chunks have no item ID and only continue the adjacent reply.
    const item = id ? this.messages.findLast((m) => m.id === id) : this.messages.at(-1)
    if (!item || item.mine || item.id !== id) this.append({ id, text })
    else item.text += text
    this.touch()
  }
  reply(text, id) {
    const old = id && this.messages.findLast((m) => m.id === id)
    if (old) old.text = text
    else this.append({ text, id })
    this.touch()
  }
  step(id, title, status, output) {
    let entry = this.steps.find((s) => s.id === id)
    if (!entry) {
      entry = { id, at: Date.now(), title: '도구' }
      this.steps.push(entry)
    }
    if (title) entry.title = title.slice(0, 4000)
    if (status) entry.status = status
    if (output) entry.output = output.slice(-6000)
    // Preserve active tool metadata for later permission requests.
    if (this.steps.length > 100) {
      const old = this.steps.findIndex((s) => ['completed', 'failed', 'cancelled', 'declined'].includes(s.status))
      if (old >= 0 && old < this.steps.length - 100) this.steps.splice(old, 1)
    }
    this.touch()
  }
  request(info, resolve) {
    const key = randomUUID()
    this.listeners.set(key, resolve)
    this.pending.push({ ...info, key })
    this.touch()
    return key
  }
  drop(key) {
    this.listeners.delete(key)
    this.pending = this.pending.filter((r) => r.key !== key)
    this.touch()
  }
  answer({ key, value }) {
    const r = this.pending.find((r) => r.key === key)
    if (!r) throw Error('이미 처리된 요청입니다.')
    if (r.questions) {
      for (const q of r.questions) {
        const answers = value?.[q.id]?.answers
        if (!Array.isArray(answers) || !answers.length || !answers.every((a) => typeof a === 'string' && a.trim()))
          throw Error('모든 질문에 답하세요.')
      }
    } else if (!r.choices.includes(value)) throw Error('권한 범위가 일치하지 않습니다.')
    this.listeners.get(key)(value)
    this.drop(key)
  }
  cancel(id) {
    const index = this.queue.findIndex((x) => x.id === id)
    if (index < 0) throw Error('이미 시작되었거나 취소된 예약입니다.')
    this.queue.splice(index, 1)
    this.touch()
  }
  async stop(runId) {
    this.checkRun(runId)
    if (!this.busy || this.starting || this.stopping || !this.driver) throw Error('중지할 작업이 없습니다.')
    const active = this.runId
    this.stopping = true
    try {
      await this.driver.stop()
    } catch (err) {
      if (this.runId === active) this.stopping = false
      throw err
    }
  }
  finish(error) {
    if (!this.busy) return
    const reservation = this.activeReservation
    this.activeReservation = null
    this.busy = false
    this.runId = undefined
    this.starting = false
    this.pending = []
    this.listeners.clear()
    this.steps = this.steps.slice(-100)
    if (!this.stopping && error && /usage.?limit|rate.?limit|insufficient.?quota|quota exceeded|resource.?exhausted|한도 초과/i.test(String(error))) {
      if (reservation) {
        // Keep the original payload (including any photo) at the head. A new
        // key prevents a delayed retry of the last resume from starting it.
        this.queue.unshift({ ...reservation.message, id: randomUUID(), retry: true })
        if (this.messages.at(-1) === reservation.entry) this.messages.pop()
      }
      this.limited = true
      this.reply(String(error) + (this.queue.length ? ' · 예약을 보류했어요.' : ''))
      this.touch()
      return
    }
    if (error || this.stopping) {
      this.reply((error || '작업 중지') + (this.queue.length ? ' · 예약된 요청도 취소됐어요.' : ''))
      this.queue = []
    }
    this.touch()
    const next = this.queue.shift()
    if (next) void this.start(next, true)
  }
  exit(err) {
    this.driver = null
    this.finish(err?.message || '에이전트 연결 종료')
    this.touch()
  }
}
