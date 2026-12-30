import test from 'node:test'
import assert from 'node:assert/strict'
import { once } from 'node:events'
import { spawn, execFileSync } from 'node:child_process'
import { existsSync } from 'node:fs'
import { mkdtemp, mkdir, realpath, rm, writeFile, readFile } from 'node:fs/promises'
import { join, resolve } from 'node:path'
import { tmpdir } from 'node:os'
import { setTimeout as wait } from 'node:timers/promises'
import { Companion } from '../server/companion.mjs'
import { Workspace } from '../server/workspace.mjs'
import { Terminals } from '../server/worky.mjs'
import { bridge } from '../server/host.mjs'

const exe = resolve('dist', process.platform === 'win32' ? 'workyd.exe' : 'workyd')
const options = { skip: !existsSync(exe), timeout: 300000 }

async function until(read, ms = 20000) {
  const end = Date.now() + ms
  do {
    const result = await read()
    if (result) return result
    await wait(100)
  } while (Date.now() < end)
  throw Error('Timed out waiting for ' + read.toString())
}

async function fixture(t) {
  const dir = await realpath(await mkdtemp(join(tmpdir(), 'worky-tree-')))
  const config = join(dir, 'cfg')
  const cwd = join(dir, 'project')
  await mkdir(cwd)
  await mkdir(config)
  const cleanups = []
  t.after(async () => {
    for (const cleanup of cleanups.reverse()) await cleanup()
    await rm(dir, { recursive: true, force: true, maxRetries: 4, retryDelay: 200 })
  })
  const git = (...args) => execFileSync('git', args, { cwd, windowsHide: true, encoding: 'utf8' }).trim()
  git('init', '-b', 'main')
  git('config', 'user.name', 'Worky')
  git('config', 'user.email', 'test@example.org')
  git('config', 'core.autocrlf', 'false')
  await writeFile(join(cwd, 'source.txt'), 'original\n')
  git('add', 'source.txt')
  git('commit', '-m', 'base')
  async function start() {
    const proc = spawn(exe, ['-addr', '127.0.0.1:0', '-config-dir', config], { windowsHide: true })
    const stop = async () => {
      if (proc.exitCode != null || proc.signalCode != null) return
      const done = once(proc, 'close')
      proc.kill()
      await done
    }
    cleanups.push(stop)
    let log = ''
    proc.stderr.on('data', (chunk) => { log += chunk })
    const addr = await until(() => log.match(/127\.0\.0\.1:\d+/)?.[0])
    const term = new Terminals('ws://' + addr + '/v1/ws', join(config, 'token'))
    const workspace = new Workspace(term, () => {})
    cleanups.push(() => { workspace.dispose(); term.dispose() })
    return { term, workspace, stop }
  }
  return { start, dir, config, cwd, git }
}

test('PC restart, stored sessions and phone restart use the same terminal ID', options, async (t) => {
  const { cwd, config, start } = await fixture(t)
  const first = await start()
  const opened = await first.term.open(cwd, 'new', 'phone')
  const id = opened.session.id
  // The daemon batches writes. Killing it on the one-second boundary
  // can preempt the first save on a busy CI runner.
  await until(async () => {
    const raw = await readFile(join(config, 'sessions.json'), 'utf8').catch(() => '')
    return raw && JSON.parse(raw).sessions.some((s) => s.id === id)
  })
  await first.stop()
  const { term, workspace } = await start()
  const view = await term.open(cwd, id, 'phone')
  assert.equal(view.session.status, 'exited')
  await assert.rejects(term.restart(view.id, 'other'))
  await term.restart(view.id, 'phone')
  const poll = (input) => term.poll({ viewId: view.id, input }, 'phone')
  await until(() => !poll().exited)
  await assert.rejects(term.restart(view.id, 'phone'))
  await wait(900)
  poll('exit\r')
  await until(() => poll().exited)
  await workspace.rpc('session.restart', { sessionId: id })
  await until(() => !poll().exited)
  await wait(800)
  poll('echo WORKY_AFTER_RESTART\r')
  await until(() => poll().events.some((e) =>
    e.payload && Buffer.from(e.payload, 'base64').toString().includes('WORKY_AFTER_RESTART')))
  await workspace.rpc('session.close', { sessionId: id })
  await until(() => poll().removed)
  await assert.rejects(term.restart(view.id, 'phone'))
})

test('worktree titles, Git watch, stage, discard, commit, local branches and local remote', options, async (t) => {
  const { dir, cwd, git, start } = await fixture(t)
  const { term, workspace } = await start()
  const { project } = await workspace.rpc('project.add', { path: cwd })
  await workspace.rpc('worktree.rename', { projectId: project.id, path: cwd, title: '모바일 검토' })
  workspace.metadata(true)
  await until(() => workspace.describe([{ cwd }])[0].title === '모바일 검토')
  git('init', '--bare', join(dir, 'origin.git'))
  git('remote', 'add', 'origin', join(dir, 'origin.git'))
  git('branch', 'topic')
  const token = await until(() => workspace.watch(cwd))
  const file = 'source.txt'
  const edit = (value) => writeFile(join(cwd, file), value + '\n')
  await edit('first')
  assert.ok(await until(() => workspace.watch(cwd) !== token, 30000))
  const settings = { cwd, action: 'stage', file, confirmed: true }
  const submit = async (params) => {
    const { id } = workspace.start(cwd, params, 'phone')
    assert.throws(() => workspace.result(id, 'other'))
    assert.throws(() => workspace.start(cwd, params, 'other'))
    return until(() => {
      const result = workspace.result(id, 'phone')
      return result.done && result
    })
  }
  const run = async (action, extra = {}) => {
    const status = await workspace.status(cwd)
    const args = { action, confirmed: true, stamp: status.stamp, ...extra }
    if (extra.file) args.version = (await workspace.patch(cwd, { file, staged: action === 'unstage' }, status)).version
    const result = await submit(args)
    assert.ok(!result.error, action + ' ' + result.error)
  }
  const initial = await workspace.overview(cwd)
  assert.ok(initial.branches.some((b) => b.name === 'topic'))
  const patch = await workspace.patch(cwd, { file }, initial)
  assert.match(patch.text, /\+first/)
  await edit('second')
  const stale = await submit({ ...settings, action: 'discard', stamp: initial.stamp, version: patch.version })
  assert.match(stale.error, /변경/)
  await run('stage', { file })
  assert.equal(git('show', ':source.txt'), 'second')
  await run('unstage', { file })
  assert.equal(git('show', ':source.txt'), 'original')
  await run('stage', { file })
  await edit('third')
  await run('discard', { file })
  assert.equal((await readFile(join(cwd, file), 'utf8')).trim(), 'second')
  await run('commit', { message: 'from mobile' })
  assert.equal(git('log', '-1', '--format=%s'), 'from mobile')
  await run('push')
  await run('fetch')
  await run('pull')
  assert.equal(git('rev-parse', '@{u}'), git('rev-parse', 'HEAD'))
  await run('switch', { branch: 'topic' })
  assert.equal(git('branch', '--show-current'), 'topic')
  assert.throws(() => workspace.start(cwd, { action: 'discard' }, 'phone'))
  assert.throws(() => workspace.start(cwd, { action: 'reset', confirmed: true }, 'phone'))

  const env = { WORKY_WS: term.url, WORKY_TOKEN_FILE: term.tokenFile }
  const previous = { ...process.env }
  Object.assign(process.env, env)
  t.after(() => {
    for (const k of Object.keys(env))
      if (previous[k] == null) delete process.env[k]
      else process.env[k] = previous[k]
  })
  const host = await bridge([cwd], join(dir, 'state'))
  host.server.listen(0, '127.0.0.1')
  await once(host.server, 'listening')
  t.after(() => host.server.close())
  const call = async (token, body) => fetch('http://127.0.0.1:' + host.server.address().port + '/api', {
    method: 'POST', headers: { authorization: 'Bearer ' + token, 'content-type': 'application/json' },
    body: JSON.stringify(body),
  })
  const { key } = await (await call(host.issue(), { op: 'pair' })).json()
  assert.equal((await call(key, { op: 'gitStatus', cwd: dir })).status, 400)
  const snapshot = await (await call(key, { op: 'gitStatus', cwd })).json()
  assert.equal(snapshot.branch, 'topic')
})

test('phone reads local workyd capabilities, accounts, runs and an isolated team board', options, async (t) => {
  const { cwd, start } = await fixture(t)
  const { workspace } = await start()
  const { project } = await workspace.rpc('project.add', { path: cwd })
  const pc = new Companion(workspace, () => [{ cwd }], () => {})
  t.after(() => pc.dispose())
  await pc.refresh()
  assert.ok(pc.features()?.accounts)
  assert.ok(pc.features()?.teams)
  assert.ok(pc.features()?.runs)
  assert.ok(Array.isArray(await pc.accounts()))
  assert.deepEqual(pc.list(), [])
  const { team } = await workspace.rpc('team.create', { projectId: project.id, name: 'Fixture', as: 'Test' })
  const board = () => pc.board({ op: 'board', cwd, team: team.id })
  const empty = await board()
  assert.deepEqual(empty.runs, [])
  assert.deepEqual(empty.team.items, [])
  const add = { kind: 'add', id: '1'.repeat(32), title: '할 일' }
  const change = command => pc.board({ op: 'teamAction', cwd, team: team.id, command })
  await change(add)
  await change(add)
  await change({kind:'claim',id:'2'.repeat(32),itemId:add.id,branch:'main'})
  await change({kind:'note',id:'3'.repeat(32),itemId:add.id,text:'확인'})
  await change({kind:'done',id:'4'.repeat(32),itemId:add.id})
  const result = await board()
  assert.equal(result.team.items.length, 1)
  assert.equal(result.team.items[0].state, 'done')
  assert.equal(result.team.items[0].notes[0].text, '확인')
})
