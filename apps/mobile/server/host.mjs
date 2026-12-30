import http from 'node:http'
import https from 'node:https'
import { devices as registry } from './devices.mjs'
import { createHash, randomUUID } from 'node:crypto'
import { homedir, hostname } from 'node:os'
import { readFileSync, writeFileSync, renameSync, existsSync, mkdirSync, realpathSync } from 'node:fs'
import { pathToFileURL } from 'node:url'
import path from 'node:path'
import { Session } from './session.mjs'
import { providers } from './providers.mjs'
import { browse, changes, diff, worktrees } from './files.mjs'
import { Terminals } from './worky.mjs'
import { Companion } from './companion.mjs'
import { Workspace } from './workspace.mjs'

export async function bridge(roots, dir = path.join(homedir(), '.worky-mobile'), options = {}) {
  roots = roots.map((p) => realpathSync(p))
  let trees = await worktrees(roots)
  if (!trees.length) throw Error('Git 작업 폴더를 확인하세요.')
  mkdirSync(dir, { recursive: true, mode: 0o700 })
  const cache = path.join(dir, createHash('sha256').update(JSON.stringify(roots)).digest('hex') + '.json')
  const history = existsSync(cache) ? JSON.parse(readFileSync(cache, 'utf8')) : []
  const sessions = new Map()
  const instance = randomUUID()
  let revision = 0,
    closed = false,
    timer
  function persist() {
    clearTimeout(timer)
    timer = null
    const saved = history
      .filter((s) => !sessions.has(s.id))
      .concat([...sessions.values()].map((s) => s.snapshot()))
    try {
      writeFileSync(cache + '.tmp', JSON.stringify(saved), { mode: 0o600 })
      renameSync(cache + '.tmp', cache)
      options.onSaveError?.('')
    } catch (error) {
      const message = '모바일 대화 기록 저장 실패 (' + (error.code || 'IO') + ')'
      if (options.onSaveError) options.onSaveError(message)
      else console.error(message)
      if (!closed) timer = setTimeout(persist, 5000).unref()
    }
  }
  function touch() {
    if (closed) return
    revision++
    if (!timer) timer = setTimeout(persist, 800)
  }
  const valid = (cwd) => trees.some((t) => t.cwd === cwd)
  function restore() {
    for (const s of history)
      if (!sessions.has(s.id) && valid(s.cwd)) sessions.set(s.id, new Session(s, touch))
  }
  restore()
  const term = new Terminals(
    process.env.WORKY_WS || 'ws://127.0.0.1:7433/v1/ws',
    process.env.WORKY_TOKEN_FILE,
  )
  const workspace = new Workspace(term, () => { revision++ })
  const desktop = new Companion(workspace, () => trees, () => { revision++ })
  function counts() {
    const all = [...sessions.values()].filter((s) => valid(s.cwd))
    const pc = desktop.list()
    return {
      running: pc.filter(s => s.busy||s.monitorPending).length + all.filter((s) => s.busy).length,
      waiting: pc.filter(s => s.waiting).length + all.filter((s) => s.pending.length).length,
      revision,
    }
  }
  async function route(b, device, registered) {
    switch (b.op) {
      case 'status':
        await desktop.refresh()
        return counts()
      case 'sync': {
        workspace.metadata(b.refresh)
        if (b.refresh) {
          trees = await worktrees(roots)
          restore()
          revision++
        }
        const pc = await desktop.sync(device, b.id, b.answering, registered)
        if (!registered()) return {}
        const active = sessions.get(b.id)
        const routes = options.routes?.()
        const watch = valid(b.watch) ? workspace.watch(b.watch) : null
        if (b.revision === revision && b.instance === instance) return { same: true, routes, watch }
        return {
          instance,
          routes,
          host: hostname(),
          trees: workspace.describe(trees),
          watch,
          pty: term.enabled,
          revision,
          features: desktop.features(),
          list: [...sessions.values()].filter((x) => valid(x.cwd)).map((x) => x.view(false)).concat(desktop.list()),
          active: pc || (active && valid(active.cwd) ? active.view() : null),
        }
      }
      case 'pcCreate': return desktop.create(b)
      case 'accounts': return { accounts: await desktop.accounts() }
      case 'usage':
        await desktop.account(b.account)
        return desktop.rpc('account.usage', {accountId:b.account})
      case 'create': {
        if (!valid(b.cwd) || !Object.hasOwn(providers, b.agent))
          throw Error('프로젝트와 에이전트를 확인하세요.')
        const next = new Session({ cwd: b.cwd, agent: b.agent }, touch)
        await next.connect()
        if (closed || !valid(next.cwd)) {
          next.driver?.close()
          throw Error('작업 폴더 연결이 종료됐어요.')
        }
        sessions.set(next.id, next)
        touch()
        return next.view()
      }
      case 'termPoll':
        return term.poll(b, device)
      case 'termRestart':
        return term.restart(b.viewId, device)
      case 'gitResult':
        return workspace.result(b.job, device)
    }
    if (typeof b.id === 'string' && b.id.startsWith('pc:')) return desktop.act(b)
    const s = sessions.get(b.id)
    const cwd = s?.cwd ?? b.cwd
    if (!valid(cwd)) throw Error('등록되지 않은 작업 폴더입니다.')
    switch (b.op) {
      case 'board': case 'teamAction': case 'runDetail': case 'runAnswer': case 'retryTask': return desktop.board(b)
      case 'gitStatus':
        return workspace.overview(cwd)
      case 'gitPatch':
        return workspace.patch(cwd, b, await workspace.status(cwd))
      case 'gitAction':
        return workspace.start(cwd, b, device)
      case 'files':
        return browse(cwd, b.path || '')
      case 'changes':
        return changes(cwd)
      case 'diff':
        return diff(cwd, b.path)
      case 'terminal':
        return term.open(cwd, b.sessionId, device)
    }
    if (!s) throw Error('대화를 찾을 수 없습니다.')
    switch (b.op) {
      case 'connect':
        await s.connect()
        if (closed) s.driver?.close()
        break
      case 'choose':
        if (!s.driver?.choose) throw Error('이 대화에서 모델을 변경할 수 없어요.')
        await s.driver.choose(b.model)
        break
      case 'send':
        await s.send(b)
        break
      case 'stop':
        await s.stop(b.runId)
        break
      case 'resumeQueue':
        await s.resumeQueue(b.key)
        break
      case 'cancel':
        s.cancel(b.key)
        break
      case 'answer':
        s.answer(b)
        break
      default:
        throw Error('알 수 없는 요청')
    }
    return s.view()
  }

  const devices = options.devices || registry()
  const handle = async (req, res) => {
    const json = (value, status = 200) => {
      res.writeHead(status, { 'Content-Type': 'application/json;charset=utf-8' })
      res.end(JSON.stringify(value))
    }
    res.setHeader('X-Content-Type-Options', 'nosniff')
    res.setHeader('Cache-Control', 'no-store')
    res.setHeader(
      'Content-Security-Policy',
      "default-src 'self'; frame-ancestors 'none'; object-src 'none'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; base-uri 'none'",
    )
    try {
      if (req.method !== 'POST') return json({}, 404)
      if (req.url !== '/api' || req.headers['content-type'] !== 'application/json')
        return json({}, 400)
      const token = req.headers.authorization?.replace(/^Bearer /, '')
      const pair = devices.valid(token)
      if (!pair && !devices.identify(token))
        return json({ error: '인증이 만료됐어요. PC에서 새 연결 코드를 발급하세요.' }, 401)
      const chunks = []
      let size = 0
      for await (const chunk of req) {
        size += chunk.length
        if (size > 6500000) return json({}, 413)
        chunks.push(chunk)
      }
      const b = JSON.parse(Buffer.concat(chunks).toString('utf8'))
      if (pair) {
        if (b.op !== 'pair' || !devices.valid(token)) return json({}, 403)
        const key = devices.register(token, b.model)
        return json({ key, host: hostname() })
      }
      const device = devices.identify(token)
      if (!device) return json({}, 401)
      if (b.op === 'forget') {
        revoke(device)
        return json({})
      }
      const result = await route(b, device, () => devices.identify(token) === device)
      if (!devices.identify(token)) {
        // The PC can revoke the phone while terminal.attach is still in flight.
        if (b.op === 'terminal' && result.id) term.close(result.id)
        return json({}, 401)
      }
      json(result)
    } catch (err) {
      json({ error: err.message }, 400)
    }
  }
  const server = options.tls ? https.createServer(options.tls, handle) : http.createServer(handle)
  const revoke = (device) => {
    devices.revoke(device)
    term.detachDevice(device)
    desktop.focus(device)
  }
  server.on('close', () => {
    closed = true
    devices.cancel()
    term.dispose()
    desktop.dispose()
    workspace.dispose()
    // Record interrupted work before removing the in-memory queue.
    if (timer) persist()
    for (const s of sessions.values()) {
      s.queue = []
      s.driver?.close()
    }
  })
  return { server, issue: devices.issue, revoke }
}
if (
  !process.env.WORKY_DESKTOP_CHILD &&
  process.argv[1] &&
  import.meta.url === pathToFileURL(process.argv[1]).href
) {
  const { server, issue, revoke } = await bridge(
    process.argv.length > 2 ? process.argv.slice(2) : [process.cwd()],
  )
  const show = () => console.log('Worky · 일회용 연결 코드 (5분)  ' + issue())
  server.listen(7463, '127.0.0.1', () => {
    console.log('http://127.0.0.1:7463 · 승인된 기기는 이 PC에서 코드를 실행할 수 있습니다.')
    console.log('Enter = 새 연결 코드 / revoke = 모든 기기 연결 해제 / Ctrl+C = 종료')
    show()
    if (process.stdin.isTTY)
      process.stdin.on('data', (line) => (line.toString().trim() === 'revoke' ? revoke() : show()))
  })
  process.once('SIGINT', () => {
    server.close(() => process.exit())
    server.closeAllConnections()
  })
}
