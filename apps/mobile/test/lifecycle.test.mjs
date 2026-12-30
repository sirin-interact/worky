import test from 'node:test'
import assert from 'node:assert/strict'
import { PassThrough } from 'node:stream'
import { setImmediate as tick } from 'node:timers/promises'
import { serveCommands } from '../server/desktop.mjs'

test('desktop preserves commands written while the mobile service is restoring', async () => {
  const restoring = Promise.withResolvers()
  const calls = []
  const pc = {
    async command({ op }) {
      calls.push(op)
      if (op === 'restore') await restoring.promise
      return { op }
    },
    stop() { calls.push('stop') },
  }
  const input = new PassThrough()
  const output = new PassThrough()
  const running = serveCommands(pc, input, output)
  input.write('{"op":"status"}\n')
  await tick()
  assert.deepEqual(calls, ['restore'])
  restoring.resolve()
  await tick()
  input.end('{"op":"disable"}\n')
  await running
  assert.deepEqual(calls, ['restore', 'status', 'disable', 'stop'])
  assert.equal(output.read().toString(), '{"op":"status"}\n{"op":"disable"}\n')
})
