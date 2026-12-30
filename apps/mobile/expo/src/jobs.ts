import { ApiError, type Client } from './protocol.ts'

const sleep = (ms: number) => new Promise<void>((resolve) => setTimeout(resolve, ms))
export type GitResult = { head?: string; error?: string; done: boolean }

// Each job belongs to the paired client, not to an individual Git screen.
// Retry only reads. Never replay an action whose outcome is uncertain.
export async function followJob(
  client: Client,
  job: string,
  wait = sleep,
  retrying: (waiting: boolean) => void = () => {},
) {
  let delay = 900
  while (!client.closed) {
    let result: GitResult
    try {
      result = await client.api<GitResult>('gitResult', { job })
    } catch (error) {
      if (client.closed || (error instanceof ApiError && error.status === 400)) throw error
      retrying(true)
      await wait(delay)
      delay = Math.min(delay * 2, 8000)
      continue
    }
    retrying(false)
    if (result.error) throw Error(result.error)
    if (result.done) return result
    delay = 900
    await wait(delay)
  }
  throw Error('PC 연결이 해제됐어요.')
}
