import assert from 'node:assert/strict'
import { once } from 'node:events'
import { mkdtemp, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import test from 'node:test'
import { devices } from '../server/devices.mjs'
import { bridge } from '../server/host.mjs'
import { providers } from '../server/providers.mjs'
import { Session } from '../server/session.mjs'
import { chooseModel, sendDraft, syncDraft } from '../expo/src/core/draft.mjs'

const models = [{ id: 'test', efforts: ['low', 'high'] }]
const message = { model: 'test', effort: 'low', text: '작업', mode: 'queue' }

test('two phones, a lost reply, stale actions and a restart through the HTTP bridge', async (t) => {
  const dir = await mkdtemp(join(tmpdir(), 'worky-delivery-'))
  const starts = []
  let session, host
  providers.fixture = class {
    async init(ctx) {
      session = ctx
      return models
    }
    async start(m) { starts.push(m.text) }
    close() {}
  }
  async function start() {
    host = await bridge([resolve('.')], dir, { devices: devices(join(dir, 'devices.json')) })
    host.server.listen(0, '127.0.0.1')
    await once(host.server, 'listening')
  }
  async function stop() {
    if (!host?.server.listening) return
    const closed = once(host.server, 'close')
    host.server.close()
    await closed
  }
  t.after(async () => {
    delete providers.fixture
    await stop()
    await rm(dir, { recursive: true, force: true })
  })
  async function post(token, op, params = {}) {
    const res = await fetch('http://127.0.0.1:' + host.server.address().port + '/api', {
      method: 'POST',
      headers: { authorization: 'Bearer ' + token, 'content-type': 'application/json' },
      body: JSON.stringify({ op, ...params }),
    })
    const data = await res.json()
    if (!res.ok) throw Error(data.error)
    return data
  }
  await start()
  const a = (await post(host.issue(), 'pair')).key
  const b = (await post(host.issue(), 'pair')).key
  const { trees } = await post(a, 'sync')
  const original = await post(a, 'create', { cwd: trees[0].cwd, agent: 'fixture' })
  const { id } = original
  const view = async (key) => (await post(key, 'sync', { id })).active
  const draft = { ...message }
  let first
  await assert.rejects(sendDraft(draft, original, async (payload) => {
    first = payload
    await post(a, 'send', { id, ...payload })
    throw Error('lost reply')
  }), /lost reply/)
  const running = await view(b)
  await sendDraft(draft, running, (p) => post(a, 'send', { id, ...p }))
  assert.deepEqual(starts, ['작업'])
  assert.deepEqual((await view(a)).queue, [])
  assert.equal(draft.text, '')

  // An intentionally repeated message after acknowledgement is a new request.
  draft.text = message.text
  await sendDraft(draft, running, (p) => post(a, 'send', { id, ...p }))
  assert.equal((await view(b)).queue.length, 1)
  session.finish()
  await assert.rejects(sendDraft({ ...message }, running, (p) => post(b, 'send', { id, ...p })), /작업이 바뀌/)
  const current = await view(b)
  assert.notEqual(running.runId, current.runId)
  await sendDraft({ ...message, text: '대기' }, current, (p) => post(b, 'send', { id, ...p }))
  await stop()
  await start()
  const restored = await view(a)
  assert.equal(restored.ready, false)
  assert.equal(restored.queue.length, 0)
  assert.match(restored.messages.at(-1).text, /예약 1건/)
  await post(b, 'connect', { id })
  await post(a, 'send', { id, ...first })
  assert.deepEqual(starts, ['작업', '작업'])
})

test('sync acknowledges only submitted fields, including when the first response never arrives', async () => {
  const s = new Session({ models, driver: { start() {} } })
  const d = { ...message, ref: { text: 'source' } }
  await assert.rejects(sendDraft(d, s.view(), async (p) => {
    await s.send(p)
    throw Error('lost reply')
  }))
  d.text = 'new text'
  syncDraft(d, s.view())
  assert.equal(d.text, 'new text')
  assert.equal(d.ref, null)
})

test('switching models preserves an attachment until the user removes or sends it', async () => {
  const photo = 'data:image/jpeg;base64,YQ=='
  const draft = { ...message, photo }
  const s = new Session({ models, driver: { start() {} } })
  await chooseModel(draft, s.view(), models[0])
  assert.equal(draft.photo, photo)
  await assert.rejects(sendDraft(draft, s.view(), (p) => s.send(p)), /사진/)
  assert.equal(draft.photo, photo)
  s.models = [{ id: 'image', efforts: [], image: true }]
  await chooseModel(draft, s.view(), s.models[0])
  await sendDraft(draft, s.view(), (p) => s.send(p))
  assert.equal(draft.photo, '')
  assert.match(s.messages.at(-1).text, /사진/)
})

test('concurrent copies share an in-flight result and a rejected start can be retried', async () => {
  let calls = 0
  const gate = Promise.withResolvers()
  const s = new Session({ models, driver: { start() { calls++; return gate.promise } } })
  const payload = { ...message, mode: 'start', requestId: 'b'.repeat(32) }
  const responses = [s.send(payload), s.send(payload)]
  assert.equal(calls, 1)
  gate.reject(Error('not started'))
  for (const response of responses) await assert.rejects(response, /not started/)
  assert.equal(s.view().accepted.length, 0)
  s.driver.start = () => { calls++ }
  await s.send(payload)
  await s.send(payload)
  assert.equal(calls, 2)
})
