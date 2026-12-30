// Windows local launcher. Reuse the desktop daemon if it is already listening.
import net from 'node:net'
import { existsSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { spawn } from 'node:child_process'
import { join } from 'node:path'
import { tmpdir } from 'node:os'
import { setTimeout as delay } from 'node:timers/promises'
import { bridge } from './host.mjs'
const dir = fileURLToPath(new URL('../', import.meta.url))
const exe = join(dir, 'dist', 'workyd.exe')
const file = join(process.env.APPDATA, 'worky', 'token')
const alive = () =>
  new Promise((resolve) => {
    const sock = net.createConnection(7433, '127.0.0.1')
    sock.on('connect', () => {
      sock.destroy()
      resolve(true)
    })
    sock.on('error', () => resolve(false))
  })
let daemon
if (!process.env.WORKY_TOKEN_FILE) {
  if (!(await alive()) && existsSync(exe)) {
    daemon = spawn(exe, [], { stdio: 'inherit', windowsHide: true })
    daemon.on('error', (e) => console.error(e.message))
    for (let i = 0; i < 40 && !(await alive()); i++) await delay(100)
  }
  if ((await alive()) && existsSync(file)) process.env.WORKY_TOKEN_FILE = file
}
console.log(
  process.env.WORKY_TOKEN_FILE ? 'Worky terminal ready' : 'workyd가 없어 터미널 연결은 꺼져 있습니다.',
)
const usb = process.argv.includes('--usb')
const roots = process.argv.slice(2).filter((a) => a !== '--usb')
const { server, revoke, issue } = await bridge(
  roots.length ? roots : [fileURLToPath(new URL('../../../', import.meta.url))],
)
const adbLocal = join(tmpdir(), 'worky-android-tools-36', 'platform-tools', 'adb.exe')
const reverse = (args) => {
  const p = spawn(existsSync(adbLocal) ? adbLocal : 'adb', ['-d', 'reverse', ...args], {
    stdio: 'inherit',
    windowsHide: true,
  })
  p.on('error', (e) => console.error('Android platform-tools: ' + e.message))
}
const show = () => console.log('일회용 연결 코드 (5분)   ' + issue())
server.listen(7463, '127.0.0.1', () => {
  if (usb) reverse(['tcp:7463', 'tcp:7463'])
  console.log('Worky · http://127.0.0.1:7463')
  console.log('연결한 기기에서 이 PC의 파일에 접근하고 명령을 실행할 수 있습니다. 코드를 공유하지 마세요.')
  console.log('Enter: 새 코드 / revoke: 전체 연결 해제 / Ctrl+C: 브리지 종료')
  show()
  process.stdin.on('data', (buf) => (buf.toString().trim() === 'revoke' ? revoke() : show()))
})
process.once('SIGINT', () => {
  if (usb) reverse(['--remove', 'tcp:7463'])
  revoke()
  server.closeAllConnections()
  server.close(() => {
    if (daemon) daemon.kill()
    process.exit()
  })
})
