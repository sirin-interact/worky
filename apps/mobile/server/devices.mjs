import { createHash, randomBytes, randomUUID } from 'node:crypto'
import { existsSync, readFileSync, writeFileSync, renameSync } from 'node:fs'

export function read(file, fallback) {
  return file && existsSync(file) ? JSON.parse(readFileSync(file, 'utf8')) : fallback
}

export function save(file, value) {
  if (!file) return
  const tmp = file + '.tmp'
  writeFileSync(tmp, JSON.stringify(value), { mode: 0o600 })
  renameSync(tmp, file)
}

const digest = (token) =>
  createHash('sha256')
    .update(token || '')
    .digest('hex')

// Only the phone keeps the bearer token. Pairing offers never go to disk.
export function devices(file) {
  let entries = read(file, [])
  let offer
  const seen = new Map()
  function revoke(id) {
    const next = entries.filter((d) => id && d.id !== id)
    save(file, next)
    entries = next
    if (!id) offer = undefined
  }
  function valid(code) {
    return offer && offer.code === code && Date.now() < offer.expires
  }
  return {
    issue() {
      offer = { code: randomBytes(16).toString('hex'), expires: Date.now() + 300000 }
      return offer.code
    },
    get expires() {
      return offer?.expires || 0
    },
    cancel() {
      offer = undefined
    },
    valid,
    register(code, model) {
      if (!valid(code)) throw Error('연결 링크가 만료됐어요.')
      const key = randomBytes(32).toString('hex')
      const name = String(model || 'Worky Mobile')
        .trim()
        .slice(0, 60)
      const next = [...entries, { id: randomUUID(), name, hash: digest(key), created: Date.now() }]
      save(file, next)
      offer = undefined
      entries = next
      return key
    },
    identify(token) {
      const hash = digest(token)
      const id = entries.find((d) => d.hash === hash)?.id
      if (id) seen.set(id, Date.now())
      return id
    },
    list: () => entries.map(({ id, name, created }) => ({ id, name, created, seen: seen.get(id) })),
    revoke,
  }
}
