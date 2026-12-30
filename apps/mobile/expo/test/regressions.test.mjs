import assert from 'node:assert/strict'
import test from 'node:test'
import { Activity } from '../src/activity.ts'
import { Sync, Client, ApiError } from '../src/protocol.ts'
import { sourceRows, quote } from '../src/lines.ts'
import { visibleLines, fitsInput } from '../src/terminalInput.ts'
import { followJob } from '../src/jobs.ts'

function activity() {
  const calls = []
  const bridge = {
    report: async (...args) => calls.push(args),
    stopMonitoring: async () => calls.push('stop'),
  }
  const monitor = new Activity(new Client(bridge), assert.fail)
  return { calls, monitor }
}
const idle = { id: 'A', version: 0, busy: false, waiting: 0 }
const running = { ...idle, version: 1, busy: true }
test('accepted send reports before the next sync even if the phone was put away', async () => {
  const { calls, monitor } = activity()
  monitor.configure(true)
  await monitor.synced({ instance: 'pc', list: [idle] })
  await monitor.sent(running, 'pc')
  assert.deepEqual(calls, [
    [0, 0, true],
    [1, 0, true],
  ])
  await monitor.synced({ instance: 'pc', list: [{ ...idle, version: 2 }] })
  await monitor.sent(running, 'pc')
  await monitor.sent({ ...running, version: 5 }, 'old')
  assert.deepEqual(calls, [
    [0, 0, true],
    [1, 0, true],
    [0, 0, true],
  ])
})
test('resume and offline time cannot renew old counts; successful unchanged sync can', async (t) => {
  t.mock.timers.enable({ apis: ['Date'], now: 10 })
  const { calls, monitor } = activity()
  monitor.configure(true)
  const data = { list: [running] }
  await monitor.synced(data)
  monitor.resume()
  t.mock.timers.tick(120000)
  assert.deepEqual(calls, [[1, 0, true]])
  await monitor.synced(data)
  await monitor.synced(data)
  t.mock.timers.tick(61000)
  await monitor.synced(data)
  assert.equal(calls.length, 3)
})
test('turning notifications off needs no connection or initial status', async () => {
  const { calls, monitor } = activity()
  monitor.configure(true)
  await monitor.configure(false)
  assert.deepEqual(calls, ['stop'])
})
test('route updates survive unchanged sync, ignore late replies and unrelated calls', async () => {
  const requests = []
  const client = new Client({ request: () => new Promise((resolve) => requests.push(resolve)) })
  const sync = new Sync()
  const reply = (n, route, data = { same: true }) =>
    requests[n]({ status: 200, route, body: JSON.stringify(data) })
  const initial = sync.read(client, 'A', true)
  reply(0, 'direct', { instance: 'PC', revision: 4, list: [] })
  const { state } = await initial
  const first = sync.read(client, 'A')
  reply(1, 'relay')
  const next = await first
  assert.equal(next.state, state)
  assert.equal(next.route, 'relay')
  const late = sync.read(client, 'A')
  const latest = sync.read(client, 'A', true)
  assert.equal(requests.length, 3)
  reply(2, 'relay')
  assert.equal(await late, undefined)
  reply(3, 'direct', { instance: 'PC', revision: 5, list: [] })
  await latest
  const files = client.api('files')
  reply(4, 'relay', {})
  await files
  assert.equal(client.route, 'direct')
})
test('transient Git failures resume only the existing job; expiry ends the loop', async () => {
  const calls = [],
    delays = []
  const client = {
    api: async (op, params) => {
      calls.push([op, params.job])
      if (calls.length < 3) throw Error('offline')
      return { done: calls.length === 4 }
    },
  }
  assert.deepEqual(await followJob(client, 'job', async (ms) => delays.push(ms)), { done: true })
  assert.deepEqual(calls, Array(4).fill(['gitResult', 'job']))
  assert.deepEqual(delays, [900, 1800, 900])
  await assert.rejects(
    followJob(
      {
        api: async () => {
          throw new ApiError('expired', 400)
        },
      },
      'old',
      assert.fail,
    ),
    /expired/,
  )
})
test('terminal matches the server UTF-8 byte limit with Korean and surrogate pairs', () => {
  for (const s of [
    'a'.repeat(65536),
    '한'.repeat(21845) + 'a',
    '💬'.repeat(16384),
    '한'.repeat(21846),
    'a'.repeat(65534) + '\ud800',
  ]) {
    assert.equal(fitsInput(s), Buffer.byteLength(s) <= 65536)
  }
})
test('quote hunk positions for additions, removals, context and multiple hunks', () => {
  const rows = sourceRows(
    'diff --git a/x b/x\n@@ -84,3 +84,4 @@\n context\n+  if (e.isComposing) return\n-old\n+new\n@@ -180 +182 @@\n last',
    true,
  )
  assert.equal(rows[0].number, undefined)
  assert.equal(rows[1].number, undefined)
  assert.equal(quote(rows[3], true), ':85\n>   if (e.isComposing) return')
  assert.equal(quote(rows[4], true), ':85 (변경 전)\n> old')
  assert.equal(quote(rows[5], true), ':86\n> new')
  assert.equal(quote(rows[7], true), ':182\n> last')
  assert.equal(quote(sourceRows('a\n+b', false)[1], false), ':2\n> +b')
})

test('blank context consumes a line but the final newline does not', () => {
  const rows = sourceRows('@@ -20,2 +20,2 @@\n\n-old\n+new\n', true)
  assert.deepEqual(
    rows.map((x) => x.number),
    [undefined, 20, 21, 21, undefined],
  )
})
test('native monitoring is prepared only for opted-in sends', async () => {
  const ops = []
  const reply = { status: 200, body: '{}' }
  const client = new Client({
    request: async () => {
      ops.push('standard')
      return reply
    },
    requestMonitored: async () => {
      ops.push('monitored')
      return reply
    },
    stopMonitoring: async () => {},
  })
  const monitor = new Activity(client, assert.fail)
  monitor.configure(true)
  await client.api('send')
  await client.api('resumeQueue')
  await client.api('sync')
  await monitor.configure(false)
  await client.api('send')
  assert.deepEqual(ops, ['monitored', 'monitored', 'standard', 'standard'])
})
test('native send baseline counts other active sessions but never double counts a queued turn', async () => {
  const counts = []
  const client = new Client({
    report: async () => {},
    requestMonitored: async (body, expected) => {
      counts.push([JSON.parse(body).id, expected])
      return { status: 200, body: '{}' }
    },
  })
  const monitor = new Activity(client, assert.fail)
  monitor.configure(true)
  await monitor.synced({ list: [running, { ...idle, id: 'B' }] })
  await client.api('send', { id: 'A' })
  await client.api('send', { id: 'B' })
  assert.deepEqual(counts, [
    ['A', 1],
    ['B', 2],
  ])
})
test('terminal omits unused trailing screen rows but preserves output and cursor', () => {
  const buffer = {
    length: 28,
    cursorY: 0,
    baseY: 0,
    getLine: (i) => ({ translateToString: () => (i === 0 ? '$' : '') }),
  }
  assert.deepEqual(visibleLines(buffer), ['$'])
  buffer.cursorY = 3
  assert.equal(visibleLines(buffer).length, 4)
})
