// Local Windows debug build. Reuse workyd and the optional CLI packages from
// this checkout. The desktop, not this launcher, owns the mobile service.
import { spawn } from 'node:child_process'
import { existsSync } from 'node:fs'
import { createRequire } from 'node:module'
import { connect } from 'node:net'
import { once } from 'node:events'
import { setTimeout as wait } from 'node:timers/promises'
import { resolve } from 'node:path'

const ready = () =>
  new Promise((done) => {
    const sock = connect(7433, '127.0.0.1')
    sock.once('connect', () => {
      sock.destroy()
      done(true)
    })
    sock.once('error', () => done(false))
  })
async function launch(file, hidden) {
  const child = spawn(resolve(file), [], { detached: true, windowsHide: hidden, stdio: 'ignore' })
  await once(child, 'spawn')
  child.unref()
}
const desktop = '../desktop/src-tauri/target/debug/worky.exe'
if (!existsSync(desktop)) throw Error('Worky Desktop 빌드를 찾을 수 없어요.')
if (!(await ready())) {
  await launch('dist/workyd.exe', true)
  for (let i = 0; i < 50 && !(await ready()); i++) await wait(100)
  if (!(await ready())) throw Error('workyd 연결 실패')
}
const gemini = resolve('node_modules/@google/gemini-cli/bundle/gemini.js')
if (existsSync(gemini)) process.env.WORKY_GEMINI ||= gemini
try {
  const sdk = createRequire(import.meta.resolve('@anthropic-ai/claude-agent-sdk'))
  process.env.WORKY_CLAUDE ||= sdk.resolve(
    '@anthropic-ai/claude-agent-sdk-win32-' + process.arch + '/claude.exe',
  )
} catch {
  /* The PC may instead have a system-wide CLI. */
}
await launch(desktop, false)
