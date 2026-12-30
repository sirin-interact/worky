import test from 'node:test'
import assert from 'node:assert/strict'
import { mkdtemp, writeFile, mkdir, rm, readFile, realpath } from 'node:fs/promises'
import { createHash } from 'node:crypto'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { spawn, execFileSync } from 'node:child_process'
import { existsSync } from 'node:fs'
import { once } from 'node:events'
import { setTimeout as wait } from 'node:timers/promises'
import { Session } from '../server/session.mjs'
import { bridge } from '../server/host.mjs'
import { Terminals } from '../server/worky.mjs'
import { decodeFrame } from '../../../packages/protocol/src/frames.ts'
import { browse, changes, diff, worktrees } from '../server/files.mjs'
import { codexModels, claudeModels, Codex, Claude, Gemini } from '../server/providers.mjs'
import { chooseModel, sendDraft, syncDraft } from '../expo/src/core/draft.mjs'
import { acpSession } from './acp-fixture.mjs'

const sample = { id: 'example', efforts: ['medium', 'high'], default: 'medium', image: true }
const msg = { model: sample.id, effort: 'medium', text: '한글 입력', mode: 'start' }
class Fake {
  log = []
  async init(c) {
    this.c = c
    return [sample]
  }
  async start(m) {
    this.log.push(m)
  }
  async steer(m) {
    this.log.push(m)
  }
  async stop() {
    this.c.finish('interrupted')
  }
}
test('a start failure with an empty message must not run queued work', async () => {
  const s = new Session()
  const gate = Promise.withResolvers()
  let calls = 0
  await s.connect(class extends Fake {
    start() { calls++; return gate.promise }
  })
  const first = s.send(msg)
  await s.send({ ...msg, mode: 'queue' })
  gate.reject(Error(''))
  await assert.rejects(first)
  assert.equal(calls, 1)
  assert.equal(s.busy, false)
  assert.match(s.messages.at(-1).text, /취소/)
})
test('a late ACP prompt cannot complete the next run', async () => {
  const { session: s, finish } = acpSession('gemini')
  await s.send({ ...msg, model: 'A', effort: 'low' })
  s.exit(Error('closed'))
  await s.connect(Fake)
  await s.send(msg)
  const id = s.runId
  await finish()
  assert.equal(s.runId, id)
  assert.equal(s.busy, true)
})
test('Claude ending without a result cancels queued work', async () => {
  const s = new Session({ models: [sample] })
  const driver = new Claude()
  driver.ctx = s
  s.driver = driver
  const gate = Promise.withResolvers()
  let calls = 0
  driver.query = async function* () {
    calls++
    await gate.promise
    yield { type: 'system' }
  }
  await s.send(msg)
  await s.send({ ...msg, mode: 'queue' })
  gate.resolve()
  await wait(0)
  assert.equal(calls, 1)
  assert.match(s.messages.at(-1).text, /결과.*취소/)
})
test('live history retains the visible window and active approval metadata', () => {
  const s = new Session()
  s.step('open', 'pending path', 'running')
  for (let i = 0; i < 1000; i++) {
    s.reply('text', String(i))
    s.step(String(i), 'done', 'completed', 'x'.repeat(6000))
  }
  assert.equal(s.messages.length, 200)
  assert.equal(s.steps.length, 101)
  assert.equal(s.steps[0].title, 'pending path')
  assert.equal(s.view().steps[0].id, '900')
  assert.equal(s.view().messages[0].id, '800')
})
test('effort discovery and unsupported levels', async () => {
  assert.deepEqual(
    codexModels([
      {
        model: 'x',
        supportedReasoningEfforts: ['low', 'high', 'future'].map((reasoningEffort) => ({ reasoningEffort })),
      },
    ])[0].efforts,
    ['low', 'high'],
  )
  assert.deepEqual(claudeModels([{ value: 'a', supportedEffortLevels: ['high', 'max'] }])[0].efforts, [
    'high',
    'max',
  ])
  const s = new Session({})
  await s.connect(Fake)
  await assert.rejects(s.send({ ...msg, effort: 'ultra' }))
  await assert.rejects(s.send({ ...msg, photo: 'javascript:bad' }))
  assert.equal(s.driver.log.length, 0)
})
test('one conversation continues after completion; steering, FIFO, stop and cancellation', async () => {
  const s = new Session({})
  await s.connect(Fake)
  await s.send(msg)
  await assert.rejects(s.send(msg))
  await s.send({ ...msg, mode: 'steer', text: '바로 적용' })
  await s.send({ ...msg, mode: 'queue', text: '취소' })
  s.cancel(s.queue[0].id)
  await s.send({ ...msg, mode: 'queue', text: '다음', effort: 'high' })
  s.finish()
  await wait(0)
  assert.equal(s.busy, true)
  assert.equal(s.driver.log.at(-1).effort, 'high')
  s.finish()
  assert.equal(s.busy, false)
  await s.send({ ...msg, text: '이어서' })
  await s.send({ ...msg, mode: 'queue', text: '폐기' })
  await s.stop()
  assert.equal(s.queue.length, 0)
  assert.deepEqual(
    s.driver.log.map((m) => m.text),
    ['한글 입력', '바로 적용', '다음', '이어서'],
  )
})
test('late steering and stop requests cannot affect the next turn with identical settings', async () => {
  const s = new Session({})
  await s.connect(Fake)
  await s.send(msg)
  const first = s.view()
  const draft = { ...msg, mode: 'steer', text: 'for the first turn' }
  await s.send({ ...msg, mode: 'queue', text: 'second' })
  const queued = s.queue[0].id
  s.finish()
  await wait(0)
  assert.notEqual(first.runId, s.view().runId)
  assert.throws(() => s.cancel(queued), /이미 시작/)
  await assert.rejects(sendDraft(draft, first, (payload) => s.send(payload)), /작업이 바뀌었어요/)
  await assert.rejects(s.stop(first.runId), /작업이 바뀌었어요/)
  assert.equal(s.busy, true)
  assert.equal(draft.text, 'for the first turn')
  assert.deepEqual(s.driver.log.map((m) => m.text), [msg.text, 'second'])
  await s.stop(s.view().runId)
  assert.equal(s.busy, false)
})
test('interleaved steering and Codex chunks produce a single complete answer', async () => {
  const s = new Session({})
  await s.connect(Fake)
  await s.send(msg)
  s.delta('before', 'item')
  await s.send({ ...msg, mode: 'steer', text: 'steer', runId: s.view().runId })
  s.delta('after', 'item')
  assert.deepEqual(s.messages.map((m) => m.text), [msg.text, 'beforeafter', 'steer'])
  s.reply('final answer', 'item')
  assert.deepEqual(s.snapshot().messages.map((m) => m.text), [msg.text, 'final answer', 'steer'])
})
test('a delayed send clears only the submitted draft fields', async () => {
  const draft = { ...msg, mode: 'queue', ref: { text: 'first' }, photo: 'photo1' }
  const response = Promise.withResolvers()
  const sending = sendDraft(draft, { busy: false }, ({ requestId, ...payload }) => {
    assert.match(requestId, /^[a-f0-9]{32}$/)
    assert.deepEqual(payload, { ...msg, text: 'first\n\n' + msg.text, photo: 'photo1' })
    return response.promise
  })
  const next = { ...draft, text: 'next', ref: { text: 'second' }, photo: 'photo2', mode: 'steer' }
  Object.assign(draft, next)
  response.resolve()
  await sending
  assert.deepEqual(draft, next)
  const active = { model: 'other', effort: '', busy: true }
  await assert.rejects(sendDraft(draft, active, () => Promise.reject(Error('offline'))), /offline/)
  assert.deepEqual(draft, next)
  await sendDraft(draft, active, async ({ requestId, ...payload }) => {
    assert.match(requestId, /^[a-f0-9]{32}$/)
    assert.deepEqual(payload, {
      mode: 'steer', model: 'other', effort: '', text: 'second\n\nnext', photo: 'photo2',
    })
  })
  assert.deepEqual(draft, { ...msg, text: '', mode: 'queue', ref: null, photo: '' })
})
test('approvals must refer to a live request and an offered decision', () => {
  const s = new Session({})
  let result
  const key = s.request({ choices: ['decline', 'accept'] }, (v) => (result = v))
  assert.throws(() => s.answer({ key, value: 'acceptForSession' }))
  s.answer({ key, value: 'accept' })
  assert.equal(result, 'accept')
  assert.throws(() => s.answer({ key, value: 'accept' }))
})
test('Codex approvals use the requested item even when a newer file or command has started', () => {
  const s = new Session({ remote: 'thread' })
  const driver = new Codex()
  driver.ctx = s
  for (const id of ['first', 'second']) {
    driver.handle({
      method: 'item/started',
      params: { threadId: 'thread', item: { type: 'fileChange', id, changes: [{ path: id + '.js' }] } },
    })
  }
  driver.handle({
    id: 1, method: 'item/fileChange/requestApproval',
    params: { threadId: 'thread', itemId: 'first', grantRoot: 'project' },
  })
  driver.handle({
    id: 2, method: 'item/commandExecution/requestApproval',
    params: { threadId: 'thread', itemId: 'unknown-command' },
  })
  assert.match(s.pending[0].detail, /first\.js/)
  assert.match(s.pending[0].detail, /project/)
  assert.doesNotMatch(s.pending[0].detail, /second\.js/)
  assert.equal(s.pending[1].label, '명령 실행 요청')
  assert.equal(s.pending[1].detail, 'unknown-command')
})
test('a partial or blank answer leaves the question available for correction', () => {
  const s = new Session({})
  const results = []
  const key = s.request({ questions: [{ id: 'a' }, { id: 'b' }] }, (v) => results.push(v))
  const value = { a: { answers: ['yes'] }, b: { answers: ['  '] } }
  assert.throws(() => s.answer({ key, value }), /모든 질문/)
  assert.equal(s.pending.length, 1)
  assert.equal(results.length, 0)
  value.b.answers = ['no']
  s.answer({ key, value })
  assert.deepEqual(results, [value])
})
test('ACP does not infer levels for unseen models and applies a selected level before prompting', async () => {
  const s = new Session({ remote: 'remote-id' })
  const g = new Gemini()
  g.ctx = s
  const options = [
    {
      category: 'model',
      id: 'models',
      currentValue: 'm1',
      options: [
        { value: 'm1', name: 'One' },
        { value: 'm2', name: 'Two' },
      ],
    },
    {
      category: 'thought_level',
      id: 'effort',
      currentValue: 'low',
      options: [{ value: 'low' }, { value: 'high' }],
    },
  ]
  s.models = g.configure(options)
  assert.deepEqual(s.models[0].efforts, ['low', 'high'])
  assert.deepEqual(s.models[1].efforts, [])
  const calls = []
  g.rpc = {
    ask: async (method, params) => {
      calls.push({ method, params })
      if (method === 'session/set_config_option')
        return {
          configOptions: options.map((x) => (x.id === 'effort' ? { ...x, currentValue: params.value } : x)),
        }
      return { stopReason: 'end_turn' }
    },
  }
  await g.start({ model: 'm1', text: 'test', effort: 'high' })
  assert.equal(calls[0].method, 'session/set_config_option')
  assert.equal(calls[0].params.value, 'high')
  assert.equal(calls[1].method, 'session/prompt')
})
test('ACP model selection waits for the queued turn and stays immediate when idle', async () => {
  for (const agent of ['gemini', 'agy']) {
    const s = new Session({ agent, busy: true, model: 'm1', effort: 'high' })
    const g = new Gemini()
    s.driver = g
    g.ctx = s
    const options = [
      { category: 'model', id: 'model', currentValue: 'm1', options: [{ value: 'm1' }, { value: 'm2' }] },
      { category: 'thought_level', id: 'level', currentValue: 'high', options: [{ value: 'high' }] },
    ]
    s.models = g.configure(options)
    const calls = []
    g.rpc = {
      async ask(method, params) {
        calls.push([method, params.value])
        if (method === 'session/prompt') return { stopReason: 'end_turn' }
        return { configOptions: [{ ...options[0], currentValue: params.value }, options[1]] }
      },
    }
    const choose = async (model) => {
      await g.choose(model)
      return s.view()
    }
    const draft = { model: 'm1', effort: 'high', text: 'next', mode: 'queue' }
    await chooseModel(draft, s.view(), s.models[1], choose)
    assert.equal(draft.effort, '')
    await sendDraft(draft, s.view(), (payload) => s.send(payload))
    assert.equal(s.queue[0].model, 'm2')
    assert.equal(s.model, 'm1')
    assert.deepEqual(calls, [])
    s.finish()
    await wait(0)
    assert.deepEqual(calls, [['session/set_config_option', 'm2'], ['session/prompt', undefined]])
    assert.equal(s.view().effort, 'high')
    assert.equal(s.snapshot().messages.at(-1).effort, 'high')
    await chooseModel(draft, s.view(), s.models[0], choose)
    assert.equal(s.model, 'm1')
    assert.equal(draft.effort, 'high')
  }
})
test('ACP restores the queued model before validating effort, including a following turn', async () => {
  for (const agent of ['gemini', 'agy']) {
    const s = new Session({ agent, busy: true, model: 'A', effort: 'low' })
    const g = new Gemini()
    s.driver = g
    g.ctx = s
    let model = 'A'
    let level = 'low'
    const options = () => [
      { category: 'model', id: 'model', currentValue: model, options: [{ value: 'A' }, { value: 'B' }] },
      {
        category: 'thought_level', id: 'level', currentValue: level,
        options: model === 'A' ? [{ value: 'low' }, { value: 'high' }] : [{ value: 'low' }],
      },
    ]
    s.models = g.configure(options())
    const prompts = []
    g.rpc = {
      async ask(method, params) {
        if (method === 'session/prompt') {
          prompts.push([model, level, params.prompt[0].text])
          return { stopReason: 'end_turn' }
        }
        if (params.configId === 'model') {
          model = params.value
          level = 'low'
        } else level = params.value
        return { configOptions: options() }
      },
    }
    await s.send({ mode: 'queue', model: 'B', text: 'one' })
    await s.send({ mode: 'queue', model: 'A', effort: 'high', text: 'two' })
    await s.send({ mode: 'queue', model: 'A', effort: 'low', text: 'three' })
    s.finish()
    assert.equal(s.busy, true)
    await assert.rejects(s.send({ mode: 'start', model: 'B', text: 'overtake' }))
    await wait(0)
    assert.deepEqual(prompts, [['B', 'low', 'one'], ['A', 'high', 'two'], ['A', 'low', 'three']])
    assert.equal(s.busy, false)
    assert.equal(s.queue.length, 0)
  }
})
test('a change of effort options never redirects a draft to the running model', () => {
  for (const agent of ['gemini', 'agy', 'codex', 'claude']) {
    const draft = { mode: 'queue', model: 'A', effort: 'high', text: 'draft', ref: { text: 'code' }, photo: 'img' }
    const session = {
      agent, ready: true, busy: true, model: 'B', effort: 'low',
      models: [{ id: 'A', efforts: ['medium'], default: 'medium' }, { id: 'B', efforts: ['low'] }],
    }
    syncDraft(draft, { ...session, ready: false, models: [] })
    assert.equal(draft.effort, 'high')
    syncDraft(draft, session)
    assert.equal(draft.model, 'A')
    assert.equal(draft.effort, 'medium')
    const saved = structuredClone(draft)
    syncDraft(draft, { ...session, models: [session.models[1]] })
    assert.deepEqual(draft, saved)
    syncDraft(draft, { ...session, models: [{ id: 'A', efforts: [] }, session.models[1]] })
    assert.deepEqual(draft, { ...saved, effort: '' })
  }
})
test('delayed or mismatched ACP selections cannot submit the old model or overwrite the draft', async () => {
  const { session } = acpSession('agy')
  const view = session.view()
  const draft = { mode: 'queue', model: 'A', effort: 'high', text: 'draft' }
  const response = Promise.withResolvers()
  const selecting = chooseModel(draft, view, view.models[1], () => response.promise)
  const sent = []
  await assert.rejects(sendDraft(draft, view, (p) => sent.push(p)), /모델 변경/)
  await assert.rejects(chooseModel(draft, view, view.models[2], async () => view), /모델 변경/)
  assert.deepEqual(sent, [])
  draft.text = 'typing while waiting'
  response.resolve(view)
  await assert.rejects(selecting, /선택한 모델/)
  assert.deepEqual(draft, { mode: 'queue', model: 'A', effort: 'high', text: 'typing while waiting' })
  await chooseModel(draft, view, view.models[0], async () => view)
  assert.equal(draft.effort, 'high')
})
test('ACP remembers only the selected model’s levels and revalidates them at execution time', async () => {
  const { session: s, prompts, levels, finish } = acpSession('gemini')
  await s.send({ mode: 'start', model: 'A', effort: 'high', text: 'initial' })
  await s.send({ mode: 'queue', model: 'B', text: 'second' })
  await finish()
  assert.deepEqual(s.models.map((m) => m.efforts), [['low', 'high'], ['low'], []])
  for (const model of ['B', 'C'])
    await assert.rejects(s.send({ mode: 'queue', model, effort: 'high', text: 'invalid' }), /생각 수준/)
  await s.send({ mode: 'queue', model: 'A', effort: 'high', text: 'previously valid' })
  levels.A = ['low']
  await finish()
  assert.deepEqual(prompts, [['A', 'high', 'initial'], ['B', 'low', 'second']])
  assert.equal(s.busy, false)
  assert.match(s.messages.at(-1).text, /예약 요청.*생각 수준/)
  assert.deepEqual(s.models[0].efforts, ['low'])
})
test('choosing the already loaded ACP model corrects stale saved session metadata', async () => {
  const { session: s, provider } = acpSession('agy')
  s.model = 'B'
  s.effort = ''
  await provider.choose('A')
  assert.equal(s.view().model, 'A')
  assert.equal(s.view().effort, 'low')
})
test('disconnect during model selection cannot acknowledge an unsent draft', async () => {
  const { session: s, prompts } = acpSession('gemini')
  const draft = { mode: 'queue', model: 'A', effort: 'high', text: 'keep me' }
  const sending = sendDraft(draft, s.view(), (payload) => s.send(payload))
  s.exit(Error('offline'))
  await assert.rejects(sending, /연결/)
  assert.equal(draft.text, 'keep me')
  assert.deepEqual(prompts, [])
})
test('queued validation failure is visible and does not leave a stuck queue', async () => {
  const s = new Session({})
  await s.connect(Fake)
  await s.send(msg)
  await s.send({ ...msg, mode: 'queue', text: 'retry this', effort: 'high' })
  await s.send({ ...msg, mode: 'queue', text: 'later' })
  s.models = [{ ...sample, efforts: ['medium'] }]
  s.finish()
  await wait(0)
  assert.equal(s.messages.at(-2).text, 'retry this')
  assert.match(s.messages.at(-1).text, /예약 요청.*생각 수준.*취소/)
  assert.equal(s.busy, false)
  assert.equal(s.queue.length, 0)
  await s.send(msg)
  assert.equal(s.driver.log.length, 2)
})
test('Claude settles cancelled permissions without blocking the turn or keeping an approval open', async () => {
  const s = new Session({ models: [sample] })
  const driver = new Claude()
  s.driver = driver
  driver.ctx = s
  const controller = new AbortController()
  const answers = []
  driver.query = async function* ({ options }) {
    for (let n = 0; n < 2; n++) {
      const decision = await options.canUseTool('Read', {}, { signal: controller.signal })
      answers.push(decision.behavior)
    }
    yield { type: 'result', is_error: false }
  }
  await s.send(msg)
  assert.equal(s.pending.length, 1)
  controller.abort()
  await wait(0)
  assert.deepEqual(answers, ['deny', 'deny'])
  assert.equal(s.pending.length, 0)
  assert.equal(s.busy, false)
})
test('a late Codex start response cannot replace the next active turn ID', async () => {
  const s = new Session({ remote: 'thread', models: [sample] })
  const driver = new Codex()
  driver.ctx = s
  driver.opened = true
  s.driver = driver
  const first = Promise.withResolvers()
  let starts = 0
  driver.rpc = {
    ask: async () => ++starts === 1 ? first.promise : { turn: { id: 'second' } },
  }
  const starting = s.send(msg)
  await s.send({ ...msg, mode: 'queue' })
  driver.handle({
    method: 'turn/completed',
    params: { threadId: 'thread', turn: { id: 'first', status: 'completed' } },
  })
  await wait(0)
  first.resolve({ turn: { id: 'first' } })
  await starting
  assert.equal(driver.turn, 'second')
  assert.equal(s.busy, true)
})
test('Codex sends selected effort and exact active turn, Gemini maps offered permission IDs', async () => {
  const c = new Session({ remote: 'thread1', busy: true })
  const driver = new Codex()
  const sent = []
  driver.ctx = c
  driver.opened = true
  driver.rpc = {
    ask: async (method, params) => {
      sent.push({ method, params })
      return { turn: { id: 't' } }
    },
  }
  await driver.start(msg)
  await driver.steer(msg)
  assert.equal(sent[0].params.effort, 'medium')
  assert.equal(sent[1].params.expectedTurnId, 't')
  assert.equal(sent[1].params.effort, undefined)
  const g = new Gemini()
  g.ctx = c
  g.rpc = { write: (v) => sent.push(v) }
  g.handle({
    id: 1,
    method: 'session/request_permission',
    params: {
      sessionId: 'thread1',
      toolCall: { title: 'test' },
      options: [
        { kind: 'allow_once', optionId: 'one' },
        { kind: 'allow_always', optionId: 'many' },
      ],
    },
  })
  c.answer({ key: c.pending[0].key, value: 'accept' })
  assert.equal(sent.at(-1).result.outcome.optionId, 'one')
})
async function repo(t) {
  const dir = await mkdtemp(join(tmpdir(), 'worky-mobile-'))
  t.after(() => rm(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 150 }))
  const run = (...args) => execFileSync('git', args, { cwd: dir, windowsHide: true })
  run('init', '-b', 'test')
  await writeFile(join(dir, 'a.txt'), 'one\n')
  run('add', 'a.txt')
  run('-c', 'user.name=Worky', '-c', 'user.email=test@example.org', 'commit', '-m', 'fixture')
  return dir
}
test('refresh restores missing worktrees and failed persistence is retried at shutdown', async (t) => {
  const cwd = await realpath(await repo(t))
  const state = join(cwd, 'state')
  const linked = join(cwd, 'linked')
  await mkdir(state)
  const cache = join(state, createHash('sha256').update(JSON.stringify([cwd])).digest('hex') + '.json')
  await writeFile(cache, JSON.stringify([{ id: 'restored', cwd: linked, name: 'saved' }]))
  const failure = Promise.withResolvers()
  const saved = []
  const host = await bridge([cwd], state, { onSaveError: (message) => {
    saved.push(message)
    if (message) failure.resolve(message)
  } })
  host.server.listen(0, '127.0.0.1')
  await once(host.server, 'listening')
  t.after(() => { if (host.server.listening) host.server.close() })
  async function call(token, op, extra) {
    const res = await fetch('http://127.0.0.1:' + host.server.address().port + '/api', {
      method: 'POST',
      headers: { 'content-type': 'application/json', authorization: 'Bearer ' + token },
      body: JSON.stringify({ op, ...extra }),
    })
    assert.equal(res.status, 200)
    return res.json()
  }
  const { key } = await call(host.issue(), 'pair')
  assert.deepEqual((await call(key, 'sync')).list, [])
  gitAt(cwd, 'worktree', 'add', '-b', 'restored', linked)
  const sync = () => call(key, 'sync', { id: 'restored', refresh: true })
  const refreshed = await sync()
  assert.deepEqual(refreshed.trees.map((tree) => tree.cwd), [cwd, linked])
  assert.equal(refreshed.active?.name, 'saved')
  await mkdir(cache + '.tmp')
  // A failed agent initialization should never be necessary for the save test.
  const { providers } = await import('../server/providers.mjs')
  providers.fixture = class extends Fake { close() {} }
  t.after(() => { delete providers.fixture })
  await call(key, 'create', { agent: 'fixture', cwd })
  assert.match(await Promise.race([failure.promise, wait(4000, 'timeout', { ref: false })]), /저장 실패/)
  assert.equal((await sync()).list.length, 2)
  assert.equal(JSON.parse(await readFile(cache, 'utf8')).length, 1)
  await rm(cache + '.tmp', { recursive: true })
  const closed = once(host.server, 'close')
  host.server.close()
  await closed
  assert.equal(saved.at(-1), '')
  assert.equal(JSON.parse(await readFile(cache, 'utf8')).length, 2)
})
test('bare repositories expose only their linked working directories', async (t) => {
  const cwd = await repo(t)
  const bare = join(cwd, 'mirror.git')
  const linked = join(cwd, 'linked')
  execFileSync('git', ['clone', '--bare', '--quiet', cwd, bare], { windowsHide: true })
  assert.deepEqual(await worktrees([bare]), [])
  execFileSync('git', ['-C', bare, 'worktree', 'add', '--quiet', '-b', 'bare', linked], { windowsHide: true })
  const trees = await worktrees([bare])
  assert.deepEqual(trees.map((t) => t.branch), ['bare'])
  assert.deepEqual((await changes(trees[0].cwd)).files, [])
})
test('diff, worktree and repository containment', async (t) => {
  const cwd = await repo(t)
  await writeFile(join(cwd, 'a.txt'), 'two\n')
  await writeFile(join(cwd, '신규.txt'), '안녕')
  assert.equal((await worktrees([cwd]))[0].branch, 'test')
  assert.equal((await changes(cwd)).files.length, 2)
  assert.match((await diff(cwd, 'a.txt')).text, /\+two/)
  assert.match((await diff(cwd, '신규.txt')).text, /\+안녕/)
  await assert.rejects(browse(cwd, '../outside'))
  await assert.rejects(browse(cwd, '.git/config'))
})
const gitAt = (cwd, ...args) => execFileSync('git', args, { cwd, windowsHide: true })
test('review: dot-prefixed names remain readable', async (t) => {
  const cwd = await repo(t)
  await writeFile(join(cwd, '..notes'), 'hello')
  assert.equal((await browse(cwd, '..notes')).text, 'hello')
})
test('review: new files have exact hunk counts and no phantom line', async (t) => {
  const cwd = await repo(t)
  await writeFile(join(cwd, 'new'), 'first\r\n\r\nlast\r\n')
  assert.equal((await diff(cwd, 'new')).text, '@@ -0,0 +1,3 @@\n+first\n+\n+last')
  await writeFile(join(cwd, 'new'), '')
  assert.equal((await diff(cwd, 'new')).text, '')
})
test('review: compare recreated files against HEAD once', async (t) => {
  const cwd = await repo(t)
  gitAt(cwd, 'rm', '--cached', 'a.txt')
  await writeFile(join(cwd, 'a.txt'), 'two\n')
  const { files } = await changes(cwd)
  assert.deepEqual(files.map((x) => [x.name, x.add, x.del]), [['a.txt', 1, 1]])
  assert.match((await diff(cwd, 'a.txt')).text, /-one\n\+two/)
})
test('review: unborn branches compare the disk to an empty tree', async (t) => {
  const cwd = await repo(t)
  gitAt(cwd, 'checkout', '--orphan', 'fresh')
  await rm(join(cwd, 'a.txt'))
  assert.deepEqual((await changes(cwd)).files, [])
})
test('review: color and blank-line preferences cannot change patch parsing', async (t) => {
  const cwd = await repo(t)
  gitAt(cwd, 'config', 'color.diff', 'always')
  gitAt(cwd, 'config', 'diff.suppressBlankEmpty', 'true')
  await writeFile(join(cwd, 'a.txt'), 'two\n')
  assert.match((await diff(cwd, 'a.txt')).text, /^@@ /m)
})
test('review: nested repositories do not create unopenable file rows', async (t) => {
  const cwd = await repo(t)
  gitAt(cwd, 'init', 'nested')
  assert.deepEqual((await changes(cwd)).files, [])
})
test('review: identical repository names still have distinct project filters', async (t) => {
  const cwd = await repo(t)
  const roots = ['one/repo', 'two/repo'].map((p) => join(cwd, p))
  for (const root of roots) gitAt(cwd, 'init', root)
  assert.equal(new Set((await worktrees(roots)).map((x) => x.project)).size, 2)
})
test('single-use pairing, authorized refresh, revocation', async (t) => {
  const dir = await repo(t)
  const host = await bridge([dir], join(dir, 'state'))
  host.server.listen(0, '127.0.0.1')
  await once(host.server, 'listening')
  t.after(() => host.server.close())
  const request = (token, op) =>
    fetch('http://127.0.0.1:' + host.server.address().port + '/api', {
      method: 'POST',
      headers: { 'content-type': 'application/json', authorization: 'Bearer ' + token },
      body: JSON.stringify({ op }),
    })
  const url = 'http://127.0.0.1:' + host.server.address().port
  for (const path of ['/', '/index.html', '/app.js']) assert.equal((await fetch(url + path)).status, 404)
  assert.equal((await fetch(url + '/api', { method: 'HEAD' })).status, 404)
  const code = host.issue()
  const { key } = await (await request(code, 'pair')).json()
  assert.ok(key)
  assert.equal((await request(code, 'pair')).status, 401)
  assert.equal((await request(key, 'sync')).status, 200)
  host.revoke()
  assert.equal((await request(key, 'sync')).status, 401)
})
test('terminal replies carry live output offsets and never become input frames', (t) => {
  const term = new Terminals()
  const sent = []
  const ws = { send: (bytes) => sent.push(decodeFrame(bytes)), close() {} }
  term.views.set('phone', { ws, channel: 7, events: [], head: 80, end: 104 })
  t.after(() => term.dispose())
  term.poll({
    viewId: 'phone',
    replies: [80, 100, 105].map((offset) => ({ offset, data: '\x1b[2;8R' })),
  })
  assert.equal(sent.length, 1)
  assert.deepEqual(sent[0], {
    type: 'reply', channel: 7, offset: 100, payload: new TextEncoder().encode('\x1b[2;8R'),
  })
})
const exe = resolve('dist', process.platform === 'win32' ? 'workyd.exe' : 'workyd')
test(
  'workyd live terminal receives explicit input and survives detach',
  { skip: !existsSync(exe), timeout: 45000 },
  async (t) => {
    let child
    t.after(async () => {
      if (!child || child.exitCode !== null || child.signalCode !== null) return
      const closed = once(child, 'close')
      child.kill()
      await closed
    })
    const cwd = await repo(t)
    const config = join(cwd, 'private')
    await mkdir(config)
    child = spawn(exe, ['-addr', '127.0.0.1:0', '-config-dir', config], { windowsHide: true })
    const [data] = await once(child.stderr, 'data')
    const addr = String(data).match(/127\.0\.0\.1:\d+/)?.[0]
    assert.ok(addr)
    const term = new Terminals('ws://' + addr + '/v1/ws', join(config, 'token'))
    t.after(() => term.dispose())
    const view = await term.open(cwd, 'new')
    const info = async () => (await term.open(cwd)).sessions.find((s) => s.id === view.session.id)
    const owner = (await info()).sizeOwner
    assert.ok(owner)
    const viewer = await term.open(cwd, view.session.id, 'other-phone')
    assert.equal((await info()).sizeOwner, owner)
    assert.throws(() => term.poll({ viewId: viewer.id, detach: true }, 'different-phone'))
    assert.ok(term.views.has(viewer.id))
    term.detachDevice('other-phone')
    assert.equal(term.views.has(viewer.id), false)
    assert.ok(term.views.has(view.id))
    await wait(700)
    term.poll({ viewId: view.id, input: 'echo WORKY_MOBILE_CHECK\r' })
    let output = ''
    for (let i = 0; i < 35; i++) {
      await wait(150)
      for (const e of term.poll({ viewId: view.id }).events)
        if (e.type === 'output') output += Buffer.from(e.payload, 'base64').toString()
      if (output.includes('WORKY_MOBILE_CHECK')) break
    }
    assert.ok(output.includes('WORKY_MOBILE_CHECK'))
    term.close(view.id)
    const sessions = await term.open(cwd)
    assert.ok(sessions.sessions.some((s) => s.id === view.session.id && s.status === 'running'))
    const reattached = await term.open(cwd, view.session.id)
    term.poll({ viewId: reattached.id, input: 'exit\r' })
    term.close(reattached.id)
    child.kill()
    await once(child, 'close')
  },
)
