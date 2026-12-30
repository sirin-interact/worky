import { spawn } from 'node:child_process'
import { createInterface } from 'node:readline'
import { existsSync } from 'node:fs'
import path from 'node:path'
import { homedir } from 'node:os'
import { fileURLToPath } from 'node:url'

const win = process.platform === 'win32'
const find = (name) =>
  (process.env.PATH || '')
    .split(path.delimiter)
    .map((dir) => path.join(dir, name))
    .find((file) => existsSync(file))

// Launch fixed executables directly. Never interpolate prompts into a shell command.
function executable(agent) {
  const env = process.env['WORKY_' + agent.toUpperCase()]
  if (env) return env.endsWith('.js') ? [process.execPath, env] : [env]
  if (agent === 'agy') return [find(win ? 'agy.exe' : 'agy')]
  if (agent === 'gemini') {
    const bundled = fileURLToPath(
      new URL('../node_modules/@google/gemini-cli/bundle/gemini.js', import.meta.url),
    )
    if (existsSync(bundled)) return [process.execPath, bundled]
  }
  if (!win) return [find(agent)]
  const exe = find(agent + '.exe')
  if (exe) return [exe]
  const file = path.join(
    process.env.APPDATA || homedir(),
    'npm/node_modules',
    agent === 'codex' ? '@openai/codex/bin/codex.js' : '@google/gemini-cli/dist/index.js',
  )
  if (existsSync(file)) return [process.execPath, file]
  if (agent === 'gemini') {
    const bundled = path.resolve(path.dirname(file), '../bundle/gemini.js')
    if (existsSync(bundled)) return [process.execPath, bundled]
  }
  return []
}

export class Rpc {
  pending = new Map()
  serial = 0
  constructor(agent, cwd, onMessage, onClose) {
    const [bin, ...args] = executable(agent)
    if (!bin) throw Error(agent + ' CLI를 PC에 설치해 주세요.')
    this.acp = agent === 'gemini' || agent === 'agy'
    this.proc = spawn(bin, [...args, agent === 'agy' ? 'acp' : this.acp ? '--acp' : 'app-server'], {
      cwd,
      windowsHide: true,
      stdio: ['pipe', 'pipe', 'pipe'],
    })
    this.proc.stderr.resume()
    const fail = (err) => {
      if (this.closed) return
      this.closed = true
      for (const entry of this.pending.values()) entry.reject(err)
      this.pending.clear()
      onClose?.(err)
    }
    this.proc.once('error', fail)
    this.proc.stdin.on('error', fail)
    this.proc.once('close', () => fail(Error(agent + ' 연결 종료')))
    createInterface({ input: this.proc.stdout }).on('line', (line) => {
      let msg
      try {
        msg = JSON.parse(line)
      } catch {
        return
      }
      if (this.closed || !msg || typeof msg !== 'object') return
      if (msg.method) {
        onMessage(msg)
        return
      }
      const cb = this.pending.get(msg.id)
      if (!cb) return
      this.pending.delete(msg.id)
      if (msg.error) cb.reject(Error(msg.error.message))
      else cb.resolve(msg.result)
    })
  }
  write(data) {
    if (this.closed) throw Error('프로세스 연결이 종료되었습니다.')
    this.proc.stdin.write(JSON.stringify(this.acp ? { jsonrpc: '2.0', ...data } : data) + '\n')
  }
  ask(method, params = {}, timeout = 30000) {
    return new Promise((resolve, reject) => {
      if (this.closed) return reject(Error('프로세스 연결이 종료되었습니다.'))
      const id = ++this.serial
      const timer = timeout
        ? setTimeout(() => {
            this.pending.delete(id)
            reject(Error(method + ' 시간 초과'))
          }, timeout)
        : null
      this.pending.set(id, {
        resolve: (r) => {
          clearTimeout(timer)
          resolve(r)
        },
        reject: (e) => {
          clearTimeout(timer)
          reject(e)
        },
      })
      try {
        this.write({ method, id, params })
      } catch (error) {
        clearTimeout(timer)
        this.pending.delete(id)
        reject(error)
      }
    })
  }
  end() {
    this.proc.stdin.end()
  }
}

export function codexModels(rows) {
  return rows
    .filter((m) => !m.hidden)
    .map((m) => ({
      id: m.model,
      label: m.displayName,
      efforts: m.supportedReasoningEfforts
        .map((v) => v.reasoningEffort)
        .filter((e) => ['none', 'minimal', 'low', 'medium', 'high', 'xhigh'].includes(e)),
      default: m.defaultReasoningEffort,
      image: m.inputModalities?.includes('image') ?? false,
      preferred: m.isDefault,
    }))
}
export function claudeModels(rows) {
  return rows.map((m) => ({
    id: m.value,
    label: m.displayName,
    efforts: m.supportedEffortLevels || [],
    image: true,
  }))
}
function codexInput(msg) {
  const input = [{ type: 'text', text: msg.text, text_elements: [] }]
  if (msg.photo) input.push({ type: 'image', url: msg.photo })
  return input
}
export class Codex {
  async init(ctx) {
    this.ctx = ctx
    const rpc = (this.rpc = new Rpc(
      'codex',
      ctx.cwd,
      (m) => this.handle(m),
      (err) => {
        if (ctx.driver === this) ctx.exit(err)
      },
    ))
    await rpc.ask('initialize', {
      clientInfo: { name: 'worky_mobile', version: '0.1.0' },
      capabilities: { experimentalApi: true },
    })
    rpc.write({ method: 'initialized' })
    const list = await rpc.ask('model/list', { limit: 100 })
    return codexModels(list.data)
  }
  async open(m) {
    const { ctx, rpc } = this
    const args = {
      model: m.model,
      cwd: ctx.cwd,
      approvalPolicy: 'on-request',
      sandbox: 'workspace-write',
      persistExtendedHistory: true,
    }
    const res = ctx.remote
      ? await rpc.ask('thread/resume', { ...args, threadId: ctx.remote })
      : await rpc.ask('thread/start', { ...args, experimentalRawEvents: false })
    ctx.remote = res.thread.id
    this.opened = true
  }
  async start(m) {
    const starting = this.ctx.starting
    if (!this.opened) await this.open(m)
    const result = await this.rpc.ask('turn/start', {
      threadId: this.ctx.remote,
      input: codexInput(m),
      model: m.model,
      ...(m.effort ? { effort: m.effort } : {}),
    })
    if (this.ctx.busy && this.ctx.starting === starting) this.turn = result.turn.id
  }
  steer(m) {
    return this.rpc.ask('turn/steer', {
      threadId: this.ctx.remote,
      expectedTurnId: this.turn,
      input: codexInput(m),
    })
  }
  stop() {
    return this.rpc.ask('turn/interrupt', { threadId: this.ctx.remote, turnId: this.turn })
  }
  close() {
    this.rpc?.end()
  }
  handle({ method, id, params: p }) {
    const c = this.ctx
    if (id != null) {
      if (
        p.threadId !== c.remote ||
        ![
          'item/commandExecution/requestApproval',
          'item/fileChange/requestApproval',
          'item/tool/requestUserInput',
        ].includes(method)
      ) {
        this.rpc.write({ id, error: { code: -32601, message: 'Unsupported request' } })
        return
      }
      if (p.questions) {
        if (p.questions.some((q) => q.isSecret)) return this.rpc.write({ id, result: { answers: {} } })
        c.request({ label: '답변 요청', questions: p.questions }, (answers) =>
          this.rpc.write({ id, result: { answers } }),
        )
        return
      }
      const choices = (p.availableDecisions ?? ['decline', 'accept', 'acceptForSession']).filter((v) =>
        ['accept', 'acceptForSession', 'decline', 'cancel'].includes(v),
      )
      if (!choices.includes('decline') && !choices.includes('cancel')) choices.unshift('decline')
      // Several items can await approval concurrently. Never substitute a
      // different item's paths, even when the request has no grantRoot.
      const fileChange = method === 'item/fileChange/requestApproval'
      const item = c.steps.findLast((step) => step.id === p.itemId)
      const detail = [
        fileChange ? '파일 변경 · ' + (item?.title || p.itemId) : p.command || item?.title || p.itemId,
        p.grantRoot && '허용 경로 · ' + p.grantRoot,
        p.cwd,
        p.reason,
        p.additionalPermissions && JSON.stringify(p.additionalPermissions),
        p.networkApprovalContext && JSON.stringify(p.networkApprovalContext),
      ]
        .filter(Boolean)
        .join('\n')
      c.request({ label: fileChange ? '변경 승인 요청' : '명령 실행 요청', detail, choices }, (decision) =>
        this.rpc.write({ id, result: { decision } }),
      )
      return
    }
    if (!p || p.threadId !== c.remote) return
    if (method === 'turn/started') this.turn = p.turn.id
    if (method === 'item/agentMessage/delta') c.delta(p.delta, p.itemId)
    if (method === 'item/started' || method === 'item/completed') {
      const it = p.item
      if (it.type === 'commandExecution') c.step(it.id, it.command, it.status, it.aggregatedOutput)
      if (it.type === 'fileChange') {
        c.step(it.id, it.changes.map((x) => x.path).join(', '), it.status)
      }
      if (it.type === 'agentMessage' && method === 'item/completed') c.reply(it.text, it.id)
    }
    if (method === 'turn/completed' && (!this.turn || this.turn === p.turn.id)) {
      this.turn = null
      c.finish(p.turn.status === 'completed' ? null : p.turn.error?.message || '작업이 중단됐어요.')
    }
  }
}

export class Gemini {
  // ACP reports thought levels for the active model only. Remember each
  // model's own options within this connection, never another model's.
  levels = new Map()
  configure(options) {
    const values = (opt) => (opt?.options || []).flatMap((o) => o.options || [o])
    this.modelOption = options.find((o) => o.category === 'model')
    this.effortOption = options.find((o) => o.category === 'thought_level')
    this.model = this.modelOption?.currentValue || this.model || 'default'
    const models = values(this.modelOption)
    if (!models.length) models.push({ value: this.model, name: this.model })
    const previous = this.levels
    this.levels = new Map(models.map(({ value }) => [
      value,
      value === this.model ? values(this.effortOption).map((o) => o.value) : previous.get(value) || [],
    ]))
    return models.map((m) => ({
      id: m.value,
      label: m.name || m.value,
      preferred: m.value === this.model,
      image: this.image,
      efforts: this.levels.get(m.value),
      default: m.value === this.model ? this.effortOption?.currentValue : '',
    }))
  }
  async setOption(option, value) {
    const result = await this.rpc.ask('session/set_config_option', {
      sessionId: this.ctx.remote,
      configId: option.id,
      value,
    })
    this.updateOptions(result.configOptions)
  }
  updateOptions(options) {
    this.ctx.models = this.configure(options)
    this.ctx.model = this.model
    this.ctx.effort = this.effortOption?.currentValue || ''
    this.ctx.touch()
  }
  async selectModel(model) {
    if (!this.ctx.models.some((m) => m.id === model)) throw Error('지원하지 않는 모델입니다.')
    if (this.model === model) {
      // A restored snapshot can name a different model than session/load.
      // Choosing the provider's current model then needs no RPC, but its
      // response must still describe the requested model.
      if (this.ctx.model !== model) {
        this.ctx.model = model
        this.ctx.effort = this.effortOption?.currentValue || ''
        this.ctx.touch()
      }
      return
    }
    if (this.modelOption) {
      await this.setOption(this.modelOption, model)
      if (this.model !== model) throw Error('선택한 모델로 변경하지 못했어요.')
      return
    }
    await this.rpc.ask('session/set_model', { sessionId: this.ctx.remote, modelId: model })
    this.model = this.ctx.model = model
    this.ctx.effort = ''
    this.ctx.touch()
  }
  async choose(model) {
    if (this.ctx.busy || this.ctx.choosing) throw Error('모델은 작업이 끝난 뒤 변경하세요.')
    this.ctx.choosing = true
    try {
      await this.selectModel(model)
    } finally {
      this.ctx.choosing = false
    }
  }
  async init(ctx) {
    this.ctx = ctx
    const rpc = (this.rpc = new Rpc(
      ctx.agent,
      ctx.cwd,
      (m) => this.handle(m),
      (err) => {
        if (ctx.driver === this) ctx.exit(err)
      },
    ))
    const caps = await rpc.ask('initialize', {
      protocolVersion: 1,
      clientCapabilities: {},
      clientInfo: { name: 'worky', version: '0.1.0' },
    })
    this.loading = true
    const res = await rpc.ask(ctx.remote ? 'session/load' : 'session/new', {
      cwd: ctx.cwd,
      mcpServers: [],
      ...(ctx.remote ? { sessionId: ctx.remote } : {}),
    })
    this.loading = false
    ctx.remote = res.sessionId || ctx.remote
    this.image = !!caps.agentCapabilities?.promptCapabilities?.image
    if (res.configOptions?.some((o) => ['model', 'thought_level'].includes(o.category)))
      return this.configure(res.configOptions)
    this.model = res.models?.currentModelId || 'default'
    const choices = res.models?.availableModels || [{ modelId: this.model, name: this.model }]
    return choices.map((v) => ({
      id: v.modelId,
      label: v.name || v.modelId,
      efforts: [],
      image: !!caps.agentCapabilities?.promptCapabilities?.image,
      preferred: v.modelId === this.model,
    }))
  }
  async start(m) {
    const sessionId = this.ctx.remote
    const runId = this.ctx.runId
    const finish = (error) => {
      if (this.ctx.runId === runId) this.ctx.finish(error)
    }
    if (this.model !== m.model) throw Error('실행할 모델이 변경됐어요. 다시 선택하세요.')
    if (m.effort && this.effortOption && m.effort !== this.effortOption.currentValue)
      await this.setOption(this.effortOption, m.effort)
    if (this.model !== m.model || (m.effort && this.effortOption?.currentValue !== m.effort))
      throw Error('선택한 모델과 생각 수준을 적용하지 못했어요.')
    const prompt = [{ type: 'text', text: m.text }]
    if (m.photo)
      prompt.push({ type: 'image', mimeType: m.photo.split(';')[0].slice(5), data: m.photo.split(',')[1] })
    this.rpc.ask('session/prompt', { sessionId, prompt }, 0).then(
      (r) => finish(r?.stopReason === 'end_turn' ? null : r?.stopReason || '작업 완료 확인 실패'),
      (err) => finish(err?.message || '작업 실행 실패'),
    )
  }
  stop() {
    this.rpc.write({ method: 'session/cancel', params: { sessionId: this.ctx.remote } })
  }
  close() {
    this.rpc?.end()
  }
  handle({ id, method, params: p }) {
    const c = this.ctx
    if (id != null) {
      if (method !== 'session/request_permission' || p.sessionId !== c.remote)
        return this.rpc.write({ id, error: { code: -32601, message: 'Not supported' } })
      const options = p.options.filter((o) => ['allow_once', 'reject_once'].includes(o.kind))
      const choices = options.map((o) => (o.kind === 'allow_once' ? 'accept' : 'decline'))
      choices.push('cancel')
      c.request(
        {
          label: '도구 승인 요청',
          detail: [p.toolCall.title, JSON.stringify(p.toolCall.rawInput)].join('\n'),
          choices,
        },
        (v) => {
          const opt = options[choices.indexOf(v)]
          this.rpc.write({
            id,
            result: {
              outcome: opt ? { outcome: 'selected', optionId: opt.optionId } : { outcome: 'cancelled' },
            },
          })
        },
      )
      return
    }
    if (this.loading || method !== 'session/update' || p.sessionId !== c.remote) return
    const u = p.update
    if (u.sessionUpdate === 'config_option_update') this.updateOptions(u.configOptions)
    if (u.sessionUpdate === 'agent_message_chunk' && u.content.type === 'text') c.delta(u.content.text)
    if (u.sessionUpdate.startsWith('tool_call')) c.step(u.toolCallId, u.title, u.status)
  }
}

// Use the user's installed SDK/CLI authentication. Never send credentials to the phone.
export class Claude {
  async init(ctx) {
    this.ctx = ctx
    const { query } = await import('@anthropic-ai/claude-agent-sdk')
    const cli = process.env.WORKY_CLAUDE || find(win ? 'claude.exe' : 'claude')
    this.query = cli
      ? ({ prompt, options }) => query({ prompt, options: { ...options, pathToClaudeCodeExecutable: cli } })
      : query
    const probe = this.query({ prompt: (async function* () {})(), options: { cwd: ctx.cwd } })
    try {
      return claudeModels(await probe.supportedModels())
    } finally {
      probe.close()
    }
  }
  async start(m) {
    const c = this.ctx
    const content = [{ type: 'text', text: m.text }]
    if (m.photo)
      content.push({
        type: 'image',
        source: { type: 'base64', media_type: m.photo.split(';')[0].slice(5), data: m.photo.split(',')[1] },
      })
    // Keep the input stream open for interactive tool permission callbacks.
    let release
    const end = new Promise((resolve) => {
      release = resolve
    })
    const prompt = (async function* () {
      yield {
        type: 'user',
        message: { role: 'user', content },
        parent_tool_use_id: null,
        session_id: c.remote || '',
      }
      await end
    })()
    const run = (this.run = this.query({
      prompt,
      options: {
        cwd: c.cwd,
        model: m.model,
        effort: m.effort || undefined,
        permissionMode: 'default',
        ...(c.remote ? { resume: c.remote } : {}),
        canUseTool: (name, input, { signal }) =>
          new Promise((resolve) => {
            const cancelled = { behavior: 'deny', message: '취소된 요청' }
            if (signal.aborted) return resolve(cancelled)
            const abort = () => {
              c.drop(key)
              resolve(cancelled)
            }
            const key = c.request(
              { label: name, detail: JSON.stringify(input, null, 2), choices: ['decline', 'accept'] },
              (v) => {
                signal.removeEventListener('abort', abort)
                resolve(
                  v === 'accept'
                    ? { behavior: 'allow', updatedInput: input }
                    : { behavior: 'deny', message: '사용자 거절' },
                )
              },
            )
            signal.addEventListener('abort', abort, { once: true })
          }),
      },
    }))
    this.consume(run, release)
      .catch((e) => c.finish(e?.message || 'Claude 작업 오류'))
      .finally(release)
  }
  async consume(run, release) {
    const c = this.ctx
    let limited = false
    let error = 'Claude 작업 결과를 받기 전에 연결이 종료됐어요.'
    for await (const ev of run) {
      if (ev.session_id) c.remote = ev.session_id
      if (ev.type === 'assistant') limited = ev.error === 'rate_limit'
      if (ev.type === 'assistant')
        for (const b of ev.message.content) {
          if (b.type === 'text') c.reply(b.text)
          if (b.type === 'tool_use') c.step(b.id, b.name + ' ' + JSON.stringify(b.input), 'running')
        }
      if (ev.type === 'user' && Array.isArray(ev.message.content))
        for (const b of ev.message.content)
          if (b.type === 'tool_result')
            c.step(
              b.tool_use_id,
              null,
              b.is_error ? 'failed' : 'completed',
              typeof b.content === 'string' ? b.content : '',
            )
      if (ev.type === 'result') {
        error = ev.is_error ? limited ? 'Claude 사용 한도 초과' : ev.errors?.join('\n') || ev.result || 'Claude 작업 오류' : null
        release()
      }
    }
    c.finish(error)
  }
  stop() {
    return this.run.interrupt()
  }
  close() {
    this.run?.close()
  }
}
export const providers = { codex: Codex, claude: Claude, gemini: Gemini, agy: Gemini }
