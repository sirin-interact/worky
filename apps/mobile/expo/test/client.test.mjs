import { test } from 'node:test'
import assert from 'node:assert/strict'
import { Client, Sync, draft } from '../src/protocol.ts'
import { sendDraft, syncDraft } from '../src/core/draft.mjs'
import { queryReplies } from '../src/core/pty.mjs'
import xterm from '@xterm/headless'
const { Terminal } = xterm

test('pairing does not depend on browser globals and only native code handles credentials', async (t) => {
  const pin = 'a'.repeat(64),
    code = 'b'.repeat(32)
  const link =
    'worky://pair#' +
    Buffer.from(JSON.stringify({ p: pin, c: code, l: ['192.168.0.1'], r: '' })).toString('base64url')
  const calls = []
  t.mock.method(globalThis, 'atob', () => {
    throw Error('missing on device')
  })
  const client = new Client({
    async pair(...params) {
      calls.push(params)
      return '직접 연결'
    },
    async request(body) {
      calls.push(JSON.parse(body))
      return { status: 200, body: '{}', route: 'Relay' }
    },
  })
  await assert.rejects(client.pair('wrong'))
  await client.pair(link)
  await new Sync().read(client, 'one')
  assert.deepEqual(calls, [
    ['worky:' + pin + '|192.168.0.1|', code],
    { id: 'one', op: 'sync', revision: -1, refresh: false },
  ])
  assert.equal(client.route, 'Relay')
})
test('revocation invalidates in-flight responses and prevents new requests', async () => {
  let finish,
    revoked = 0
  const client = new Client({
    request: async (body) =>
      JSON.parse(body).op === 'sync' ? new Promise((r) => (finish = r)) : { status: 401 },
  })
  client.revoked = () => revoked++
  const pending = client.api('sync')
  await assert.rejects(client.api('files'))
  finish({ status: 200, body: '{}' })
  await assert.rejects(pending)
  await assert.rejects(client.api('status'))
  assert.equal(revoked, 1)
})
test('a late 401 from a disconnected phone cannot revoke a new registration', async () => {
  const response = Promise.withResolvers()
  const bridge = {
    request: async () => response.promise,
    clear: async () => {},
    pair: async () => 'direct',
  }
  const previous = new Client(bridge)
  previous.revoked = assert.fail
  const stale = previous.api('sync')
  await previous.disconnect(true)
  const current = new Client(bridge)
  await current.pair('https://example.org', 'test')
  response.resolve({ status: 401, body: '{}' })
  await assert.rejects(stale, /이전 연결/)
  assert.equal(current.closed, false)
  assert.equal(current.route, 'direct')
})
test('switching threads invalidates stale sync, including an older late error', async () => {
  const work = [],
    client = { api: (op, params) => new Promise((resolve, reject) => work.push({ params, resolve, reject })) }
  const sync = new Sync()
  const previous = sync.read(client, 'A', true),
    latest = sync.read(client, 'B', true)
  work[1].resolve({ instance: 'x', revision: 2, active: { id: 'B' } })
  assert.equal((await latest).state.active.id, 'B')
  work[0].reject(Error('stale'))
  assert.equal(await previous, undefined)
  const same = sync.read(client, 'B')
  assert.equal(work[2].params.revision, 2)
  work[2].resolve({ same: true, watch: 'next' })
  assert.equal((await same).state.active.id, 'B')
  const changed = sync.read(client, 'A')
  assert.equal(work[3].params.revision, -1)
  sync.invalidate()
  work[3].resolve({ revision: 1 })
  assert.equal(await changed, undefined)
})
test('offline send retries with one native request ID and preserves later edits', async () => {
  const d = draft(),
    session = {
      busy: true,
      runId: 'turn',
      ready: true,
      models: [{ id: 'x', efforts: ['low'] }],
      model: 'x',
      effort: 'low',
    }
  d.text = 'first'
  syncDraft(d, session)
  let issued = 0
  const send = () =>
    sendDraft(
      d,
      session,
      async (p) => {
        assert.equal(p.mode, 'queue')
        assert.equal(p.runId, 'turn')
        assert.equal(p.effort, 'low')
        throw Error('connection')
      },
      () => String(++issued),
    )
  await assert.rejects(send())
  await assert.rejects(send())
  assert.equal(issued, 1)
  d.text = 'second'
  syncDraft(d, { ...session, accepted: ['1'] })
  assert.equal(d.text, 'second')
})
test('terminal renders Korean and only answers queries newer than attach', async () => {
  const term = new Terminal({ cols: 80, rows: 24, allowProposedApi: true })
  const offsets = [1],
    replies = []
  queryReplies(term, offsets, 1, (r) => replies.push(...r))
  const write = (text) => new Promise((resolve) => term.write(text, resolve))
  await write('테스트\x1b[6n')
  assert.equal(replies.length, 0)
  offsets[0] = 10
  await write('\x1b[6n')
  assert.equal(term.buffer.active.getLine(0).translateToString(true), '테스트')
  assert.equal(replies[0].offset, 10)
  term.dispose()
})
