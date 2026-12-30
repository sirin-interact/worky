import test from 'node:test'
import assert from 'node:assert/strict'

test('demo drains queued work after approval and during a seeded task', async (t) => {
  const { demo: run } = await import('../src/core/demo.mjs?queue')
  t.mock.timers.enable({ apis: ['setTimeout'] })
  for (const id of ['preview1', 'preview2']) {
    const { model, effort } = (await run({ op: 'sync', id })).active
    for (const text of ['first', 'second']) await run({ op: 'send', id, text, model, effort, mode: 'queue' })
    if (id === 'preview1') await run({ op: 'answer', id, value: 'accept' })
    for (let i = 0; i < 3; i++) t.mock.timers.tick(6000)
    const { active } = await run({ op: 'sync', id })
    assert.equal(active.busy, false)
    assert.deepEqual(active.queue, [])
    assert.deepEqual(
      active.messages
        .filter((m) => m.mine)
        .slice(-2)
        .map((m) => m.text),
      ['first', 'second'],
    )
  }
})
