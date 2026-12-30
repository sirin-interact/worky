import { createHash, randomUUID } from 'node:crypto'
import { lstat } from 'node:fs/promises'
import path from 'node:path'
import { connect } from './daemon.mjs'
import { git, relative } from './files.mjs'

const digest = (value) => createHash('sha256').update(JSON.stringify(value)).digest('hex')
const stale = () => Error('PC에서 변경된 내용이 있어요. 새로고침 후 다시 확인하세요.')
const kinds = ['stage', 'unstage', 'commit', 'discard', 'fetch', 'pull', 'push', 'switch']
const key = (cwd) => process.platform === 'win32' ? path.normalize(cwd).toLowerCase() : path.normalize(cwd)

// One authenticated local connection for metadata and Git. The phone can
// select a registered worktree but cannot supply arbitrary RPC names or paths.
export class Workspace {
  watches = new Map()
  titles = new Map()
  treeInfo = new Map()
  jobs = new Map()
  active = new Map()
  constructor(config, changed) {
    this.config = config
    this.changed = changed
    this.timer = setInterval(() => {
      const now = Date.now()
      for (const [cwd, item] of this.watches) {
        if (item.used + 12000 > now) continue
        this.watches.delete(cwd)
        if (item.watch != null) this.link?.then(({ ask }) => ask('git.unwatch', { watch: item.watch })).catch(() => {})
      }
      for (const [id, job] of this.jobs) if (job.ended && job.ended + 600000 < now) this.jobs.delete(id)
    }, 5000).unref()
  }
  dispose() {
    clearInterval(this.timer)
    this.closed = true
    this.link?.then(({ ws }) => ws.close()).catch(() => {})
  }
  async rpc(method, params, timeout = 45000) {
    if (this.closed) throw Error('PC 연결이 종료됐어요.')
    if (!this.link) {
      const reset = () => {
        if (this.link !== link) return
        this.link = null
        this.hello = null
        this.onDisconnect?.()
        this.loaded = false
        this.watches.clear()
        this.retryAt = Date.now() + 10000
      }
      const link = connect(this.config, (msg) => {
        if (this.link !== link) return
        this.onEvent?.(msg)
        if (msg.event === 'git.changed') {
          for (const item of this.watches.values())
            if (item.watch === msg.data.watch) item.version = randomUUID()
        }
        if (msg.event?.startsWith('project.')) this.metadata(true)
      }, reset)
      this.link = link
      link.catch(reset)
    }
    const { ask, hello } = await this.link
    this.hello = hello
    return ask(method, params, timeout)
  }
  metadata(force = false) {
    if (!this.config.enabled || this.closed || (!force && (this.loaded || this.retryAt > Date.now()))) return
    if (this.loading) {
      if (force) this.reload = true
      return
    }
    this.loading = true
    this.rpc('project.list', {}).then(({ projects }) => {
      this.loaded = true
      const titles = new Map(), info = new Map()
      for (const project of projects)
        for (const tree of project.worktrees || []) {
          info.set(key(tree.path), { projectId: project.id, foreign: !!tree.foreign })
          if (tree.title) titles.set(key(tree.path), tree.title)
        }
      this.treeInfo = info
      this.titles = titles
      this.changed()
    }).catch(() => { this.retryAt = Date.now() + 15000 }).finally(() => {
      this.loading = false
      if (this.reload) {
        this.reload = false
        this.metadata(true)
      }
    })
  }
  describe(trees) {
    return trees.map((tree) => ({ ...tree, ...this.treeInfo.get(key(tree.cwd)), title: this.titles.get(key(tree.cwd)) || '' }))
  }
  watch(cwd) {
    if (!this.config.enabled || this.closed || this.retryAt > Date.now()) return null
    const found = this.watches.get(cwd)
    if (found) {
      found.used = Date.now()
      return found.version
    }
    const item = { used: Date.now(), version: null }
    this.watches.set(cwd, item)
    this.rpc('git.watch', { path: cwd }).then(({ watch }) => {
      if (this.watches.get(cwd) !== item) return this.rpc('git.unwatch', { watch })
      item.watch = watch
      item.version = randomUUID()
    }).catch(() => {
      if (this.watches.get(cwd) === item) this.watches.delete(cwd)
      this.retryAt = Date.now() + 15000
    })
    return null
  }
  async status(cwd) {
    const status = await this.rpc('git.status', { path: cwd })
    if (key(status.root) !== key(cwd)) throw Error('워크트리 경로가 변경됐어요.')
    const staged = status.files.some((f) => !['.', '?'].includes(f.index))
      ? await git(cwd, 'diff', '--cached', '--no-ext-diff', '--no-textconv', '--raw', '--no-abbrev', '-z')
      : ''
    return { ...status, stamp: digest([cwd, status, staged]) }
  }
  async overview(cwd) {
    const [status, refs] = await Promise.all([
      this.status(cwd), this.rpc('git.branches', { path: cwd }),
    ])
    return { ...status, branches: refs.branches || [], moreBranches: refs.truncated, busy: this.active.has(cwd) }
  }
  async patch(cwd, request, status) {
    const { file, staged } = request
    const entry = status.files.find((f) => f.path === relative(file) &&
      (staged ? !['.', '?'].includes(f.index) : f.worktree !== '.'))
    if (!entry || (request.stamp && request.stamp !== status.stamp)) throw stale()
    const params = { path: cwd, file, staged: !!staged }
    if (entry.origPath && staged) params.origPath = entry.origPath
    const diff = await this.rpc('git.diff', params)
    const stat = await lstat(path.join(cwd, file), { bigint: true }).catch((e) => {
      if (e.code !== 'ENOENT') throw e
    })
    if (stat?.isDirectory()) throw Error('폴더는 처리할 수 없어요.')
    return {
      text: Buffer.from(diff.patch || '', 'base64').toString('utf8'), binary: diff.binary,
      truncated: diff.truncated, origPath: params.origPath,
      version: digest([params, diff, String(stat?.mtimeNs), String(stat?.size), status.stamp]),
    }
  }
  async execute(cwd, request) {
    const { action, stamp, message, file, branch } = request
    const status = await this.status(cwd)
    if (status.stamp !== stamp) throw stale()
    const params = { path: cwd }
    if (['stage', 'unstage', 'discard'].includes(action)) {
      const patch = await this.patch(cwd, { file, staged: action === 'unstage' }, status)
      if (patch.version !== request.version) throw stale()
      if (action === 'discard' && (patch.binary || patch.truncated || !patch.text))
        throw Error('전체 변경 내용을 확인할 수 없는 파일은 PC에서 처리하세요.')
      params.files = patch.origPath ? [patch.origPath, file] : [file]
    } else if (action === 'commit') {
      if (typeof message !== 'string' || !message.trim() || message.length > 4000)
        throw Error('커밋 메시지를 입력하세요.')
      if (status.truncated || !status.files.some((x) => !['.', '?'].includes(x.index))) throw stale()
      params.message = message.trim()
    } else if (action === 'switch') {
      if (status.files.length || status.truncated) throw Error('변경사항을 정리한 뒤 브랜치를 전환하세요.')
      const { branches } = await this.rpc('git.branches', params)
      if (!branches.some((b) => !b.remote && !b.worktree && b.name === branch)) throw stale()
      // The daemon exposes branch discovery but no checkout RPC.
      await git(cwd, 'switch', '--no-guess', '--no-overwrite-ignore', '--', branch)
      return {}
    }
    return this.rpc('git.' + action, params, 16 * 60 * 1000)
  }
  start(cwd, request, device) {
    if (!kinds.includes(request.action) || request.confirmed !== true) throw Error('Git 작업을 확인하세요.')
    if (this.active.has(cwd)) throw Error('다른 Git 작업이 진행 중입니다.')
    const id = randomUUID()
    const job = { device, done: false }
    this.jobs.set(id, job)
    this.active.set(cwd, id)
    // Git hooks and remote operations can outlive a phone's HTTP timeout.
    this.execute(cwd, request).then((result) => {
      job.head = result?.head
    }).catch((error) => {
      job.error = error.message || 'Git 작업 실패'
    }).finally(() => {
      job.done = true
      job.ended = Date.now()
      this.active.delete(cwd)
      const item = this.watches.get(cwd)
      if (item) item.version = randomUUID()
      this.changed()
    })
    return { id }
  }
  result(id, device) {
    const job = this.jobs.get(id)
    if (!job || job.device !== device) throw Error('작업 결과를 찾을 수 없어요. Git 상태를 다시 확인하세요.')
    return { done: job.done, head: job.head, error: job.error }
  }
}
