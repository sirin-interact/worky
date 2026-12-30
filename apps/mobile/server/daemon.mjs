import { readFileSync } from 'node:fs'

// Only the PC holds the daemon token. Callers choose the RPC method and
// construct its parameters from an authorized worktree or attached terminal.
export async function connect({ url, tokenFile }, notify, closed) {
  if (!tokenFile) throw Error('PC에서 WORKY_TOKEN_FILE 설정이 필요합니다.')
  if (!/^ws:\/\/127\.0\.0\.1:\d+\/v1\/ws$/.test(url)) throw Error('workyd는 로컬 주소만 지원합니다.')
  const token = readFileSync(tokenFile, 'utf8').trim()
  const ws = new WebSocket(url)
  ws.binaryType = 'arraybuffer'
  const pending = new Map()
  let serial = 0
  const ask = (method, params, timeout = 8000) =>
    new Promise((resolve, reject) => {
      const id = ++serial
      const timer = setTimeout(() => {
        pending.delete(id)
        reject(Error('workyd 응답 없음'))
      }, timeout)
      const finish = ({ result, error }) => {
        clearTimeout(timer)
        pending.delete(id)
        if (error) reject(Error(error.code === 'unknown_method' ? 'PC의 workyd를 업데이트하세요.' : error.message))
        else resolve(result)
      }
      pending.set(id, finish)
      try {
        ws.send(JSON.stringify({ id, method, params }))
      } catch (error) {
        finish({ error })
      }
    })
  ws.onmessage = ({ data }) => {
    const msg = typeof data === 'string' ? JSON.parse(data) : data
    if (pending.has(msg.id)) pending.get(msg.id)(msg)
    else notify(msg)
  }
  ws.onclose = () => {
    for (const finish of pending.values()) finish({ error: { message: 'workyd 연결 종료' } })
    closed()
  }
  try {
    await new Promise((resolve, reject) => {
      ws.onopen = resolve
      ws.onerror = () => reject(Error('PC에서 workyd 실행 상태를 확인하세요.'))
    })
    const hello = await ask('hello', {
      token, protocol: { min: 1, max: 1 }, client: { name: 'worky-mobile', version: '0.1.0' },
    })
    return { ws, ask, hello }
  } catch (error) {
    ws.close()
    throw error
  }
}
