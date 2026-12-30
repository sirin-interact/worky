// One installation forwards a single desktop. The phone speaks HTTPS to the
// desktop through this byte pipe. No device tokens or desktop keys on the relay.
import net from 'node:net'
import tls from 'node:tls'
import { timingSafeEqual } from 'node:crypto'
import { readFileSync } from 'node:fs'
import { pathToFileURL } from 'node:url'

function connect(a, b) {
  for (const [socket, peer] of [
    [a, b],
    [b, a],
  ]) {
    socket.setTimeout(100000, () => socket.destroy())
    socket.on('error', () => socket.destroy())
    socket.once('close', () => peer.destroy())
    socket.pipe(peer)
  }
}

export function relay({ key, cert, secret }) {
  if (!/^[a-f0-9]{64}$/.test(secret || '')) throw Error('Set WORKY_RELAY_SECRET to 32 random bytes in hex')
  const ready = new Set()
  const control = tls.createServer({ key, cert, minVersion: 'TLSv1.2', handshakeTimeout: 8000 }, (socket) => {
    socket.on('error', () => socket.destroy())
    socket.setTimeout(8000, () => socket.destroy())
    function auth() {
      const bytes = socket.read(64)
      if (!bytes) return
      socket.off('readable', auth)
      // read(n) can return a short buffer at EOF.
      if (bytes.length !== 64 || !timingSafeEqual(bytes, Buffer.from(secret)) || ready.size >= 12)
        return socket.destroy()
      socket.setTimeout(60000)
      ready.add(socket)
      socket.once('close', () => ready.delete(socket))
      socket.write('R')
    }
    socket.on('readable', auth)
  })
  const publicPort = net.createServer({ pauseOnConnect: true }, (phone) => {
    const host = ready.values().next().value
    if (!host) return phone.destroy()
    ready.delete(host)
    host.write('C')
    connect(phone, host)
    host.resume()
  })
  control.maxConnections = 96
  publicPort.maxConnections = 48
  return { control, publicPort }
}

// Keep a few outbound sockets ready so the PC does not need port forwarding.
// R = authenticated, C = a client arrived, subsequent bytes are opaque TLS.
export function forward({ host, port = 7466, secret, ca }, localPort) {
  const all = new Set(),
    ready = new Set()
  let stopped = false
  function open() {
    if (stopped) return
    if (all.size >= 36) return setTimeout(open, 2000).unref()
    const socket = tls.connect({ host, port, servername: host, ca, minVersion: 'TLSv1.2' }, () =>
      socket.write(secret),
    )
    let assigned = false
    all.add(socket)
    socket.setTimeout(10000, () => socket.destroy())
    socket.on('error', () => socket.destroy())
    socket.once('close', () => {
      all.delete(socket)
      ready.delete(socket)
      if (!assigned && !stopped) setTimeout(open, 3000).unref()
    })
    function onData() {
      for (;;) {
        const byte = socket.read(1)
        if (!byte) return
        if (!ready.has(socket)) {
          if (String(byte) !== 'R') return socket.destroy()
          ready.add(socket)
          socket.setTimeout(45000)
          continue
        }
        if (String(byte) !== 'C') return socket.destroy()
        socket.off('readable', onData)
        ready.delete(socket)
        assigned = true
        open()
        connect(socket, net.connect(localPort, '127.0.0.1'))
        socket.resume()
        return
      }
    }
    socket.on('readable', onData)
  }
  for (let i = 0; i < 5; i++) setTimeout(open, i * 180).unref()
  return {
    get online() {
      return ready.size > 0
    },
    close() {
      stopped = true
      for (const s of all) s.destroy()
    },
  }
}

if (
  !process.env.WORKY_DESKTOP_CHILD &&
  process.argv[1] &&
  import.meta.url === pathToFileURL(process.argv[1]).href
) {
  const { control, publicPort } = relay({
    cert: readFileSync(process.env.WORKY_RELAY_CERT),
    key: readFileSync(process.env.WORKY_RELAY_KEY),
    secret: process.env.WORKY_RELAY_SECRET,
  })
  control.listen(7466)
  publicPort.listen(7465)
}
