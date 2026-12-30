import test from 'node:test'
import assert from 'node:assert/strict'
import { Companion } from '../server/companion.mjs'
import { Session } from '../server/session.mjs'

function fixture(t) {
  const calls = [],
    trees = [{ cwd: 'registered' }]
  const s = {
    id: 'abc',
    cwd: 'registered',
    command: ['claude.exe'],
    status: 'running',
    readable: true,
    account: 'one',
    conversation: 'history',
  }
  const status = {
    conversation: 'agent-history',
    model: 'pro',
    effort: 'high',
    context: { usedPercent: 70, tokens: 1000 },
    can: ['send', 'interrupt', 'send_now', 'set_model'],
    now: { turn: 'turn1', doing: 'thinking' },
    queue: [{ id: 'fixed', fixed: true }],
    asks: [{ kind: 'permission', here: true, id: 'ask', choices: [{ id: 'ok', decision: 'allow' }] }],
  }
  const run = {
    id: 'run',
    projectId: 'p',
    tasks: [{ id: 'task', status: 'failed', attempt: { id: 'attempt', generation: 2 } }],
  }
  const responses = {
    'session.list': {
      sessions: [s, { ...s, id: 'private', cwd: 'outside' }, { ...s, id: 'shell', command: ['sh'] }],
    },
    'agent.open': {
      view: 0,
      steps: [{ id: 'one', kind: 'text', pos: 1, text: { text: 'hi' } }],
      tasks: [{ id: 'worker', type: 'agent' }],
      status,
    },
    'host.info': { models: { claude: [{ id: 'pro', name: 'Pro', efforts: ['low', 'high'] }] } },
    'account.list': {
      accounts: [
        { id: 'two', agent: 'claude', name: 'Second', signIn: ['secret'] },
        { id: 'three', agent: 'codex' },
      ],
    },
    'project.list': { projects: [{ id: 'p', worktrees: [{ path: s.cwd }] }] },
    'team.list': { teams: [] },
    'run.list': { runs: [] },
    'run.get': run,
  }
  const ask = async (method, params) => {
    calls.push([method, params])
    return responses[method] || {}
  }
  const w = {
    config: { enabled: true },
    hello: {
      taskAgents: ['claude', 'gemini'],
      capabilities: [
        'agent.open',
        'agent.send.expectedConversation',
        'agent.send.expectedTurn',
        'session.move.expectedAccount',
        'agent.handBack',
        'session.move',
        'account.list',
        'team.list',
      ],
      storeId: 'store',
    },
    rpc: ask,
    link: Promise.resolve({ ask }),
  }
  const pc = new Companion(
    w,
    () => trees,
    () => {},
  )
  t.after(() => pc.dispose())
  const act = (op, params) =>
    pc.act({
      op,
      id: 'pc:abc',
      conversation: 'agent-history',
      fromConversation: 'history',
      fromAccount: 'one',
      ...params,
    })
  const board = (op, params) => pc.board({ op, cwd: s.cwd, run: run.id, ...params })
  return { pc, s, w, act, board, status, run, calls, trees, responses }
}
test('shared PC view is scoped and receives append, gone and reset for view 0', async (t) => {
  const { pc, w, trees, calls } = fixture(t)
  await pc.refresh()
  assert.deepEqual(pc.features().agents, ['claude'])
  assert.deepEqual(
    pc.list().map((v) => v.id),
    ['pc:abc'],
  )
  const detail = () => pc.detail('pc:abc')
  const view = await detail()
  assert.equal(view.pending[0].key, 'ask')
  assert.equal(view.context.usedPercent, 70)
  assert.equal(view.doing, 'thinking')
  assert.deepEqual(view.models[0].efforts, ['low', 'high'])
  const emit = (data) => w.onEvent({ event: 'agent.changed', data: { view: 0, ...data } })
  emit({ append: [{ id: 'one', text: '!' }], gone: ['worker'] })
  assert.equal((await detail()).timeline[0].text, 'hi!')
  assert.equal((await detail()).tasks.length, 0)
  emit({ reset: true, status: { can: [] }, steps: [] })
  assert.deepEqual((await detail()).timeline, [])
  assert.equal(calls.filter(([op]) => op === 'agent.open').length, 1)
  w.onDisconnect()
  trees.pop()
  await pc.refresh()
  assert.deepEqual(pc.list(), [])
  assert.equal(await detail(), undefined)
})
test('PC actions protect drafts, scoped answers, active turn and fixed queue entries', async (t) => {
  const { act, status, calls } = fixture(t)
  const msg = { requestId: 'request0001', mode: 'steer', runId: 'turn1', text: 'hi' }
  await assert.rejects(act('send', { ...msg, runId: 'old' }))
  status.draft = true
  await assert.rejects(act('send', msg))
  status.draft = false
  await act('send', msg)
  assert.deepEqual(calls.find(([op]) => op === 'agent.send')[1], {
    sessionId: 'abc',
    id: msg.requestId,
    expectedConversation: 'agent-history',
    expectedTurn: 'turn1',
    text: 'hi',
    now: true,
    files: [],
  })
  await assert.rejects(act('stop', { runId: 'old' }))
  await assert.rejects(act('cancel', { key: 'fixed' }))
  await assert.rejects(act('choose', { model: 'pro', effort: 'unsupported' }))
  await assert.rejects(act('answer', { key: 'ask', value: { choice: 'all' } }))
  await act('answer', { key: 'ask', value: { choice: 'ok' } })
  assert.equal(calls.at(-1)[1].askId, 'ask')
  await act('handBack', { key: 'ask' })
  assert.equal(calls.at(-1)[0], 'agent.handBack')
  status.asks = []
  await assert.rejects(act('answer', { key: 'ask', value: { choice: 'ok' } }))
})
test('direct task questions work even without a readable structured conversation', async (t) => {
  const { act, s, calls } = fixture(t)
  s.readable = false
  s.question = { id: 'q', message: 'what?', waiting: true }
  const answer = { key: 'direct:q', value: { answers: [{ questionId: 'q', text: 'this' }] } }
  await act('answer', answer)
  assert.deepEqual(calls.at(-1), ['session.answer', { sessionId: s.id, decisionId: 'q', choice: 'this' }])
  delete s.question
  await assert.rejects(act('answer', answer))
})
test('sleep resumes in place and account changes cannot force a move or change agent', async (t) => {
  const { act, pc, s, calls } = fixture(t)
  s.status = 'exited'
  s.asleep = true
  await act('connect')
  assert.deepEqual(calls.at(-1), ['session.restart', { sessionId: s.id, resume: true }])
  assert.equal((await pc.accounts())[0].signIn, undefined)
  await assert.rejects(act('moveAccount', { account: 'three', confirmed: true }))
  await act('moveAccount', { account: 'two', confirmed: true, force: true })
  assert.deepEqual(calls.at(-1), [
    'session.move',
    { sessionId: s.id, account: 'two', expectedAccount: 'one', expectedConversation: 'history' },
  ])
  s.managed = {}
  await assert.rejects(act('connect'))
  await assert.rejects(act('moveAccount', { account: 'two', confirmed: true }))
})
test('parallel retries and approvals are bound to project, attempt, generation and verified commit', async (t) => {
  const { board, run, calls } = fixture(t)
  const cmd = { task: 'task', attempt: 'attempt', generation: 2, commandId: 'command0001', confirmed: true }
  await assert.rejects(board('retryTask', { ...cmd, generation: 1 }))
  await board('retryTask', cmd)
  assert.equal(calls.at(-1)[0], 'task.retry')
  const task = run.tasks[0]
  task.status = 'awaiting_approval'
  task.attempt.decision = { id: 'd', artifactId: 'sha' }
  task.attempt.outputSHA = 'new'
  const approval = { ...cmd, decision: 'd', artifact: 'sha', choice: 'approve' }
  await assert.rejects(board('runAnswer', approval))
  task.attempt.outputSHA = 'sha'
  await board('runAnswer', approval)
  assert.equal(calls.at(-1)[1].artifactId, 'sha')
  task.attempt.decision.answer = 'reject'
  await assert.rejects(board('runAnswer', approval))
  run.projectId = 'outside'
  await assert.rejects(board('runDetail'))
  await assert.rejects(board('board', { cwd: 'unregistered' }))
})
test('quota failure holds queued prompts until explicit resume of the correct first prompt', async () => {
  const starts = []
  const session = new Session({
    busy: true,
    driver: { start: (m) => starts.push(m.id) },
    models: [{ id: 'pro', efforts: [] }],
    queue: [{ id: 'next', text: 'continue', model: 'pro' }],
  })
  session.finish('Usage limit reached')
  assert.equal(session.view().limited, true)
  assert.equal(starts.length, 0)
  await assert.rejects(session.resumeQueue('old'))
  await session.resumeQueue('next')
  assert.deepEqual(starts, ['next'])
  assert.equal(session.view().limited, false)
  await assert.rejects(session.resumeQueue('next'))
})
test('queue, steer and idle sends check the turn again after uploads', async (t) => {
  const { act, w, responses, status, calls } = fixture(t)
  w.hello.capabilities.push('agent.send.expectedTurn')
  responses['agent.open'].files = 'photos'
  status.can.push('send_files')
  status.asks = []
  const msg = { runId: 'turn1', text: 'hello', mode: 'queue', requestId: 'upload-test' }
  await assert.rejects(act('send', { ...msg, runId: 'other' }))
  await assert.rejects(act('send', { ...msg, mode: 'start' }))
  const rpc = w.rpc
  w.rpc = async (method, p) => {
    if (method === 'fs.save')
      w.onEvent({ event: 'agent.changed', data: { view: 0, status: { ...status, now: { turn: 'turn2' } } } })
    return rpc(method, p)
  }
  for (const mode of ['steer', 'queue']) {
    w.onEvent({ event: 'agent.changed', data: { view: 0, status } })
    await assert.rejects(act('send', { ...msg, mode, photo: 'data:image/jpeg;base64,QQ==' }))
  }
  assert.equal(calls.filter(([op]) => op === 'agent.send').length, 0)
  await act('send', { ...msg, runId: 'turn2' })
  assert.equal(calls.find(([op]) => op === 'agent.send')[1].expectedTurn, 'turn2')
})
test('cut approval content cannot be approved and mandatory asks block interruption', async (t) => {
  const { act, status, pc } = fixture(t)
  status.asks[0].tool = { input: { text: 'first', more: 'missing' } }
  await pc.refresh()
  assert.ok((await pc.detail('pc:abc')).pending[0].incomplete)
  await assert.rejects(act('answer', { key: 'ask', value: { choice: 'ok' } }))
  await assert.rejects(act('stop', { runId: 'turn1' }))
  status.asks[0].taskId = 'child'
  await act('stop', { runId: 'turn1' })
  status.asks[0].here = false
  await assert.rejects(act('stop', { runId: 'turn1' }))
})
test('a view dropped during host.info cannot make an exited session sendable', async (t) => {
  const { pc, responses, s } = fixture(t)
  let done
  responses['host.info'] = new Promise((resolve) => {
    done = resolve
  })
  await pc.refresh()
  const loading = pc.detail('pc:abc')
  await new Promise((r) => setImmediate(r))
  responses['session.list'] = { sessions: [{ ...s, status: 'exited', readable: false }] }
  await pc.refresh()
  done({})
  const view = await loading
  assert.equal(view.ready, false)
  assert.equal(view.busy, false)
  assert.equal(view.readable, false)
  assert.deepEqual(view.can, [])
})
test('direct question replacement bumps revision and disconnect clears activity', async (t) => {
  const { s, w, pc } = fixture(t)
  s.question = { id: 'one', message: 'first' }
  await pc.refresh()
  const revision = pc.version
  s.question = { id: 'two', message: 'second' }
  await pc.refresh()
  assert.ok(pc.version > revision)
  assert.equal(pc.list()[0].waiting, 1)
  w.onDisconnect()
  assert.equal(pc.list()[0].waiting, 0)
  assert.equal(pc.list()[0].busy, false)
  assert.equal(pc.list()[0].offline, true)
  assert.equal((await pc.detail('pc:abc')).ready, false)
})
test('view retains optional requests without counting them and only saved Claude can move', async (t) => {
  const { pc, status, s, act } = fixture(t)
  status.asks[0].optional = true
  status.now = null
  await pc.refresh()
  const row = await pc.detail('pc:abc')
  assert.equal(row.pending.length, 1)
  assert.equal(row.waiting, 0)
  assert.equal(row.busy, false)
  assert.ok(row.canMoveAccount)
  delete s.conversation
  await assert.rejects(act('moveAccount', { account: 'two', confirmed: true }))
  s.command = ['codex']
  s.conversation = 'known'
  await assert.rejects(act('moveAccount', { account: 'three', confirmed: true }))
  assert.equal((await pc.detail('pc:abc')).canMoveAccount, false)
})
test('failed and asynchronous quota retries keep the first payload ahead of later work', async () => {
  const attempts = []
  const s = new Session({
    busy: true,
    driver: {
      async start(m) {
        attempts.push(m)
        if (attempts.length === 1) throw Error('Usage limit reached')
      },
    },
    models: [{ id: 'm', efforts: [], image: true }],
    queue: [
      { id: 'a', text: 'A', model: 'm', photo: 'data:image/jpeg;base64,QQ==' },
      { id: 'b', text: 'B', model: 'm' },
    ],
  })
  s.finish('Usage limit reached')
  await s.resumeQueue('a')
  assert.deepEqual(
    s.queue.map((m) => m.text),
    ['A', 'B'],
  )
  assert.equal(s.view().queue[0].retry, true)
  await assert.rejects(s.resumeQueue('a'))
  await s.resumeQueue(s.queue[0].id)
  assert.equal(attempts[1].photo, attempts[0].photo)
  s.finish('rate_limit')
  assert.deepEqual(
    s.queue.map((m) => m.text),
    ['A', 'B'],
  )
  await s.resumeQueue(s.queue[0].id)
  s.finish()
  assert.deepEqual(
    attempts.map((m) => m.text),
    ['A', 'A', 'A', 'B'],
  )
})
test('restored interruption notice sorts after timestamped messages', () => {
  const s = new Session({ messages: [{ at: 100, text: 'before' }], interrupted: { queued: 1 } })
  assert.ok(s.messages.at(-1).at >= s.messages[0].at)
})
test('an idle conversation reset during photo upload invalidates the original send', async (t) => {
  const { w, act, status, responses, calls } = fixture(t)
  status.now = null
  status.asks = []
  status.can.push('send_files')
  responses['agent.open'].files = 'photos'
  const rpc = w.rpc
  w.rpc = async (op, p) => {
    if (op === 'fs.save')
      w.onEvent({
        event: 'agent.changed',
        data: { view: 0, reset: true, status: { ...status, conversation: 'replacement' } },
      })
    return rpc(op, p)
  }
  await assert.rejects(
    act('send', {
      mode: 'start',
      requestId: 'photo-test',
      text: 'see attached',
      photo: 'data:image/jpeg;base64,QQ==',
    }),
  )
  assert.ok(!calls.some(([op]) => op === 'agent.send'))
})
test('stale account confirmations cannot move a different conversation or account', async (t) => {
  const { act, calls, w } = fixture(t)
  w.hello.capabilities.push('session.move.expectedAccount')
  const req = { account: 'two', confirmed: true }
  await assert.rejects(act('moveAccount', { ...req, fromConversation: 'other' }))
  await assert.rejects(act('moveAccount', { ...req, fromAccount: 'other' }))
  await act('moveAccount', req)
  assert.equal(calls.at(-1)[1].expectedConversation, 'history')
  assert.equal(calls.at(-1)[1].expectedAccount, 'one')
})
test('only focused phone views receive approvals, closing the last one releases them', async (t) => {
  const { w, pc, calls, s, responses } = fixture(t)
  w.hello.capabilities.push('agent.open.answers')
  s.agents = [{ waiting: true }]
  responses['agent.open'].steps[0].text.more = 'tail'
  await pc.refresh()
  assert.equal(pc.list()[0].waiting, 1)
  pc.focus('first', 'pc:abc')
  pc.focus('second', 'pc:abc')
  const view = await pc.detail('pc:abc')
  assert.ok(view.timeline[0].truncated)
  assert.ok(calls.find(([op]) => op === 'agent.open')[1].answers)
  pc.focus('first')
  assert.equal(pc.views.size, 1)
  pc.focus('second')
  assert.equal(pc.views.size, 0)
  assert.ok(calls.some(([op]) => op === 'agent.close'))
})
test('PC summaries include the version after the last activity update and do not invent work', async (t) => {
  const { act, pc, w, status } = fixture(t)
  status.now = null
  status.asks = []
  const result = await act('send', { mode: 'start', requestId: 'quick-request', text: 'quick' })
  assert.equal(result.busy, false)
  assert.ok(result.monitorPending)
  w.onEvent({ event: 'agent.changed', data: { view: 0, status } })
  assert.ok(pc.list()[0].version > result.version)
  assert.ok(!pc.list()[0].monitorPending)
  await pc.refresh()
  const revision = pc.version
  await pc.refresh()
  assert.equal(pc.version, revision)
})
test('run pages are scoped by project and forward the previous page token', async (t) => {
  const { board, responses, calls } = fixture(t)
  responses['run.list'] = { runs: [{ projectId: 'p' }, { projectId: 'outside' }], next: 22 }
  const first = await board('board')
  assert.equal(first.runs.length, 1)
  await board('board', { before: first.next })
  assert.deepEqual(calls.at(-1), ['run.list', { projectId: 'p', before: 22 }])
})
test('model selection cannot race a quota resume', async () => {
  const s = new Session({ driver: {}, limited: true, choosing: true, queue: [{ id: 'q' }] })
  await assert.rejects(s.resumeQueue('q'))
  assert.equal(s.queue[0].id, 'q')
})
test('a legacy host is read-only for actions without target validation', async (t) => {
  const { pc, w, act } = fixture(t)
  w.hello.capabilities = w.hello.capabilities.filter((c) => !c.includes('.expected'))
  await pc.refresh()
  const row = await pc.detail('pc:abc')
  assert.ok(row.updateRequired)
  assert.equal(row.canMoveAccount, false)
  assert.ok(!row.can.includes('send'))
  await assert.rejects(act('moveAccount', { account: 'two', confirmed: true }))
  await assert.rejects(act('send', { mode: 'queue', runId: 'turn1', requestId: 'old-server', text: 'go' }))
})
test('reporting the first conversation preserves the approval view until device revocation', async (t) => {
  const { s, pc, w, responses, calls } = fixture(t)
  delete s.conversation
  w.hello.capabilities.push('agent.open.answers')
  await pc.refresh()
  pc.focus('phone', 'pc:abc')
  await pc.detail('pc:abc')
  responses['session.list'] = { sessions: [{ ...s, conversation: 'first' }] }
  await pc.refresh()
  assert.equal(calls.filter(([op]) => op === 'agent.close').length, 0)
  pc.focus(undefined)
  assert.equal(pc.watching.size, 0)
  assert.equal(pc.views.size, 0)
  assert.equal(calls.filter(([op]) => op === 'agent.close').length, 1)
})
test('revocation during session.list cannot recreate the phone approval subscription', async (t) => {
  const { pc, w, calls, responses } = fixture(t)
  w.hello.capabilities.push('agent.open.answers')
  let valid = true,
    release
  const list = responses['session.list']
  responses['session.list'] = new Promise((resolve) => {
    release = resolve
  })
  const task = pc.sync('phone', 'pc:abc', true, () => valid)
  valid = false
  pc.focus(undefined)
  release(list)
  assert.equal(await task, undefined)
  assert.equal(pc.watching.size, 0)
  assert.equal(pc.views.size, 0)
  assert.ok(!calls.some(([op]) => op === 'agent.open'))
})
