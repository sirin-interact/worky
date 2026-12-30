import { networkInterfaces, homedir, hostname } from 'node:os'
import { join, isAbsolute } from 'node:path'
import { mkdirSync } from 'node:fs'
import { once } from 'node:events'
import { createInterface } from 'node:readline'
import { X509Certificate, createHash } from 'node:crypto'
import selfsigned from 'selfsigned'
import QRCode from 'qrcode'
import { devices, read, save } from './devices.mjs'
import { bridge } from './host.mjs'
import { forward } from './relay.mjs'

const localIP = /^(10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.|100\.(6[4-9]|[7-9]\d|1[01]\d|12[0-7])\.)/
export function lan() {
  return [
    ...new Set(
      Object.values(networkInterfaces())
        .flat()
        .filter((a) => !a.internal && a.family === 'IPv4' && localIP.test(a.address))
        .map((a) => a.address),
    ),
  ]
    .sort((a, b) => Number(a.startsWith('100.')) - Number(b.startsWith('100.')))
    .slice(0, 6)
}

async function identity(file) {
  let pair = read(file)
  if (!pair) {
    const { cert, private: key } = await selfsigned.generate([{ name: 'commonName', value: 'worky.local' }], {
      keySize: 2048,
      algorithm: 'sha256',
      notAfterDate: new Date(Date.now() + 5 * 365 * 86400000),
      extensions: [{ name: 'subjectAltName', altNames: [{ type: 2, value: 'worky.local' }] }],
    })
    pair = { cert, key }
    save(file, pair)
  }
  return pair
}

// Only the desktop child process accepts these management operations, over stdin.
export function controller(dir, port = 7464, bind = '0.0.0.0', addresses = lan) {
  mkdirSync(dir, { recursive: true, mode: 0o700 })
  const file = join(dir, 'settings.json')
  const registry = devices(join(dir, 'devices.json'))
  let settings = read(file, { enabled: false, roots: [], relay: '' })
  let server, tunnel, pin, offer, startupError, saveError, revoke = registry.revoke
  function status() {
    return {
      enabled: !!server,
      roots: settings.roots,
      relay: settings.relay,
      online: !!tunnel?.online,
      host: hostname(),
      lan: addresses(),
      devices: registry.list(),
      error: startupError || saveError,
      offer: registry.expires > Date.now() ? offer : null,
    }
  }
  async function stop() {
    tunnel?.close()
    tunnel = null
    registry.cancel()
    if (!server) return
    const closing = once(server, 'close')
    server.close()
    server.closeAllConnections()
    server = null
    revoke = registry.revoke
    await closing
  }
  function setRelay() {
    tunnel?.close()
    tunnel = settings.relay ? forward({ host: settings.relay, secret: settings.secret }, port) : null
    registry.cancel()
  }
  async function start() {
    const tls = await identity(join(dir, 'identity.json'))
    pin = createHash('sha256').update(new X509Certificate(tls.cert).raw).digest('hex')
    const host = await bridge(settings.roots, dir, {
      tls,
      devices: registry,
      onSaveError: (message) => { saveError = message },
      routes: () => ({ l: addresses(), r: settings.relay }),
    })
    host.server.prependListener('connection', (socket) => {
      const ip = socket.remoteAddress
      if (ip !== '127.0.0.1' && !localIP.test(ip)) socket.destroy()
    })
    host.server.maxConnections = 64
    try {
      host.server.listen(port, bind)
      await once(host.server, 'listening')
    } catch (error) {
      // bridge() owns a terminal sweep timer even before the first connection.
      host.server.close()
      throw error
    }
    server = host.server
    revoke = host.revoke
    setRelay()
  }
  async function command({ op, roots, relay, secret, id }) {
    switch (op) {
      case 'status':
        break
      case 'restore':
        if (settings.enabled && !server) {
          try {
            await start()
          } catch (e) {
            startupError = e.message
          }
        }
        break
      case 'enable':
        if (server) throw Error('먼저 연결을 꺼 주세요.')
        if (!Array.isArray(roots) || !roots.length || !roots.every((p) => isAbsolute(p)))
          throw Error('로컬 프로젝트를 선택하세요.')
        const previous = settings
        settings = { ...settings, roots, enabled: true }
        try {
          await start()
          save(file, settings)
          startupError = ''
        } catch (e) {
          await stop()
          settings = previous
          throw e
        }
        break
      case 'disable':
        await stop()
        settings.enabled = false
        save(file, settings)
        startupError = ''
        break
      case 'relay':
        relay = relay.trim().toLowerCase()
        if (
          relay &&
          (!/^(?=.{1,253}$)(?:[a-z0-9][a-z0-9-]{0,62}\.)+[a-z]{2,63}$/.test(relay) ||
            !/^[0-9a-f]{64}$/.test(secret))
        )
          throw Error('Relay 도메인과 64자리 등록 키를 확인하세요.')
        const next = { ...settings, relay, secret: relay ? secret : '' }
        save(file, next)
        settings = next
        if (server) setRelay()
        break
      case 'issue': {
        if (!server) throw Error('모바일 연결을 먼저 켜세요.')
        const l = addresses()
        if (!l.length && !tunnel?.online) throw Error('같은 Wi-Fi에 연결하거나 Relay를 설정하세요.')
        const c = registry.issue()
        const profile = { p: pin, l, r: settings.relay, c }
        const link = 'worky://pair#' + Buffer.from(JSON.stringify(profile)).toString('base64url')
        const qr = await QRCode.toDataURL(link, { width: 440, margin: 4, errorCorrectionLevel: 'M' })
        offer = { link, qr, expires: registry.expires }
        break
      }
      case 'cancel':
        registry.cancel()
        break
      case 'revoke':
        if (!id || !registry.list().some((d) => d.id === id)) throw Error('등록된 기기를 찾을 수 없습니다.')
        revoke(id)
        break
      default:
        throw Error('지원하지 않는 작업입니다.')
    }
    return status()
  }
  return { command, stop }
}

export async function serveCommands(pc, input, output) {
  // Leave stdin paused until the iterator can consume every line, including
  // the status request sent immediately after Rust starts this process.
  await pc.command({ op: 'restore' })
  const lines = createInterface({ input, crlfDelay: Infinity })
  for await (const line of lines) {
    try {
      output.write(JSON.stringify(await pc.command(JSON.parse(line))) + '\n')
    } catch (error) {
      output.write(JSON.stringify({ failure: error.message }) + '\n')
    }
  }
  await pc.stop()
}
if (process.env.WORKY_DESKTOP_CHILD === '1') {
  const pc = controller(join(homedir(), '.worky-mobile', 'desktop'))
  serveCommands(pc, process.stdin, process.stdout).then(() => process.exit(0), () => process.exit(1))
}
