import test from 'node:test'
import assert from 'node:assert/strict'
import { once } from 'node:events'
import { readFileSync, mkdtempSync, rmSync, mkdirSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import https from 'node:https'
import net from 'node:net'
import { randomBytes } from 'node:crypto'
import { setTimeout as wait } from 'node:timers/promises'
import selfsigned from 'selfsigned'
import { controller } from '../server/desktop.mjs'
import { relay, forward } from '../server/relay.mjs'
import { devices } from '../server/devices.mjs'
import { decodeLink } from '../expo/src/core/pairing.mjs'

const loop = '127.0.0.1'
async function listen(server) {
  server.listen(0, loop)
  await once(server, 'listening')
  return server.address().port
}
async function pc(t) {
  const dir = mkdtempSync(join(tmpdir(), 'worky-pair-'))
  const temp = net.createServer()
  const port = await listen(temp)
  temp.close()
  const start = () => controller(dir, port, loop, () => ['192.168.1.3'])
  const host = start()
  t.after(async () => {
    await host.stop()
    rmSync(dir, { recursive: true, force: true })
  })
  await host.command({ op: 'enable', roots: [resolve('.')] })
  const { cert } = JSON.parse(readFileSync(join(dir, 'identity.json')))
  const request = (token, op, dest = port) =>
    new Promise((ok, fail) => {
      const req = https.request(
        {
          hostname: loop,
          port: dest,
          servername: 'worky.local',
          ca: cert,
          method: 'POST',
          path: '/api',
          agent: false,
          headers: { 'content-type': 'application/json', authorization: 'Bearer ' + token },
        },
        (res) => {
          let text = ''
          res.on('data', (data) => (text += data))
          res.on('end', () => ok({ status: res.statusCode, ...JSON.parse(text) }))
        },
      )
      req.on('error', fail)
      req.setTimeout(6000, () => req.destroy(Error('timeout')))
      req.end(JSON.stringify({ op, model: 'Galaxy test' }))
    })
  return { dir, host, port, start, request }
}

test('offers expire, cancel and rotate, malformed links fail', () => {
  const store = devices()
  const first = store.issue()
  const next = store.issue()
  assert.throws(() => store.register(first))
  store.cancel()
  assert.throws(() => store.register(next))
  const old = Date.now
  const expired = store.issue()
  try {
    Date.now = () => old() + 300001
    assert.throws(() => store.register(expired))
  } finally {
    Date.now = old
  }
  for (const value of ['', 'https://worky.example', 'worky://pair#e30', 'worky://pair#!!!'])
    assert.throws(() => decodeLink(value))
})

test('pairing rejects malformed field types and impossible IPv4 addresses', () => {
  const good = { p: '1'.repeat(64), c: '2'.repeat(32), r: '', l: ['10.0.0.1'] }
  for (const invalid of [{ p: [good.p] }, { c: [good.c] }, { l: ['999.0.0.1'] }]) {
    const link = Buffer.from(JSON.stringify({ ...good, ...invalid })).toString('base64url')
    assert.throws(() => decodeLink('worky://pair#' + link), /연결 링크/)
  }
})
test('failed writes keep the previous relay and leave an unregistered offer usable', async (t) => {
  const dir = mkdtempSync(join(tmpdir(), 'worky-settings-'))
  t.after(() => rmSync(dir, { recursive: true, force: true }))
  const host = controller(dir)
  mkdirSync(join(dir, 'settings.json.tmp'))
  await assert.rejects(host.command({ op: 'relay', relay: 'relay.example.org', secret: 'a'.repeat(64) }))
  assert.equal((await host.command({ op: 'status' })).relay, '')
  const file = join(dir, 'devices.json')
  const store = devices(file)
  const code = store.issue()
  mkdirSync(file + '.tmp')
  assert.throws(() => store.register(code))
  assert.equal(store.valid(code), true)
  rmSync(file + '.tmp', { recursive: true })
  assert.ok(store.identify(store.register(code)))
  assert.throws(() => store.register(code))
})
test('failed listen releases the terminal sweep timer', async (t) => {
  const { dir, port } = await pc(t)
  const second = controller(dir, port, loop)
  t.after(() => second.stop())
  const clear = t.mock.method(globalThis, 'clearInterval')
  await assert.rejects(second.command({ op: 'enable', roots: [resolve('.')] }), { code: 'EADDRINUSE' })
  await wait(10)
  assert.ok(clear.mock.callCount() > 0)
})
test('QR, single-use pair, persistence, individual revocation and forget', async (t) => {
  const { dir, host, start, request } = await pc(t)
  const { offer } = await host.command({ op: 'issue' })
  assert.match(offer.qr, /^data:image\/png;base64,/)
  const { address, code } = decodeLink(offer.link)
  assert.match(address, /^worky:[a-f0-9]{64}\|192.168.1.3\|$/)
  assert.ok(!address.includes(code))
  const [a, b] = await Promise.all([request(code, 'pair'), request(code, 'pair')])
  assert.equal([a, b].filter((r) => r.status === 200).length, 1)
  const key = a.key || b.key
  assert.ok(key)
  assert.equal((await host.command({ op: 'status' })).offer, null)
  assert.ok(!readFileSync(join(dir, 'devices.json'), 'utf8').includes(key))
  const second = decodeLink((await host.command({ op: 'issue' })).offer.link)
  const other = await request(second.code, 'pair')
  await host.stop()
  const restarted = start()
  t.after(() => restarted.stop())
  try {
    const state = await restarted.command({ op: 'restore' })
    assert.equal(state.devices.length, 2)
    assert.equal((await request(key, 'sync')).host, state.host)
    await restarted.command({ op: 'revoke', id: state.devices[0].id })
    assert.equal((await request(key, 'sync')).status, 401)
    assert.equal((await request(other.key, 'status')).status, 200)
    await request(other.key, 'forget')
    assert.equal((await request(other.key, 'status')).status, 401)
    assert.equal((await restarted.command({ op: 'disable' })).enabled, false)
  } finally {
    await restarted.stop()
  }
})

test(
  'outbound relay transports pinned HTTPS and rejects invalid host credentials',
  { timeout: 18000 },
  async (t) => {
    const { host, port, request } = await pc(t)
    const secret = randomBytes(32).toString('hex')
    const id = await selfsigned.generate([{ name: 'commonName', value: 'localhost' }], {
      keySize: 2048,
      algorithm: 'sha256',
      extensions: [{ name: 'subjectAltName', altNames: [{ type: 2, value: 'localhost' }] }],
    })
    const { control, publicPort } = relay({ secret, key: id.private, cert: id.cert })
    const remote = await listen(publicPort)
    const options = { port: await listen(control), ca: id.cert, host: 'localhost', secret }
    const bad = forward({ ...options, secret: '0'.repeat(64) }, port)
    t.after(() => {
      bad.close()
      control.close()
      publicPort.close()
    })
    await wait(350)
    assert.equal(bad.online, false)
    await assert.rejects(request('invalid', 'status', remote))
    bad.close()
    const tunnel = forward(options, port)
    t.after(() => tunnel.close())
    for (let n = 0; n < 60 && !tunnel.online; n++) await wait(80)
    assert.equal(tunnel.online, true)
    const { code } = decodeLink((await host.command({ op: 'issue' })).offer.link)
    const { key } = await request(code, 'pair', remote)
    assert.ok(key)
    assert.equal((await request(key, 'sync')).status, 200)
    assert.equal((await request(key, 'sync', remote)).status, 200)
    tunnel.close()
    assert.equal((await request(key, 'forget')).status, 200)
  },
)
