// Exercise real RN components and hooks with host views and OS APIs replaced in Node.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { createRequire } from 'node:module'
import { readFileSync } from 'node:fs'
import ts from 'typescript'
import React from 'react'
import { create, act } from 'react-test-renderer'
import { randomUUID } from 'node:crypto'
const require = createRequire(import.meta.url)
globalThis.IS_REACT_ACT_ENVIRONMENT = true
const mocks = {
  '../assets/icon.png': 1,
  'react-native': {
    View: 'View',
    Text: 'Text',
    Pressable: 'Pressable',
    ScrollView: 'ScrollView',
    TextInput: 'TextInput',
    Modal: ({ visible, children }) => (visible ? children : null),
    Platform: { OS: 'android' },
    StyleSheet: { create: (x) => x, hairlineWidth: 1 },
    Alert: {
      alert: (message) => {
        throw Error(message)
      },
    },
  },
  expo: { requireOptionalNativeModule: () => null },
  'expo-clipboard': { setStringAsync: async () => {} },
  'expo-crypto': { randomUUID },
  'expo-image-picker': {},
  'expo-image-manipulator': {},
  '@expo/vector-icons/Feather': 'Icon',
}
for (const ext of ['.tsx', '.ts'])
  require.extensions[ext] = (mod, file) => {
    const original = mod.require.bind(mod)
    mod.require = (name) => mocks[name] ?? original(name)
    const { outputText } = ts.transpileModule(readFileSync(file, 'utf8'), {
      fileName: file,
      compilerOptions: {
        esModuleInterop: true,
        jsx: ts.JsxEmit.React,
        module: ts.ModuleKind.CommonJS,
        target: ts.ScriptTarget.ES2022,
      },
    })
    mod._compile(outputText, file)
  }
const { Chat } = require('../src/Chat.tsx')
const { Client, draft } = require('../src/protocol.ts')
test('RN approval keeps the queue separate and allows cancel before answering', async () => {
  const client = new Client(null, true),
    id = 'preview1',
    d = draft()
  let screen
  async function refresh() {
    const { active: session, trees } = await client.api('sync', { id })
    const element = React.createElement(Chat, {
      session,
      draft: d,
      tree: trees[1],
      client,
      nav: { back() {} },
      refresh,
    })
    if (screen) screen.update(element)
    else screen = create(element)
  }
  async function press(label) {
    const button = screen.root.findAllByType('Pressable').find((n) => n.props.accessibilityLabel === label)
    assert.ok(button && !button.props.disabled, label)
    await act(async () => button.props.onPress())
  }
  await act(refresh)
  try {
    await act(async () => screen.root.findByType('TextInput').props.onChangeText('나중에 실행'))
    await press('전송')
    const current = async () => (await client.api('sync', { id })).active
    assert.equal((await current()).queue.length, 1)
    await press('예약 취소')
    assert.equal((await current()).queue.length, 0)
    assert.equal((await current()).pending.length, 1)
    await press('거절')
    assert.equal((await current()).pending.length, 0)
    assert.equal((await current()).busy, false)
  } finally {
    await act(async () => screen.unmount())
  }
})
test('RN chat resumes an ended session, selects effort, then sends and clears only accepted text', async () => {
  const client = new Client(null, true),
    id = 'preview3',
    d = draft()
  let screen
  async function refresh() {
    const { active: session, trees } = await client.api('sync', { id })
    const element = React.createElement(Chat, {
      session,
      draft: d,
      tree: trees[0],
      client,
      nav: { back() {} },
      refresh,
    })
    if (screen) screen.update(element)
    else screen = create(element)
  }
  const button = (label) =>
    screen.root.findAllByType('Pressable').find((n) => n.props.accessibilityLabel === label)
  async function press(label) {
    const target = button(label)
    assert.ok(target, label)
    assert.ok(!target.props.disabled, label)
    await act(async () => target.props.onPress())
  }
  await act(refresh)
  try {
    await act(async () => screen.root.findByType('TextInput').props.onChangeText('다음 요청'))
    await press('다시 연결')
    assert.equal(d.text, '다음 요청')
    await press('생각 · 보통')
    await press('높음')
    assert.equal(d.effort, 'high')
    await press('전송')
    assert.equal(d.text, '')
    const { active } = await client.api('sync', { id })
    assert.equal(active.messages.at(-1).text, '다음 요청')
    assert.equal(active.effort, 'high')
    await press('중지')
  } finally {
    await act(async () => screen.unmount())
  }
})

const backHandlers = new Set()
const rn = mocks['react-native']
Object.assign(rn, {
  FlatList: ({ data, renderItem }) =>
    React.createElement(
      'FlatList',
      null,
      data.map((item, index) =>
        React.createElement(React.Fragment, { key: index }, renderItem({ item, index })),
      ),
    ),
  BackHandler: {
    addEventListener: (name, fn) => {
      backHandlers.add(fn)
      return { remove: () => backHandlers.delete(fn) }
    },
  },
  useWindowDimensions: () => ({ width: 375, height: 740 }),
  AppState: { currentState: 'active', addEventListener: () => ({ remove() {} }) },
  StatusBar: 'StatusBar',
  KeyboardAvoidingView: 'KeyboardAvoidingView',
  Image: 'Image',
  ActivityIndicator: 'Spinner',
})
mocks['react-native-safe-area-context'] = { SafeAreaProvider: 'Provider', SafeAreaView: 'Safe' }
mocks['@react-native-async-storage/async-storage'] = { getItem: async () => null, setItem: async () => {} }
mocks['expo-camera'] = { useCameraPermissions: () => [{ granted: true }, null], CameraView: 'Camera' }
const { default: App } = require('../src/App.tsx')
const { TerminalPage } = require('../src/Terminal.tsx')
const { Files, Git } = require('../src/Workspace.tsx')
const { ApiError } = require('../src/protocol.ts')
async function mount(t, element) {
  let screen
  await act(async () => {
    screen = create(element)
  })
  t.after(async () => {
    await act(async () => screen.unmount())
  })
  const find = (label) =>
    screen.root
      .findAllByType('Pressable')
      .find(
        (n) =>
          n.props.accessibilityLabel === label ||
          n.findAllByType('Text').some((x) => x.props.children === label),
      )
  const tap = async (label) => {
    const node = find(label)
    assert.ok(node, label)
    assert.ok(!node.props.disabled, label)
    await act(async () => {
      node.props.onPress()
    })
  }
  const back = async () => {
    await act(async () => {
      assert.ok([...backHandlers].reverse().some((fn) => fn()))
    })
  }
  const update = async (next) => act(async () => screen.update(next))
  return { screen, find, tap, back, update }
}
test('project navigation cannot attach a different project to a prior chat', async (t) => {
  const { tap, find, back } = await mount(t, React.createElement(App))
  await tap('예시 대화 둘러보기')
  await tap('한글 입력 오류 수정')
  await tap('작업 메뉴')
  await tap('새 대화')
  await tap('Atlas')
  await tap('파일')
  await tap('src')
  await tap('TerminalView.tsx')
  assert.equal(find('경로 인용'), undefined)
  await back()
  assert.ok(find('TerminalView.tsx'))
  await back()
  assert.ok(find('src'))
  await back()
  await back()
  await back()
  await tap('작업 메뉴')
  await tap('파일 · 코드 인용')
  await tap('src')
  await tap('TerminalView.tsx')
  await tap('경로 인용')
  assert.ok(find('인용 제거'))
})
test('approval fields persist per request until resolution and the compact composer scrolls', async (t) => {
  const client = new Client(null, true),
    d = draft()
  const { active, trees } = await client.api('sync', { id: 'preview0' })
  const pending = [{ key: 'q1', label: 'Question', questions: [{ id: 'constructor', question: 'Name?' }] }]
  function chat(requests) {
    return React.createElement(Chat, {
      session: { ...active, pending: requests },
      draft: d,
      client,
      nav: { back() {} },
      tree: trees[0],
    })
  }
  const { screen, update } = await mount(t, chat(pending))
  const field = () => screen.root.findAllByType('TextInput')[0]
  await act(async () => field().props.onChangeText('draft value'))
  await update(null)
  await update(chat(pending))
  assert.equal(field().props.value, 'draft value')
  await act(async () =>
    screen.root
      .findAllByType('View')
      .find((n) => n.props.onLayout)
      .props.onLayout({ nativeEvent: { layout: { height: 190 } } }),
  )
  const tray = screen.root.findAllByType('ScrollView').find((x) => x.props.style?.maxHeight)
  assert.ok(tray.props.style.maxHeight <= 50)
  assert.equal(tray.findAllByType('TextInput').length, 0)
  await update(chat([]))
  assert.equal(d.answers.size, 0)
})
test('Android back closes a patch without clearing the commit message', async (t) => {
  const status = {
    branch: 'main',
    files: [{ index: 'M', worktree: '.', path: 'one' }],
    branches: [],
    stamp: 'v',
  }
  const client = { api: async (op) => (op === 'gitStatus' ? status : { text: '@@ -1 +1 @@\n+line' }) }
  const { screen, tap, back } = await mount(
    t,
    React.createElement(Git, {
      client,
      nav: { back: assert.fail },
      tree: { cwd: 'a', branch: 'main' },
      gitRevision: 0,
      refreshGit: assert.fail,
    }),
  )
  await act(async () => screen.root.findByType('TextInput').props.onChangeText('draft message'))
  await tap('M   one')
  await back()
  assert.equal(screen.root.findByType('TextInput').props.value, 'draft message')
})
test('terminal reattaches without replay, keeps rejected input and closes console on Back', async (t) => {
  const alerts = []
  t.mock.method(rn.Alert, 'alert', (_, message) => alerts.push(message))
  const ids = [],
    sent = []
  let reject = true
  const session = { id: 'original', name: 'shell', cols: 80, rows: 24 }
  const client = {
    api: async (op, b) => {
      if (op === 'terminal') {
        if (!b.sessionId) return { sessions: [session] }
        ids.push(b.sessionId)
        return { id: 'view' + ids.length, session, head: 0 }
      }
      if (b.input) {
        sent.push(b.input)
        if (reject) throw new ApiError('input rejected', 400)
      }
      return { events: [], exited: false, removed: false, info: {} }
    },
  }
  const page = (foreground) =>
    React.createElement(TerminalPage, { client, nav: { back: assert.fail }, tree: { cwd: 'a' }, foreground })
  const { screen, tap, update, back, find } = await mount(t, page(true))
  await tap('새 셸 열기')
  const field = () => screen.root.findByType('TextInput')
  await act(async () => field().props.onChangeText('한'.repeat(21846)))
  await tap('전송')
  assert.equal(sent.length, 0)
  await act(async () => field().props.onChangeText('test'))
  await tap('전송')
  assert.equal(field().props.value, 'test')
  assert.equal(alerts.length, 2)
  await update(page(false))
  await update(page(true))
  assert.deepEqual(ids, ['new', 'original'])
  assert.equal(field().props.value, 'test')
  assert.deepEqual(sent, ['test'])
  reject = false
  await tap('전송')
  assert.equal(field().props.value, '')
  await back()
  assert.ok(find('새 셸 열기'))
})

test('branch switch refreshes the PC tree cache and underlying project screen', async (t) => {
  const original = Client.prototype.api
  let disk = 'before',
    cached = 'before'
  const requests = []
  t.mock.method(Client.prototype, 'api', async function (op, args) {
    if (op === 'sync') {
      const data = await original.call(this, op, args)
      if (args.refresh) cached = disk
      data.trees[2].branch = cached
      data.pty = true
      return data
    }
    if (op === 'gitStatus') return { branch: disk, branches: [{ name: 'after' }], files: [], stamp: 'ok' }
    if (op === 'gitAction') {
      requests.push(args.action)
      return { id: 'job' }
    }
    if (op === 'gitResult') {
      disk = 'after'
      return { done: true }
    }
    throw Error(op)
  })
  t.mock.method(rn.Alert, 'alert', (_title, _body, buttons) => buttons?.at(-1).onPress())
  const { tap, screen, back } = await mount(t, React.createElement(App))
  await tap('예시 대화 둘러보기')
  await tap('프로젝트')
  await tap('Atlas')
  await tap('Git · 변경 및 브랜치')
  await tap('브랜치')
  await tap('after · 전환')
  assert.deepEqual(requests, ['switch'])
  await back()
  assert.ok(screen.root.findAllByType('Text').some((n) => n.props.children === 'after'))
})

test('external Git watch change reloads the branch once and refreshes the parent tree', async (t) => {
  let loads = 0
  const refreshed = []
  const client = {
    api: async (op) => {
      assert.equal(op, 'gitStatus')
      const branch = ++loads === 1 ? 'main' : 'other'
      return { branch, stamp: branch, files: [], branches: [] }
    },
  }
  const element = (watch) =>
    React.createElement(Git, {
      client,
      nav: { back: assert.fail },
      tree: { cwd: 'a', branch: 'main' },
      gitRevision: 0,
      watch,
      refreshGit: (reload) => refreshed.push(reload),
    })
  const { update, screen } = await mount(t, element('one'))
  await update(element('two'))
  await update(element('two'))
  assert.equal(loads, 2)
  assert.deepEqual(refreshed, [false])
  assert.ok(screen.root.findAllByType('Text').some((n) => String(n.props.children).includes('other')))
})

test('discard requires explicit confirmation and sends the inspected Git patch version', async (t) => {
  let confirmation
  t.mock.method(rn.Alert, 'alert', (_, body, buttons) => {
    if (buttons) confirmation = buttons
  })
  const actions = []
  const client = {
    async api(op, args) {
      if (op === 'gitStatus')
        return {
          branch: 'main',
          stamp: 'tree',
          files: [{ path: 'a', index: '.', worktree: 'M' }],
          branches: [],
        }
      if (op === 'gitPatch') {
        assert.equal(args.stamp, 'tree')
        return { version: 'inspected', text: '+changed' }
      }
      if (op === 'gitAction') {
        actions.push(args)
        return { id: 'job' }
      }
      assert.equal(op, 'gitResult')
      return { done: true }
    },
  }
  const { tap } = await mount(
    t,
    React.createElement(Git, {
      client,
      tree: { cwd: 'repo', branch: 'main' },
      nav: { back: assert.fail },
      refreshGit() {},
      gitRevision: 0,
    }),
  )
  await tap('M   a')
  await tap('변경 버리기')
  assert.equal(actions.length, 0)
  assert.equal(confirmation[0].style, 'cancel')
  assert.equal(confirmation[1].style, 'destructive')
  await act(async () => confirmation[1].onPress())
  assert.equal(actions.length, 1)
  assert.deepEqual([actions[0].action, actions[0].file, actions[0].version], ['discard', 'a', 'inspected'])
})

test('late diff data cannot overwrite a newly selected file', async (t) => {
  const stale = Promise.withResolvers()
  const client = {
    async api(op, { path }) {
      if (op === 'changes')
        return {
          files: [
            { name: 'one', new: true },
            { name: 'two', new: true },
            { name: 'image', binary: true },
          ],
        }
      return path === 'one' ? stale.promise : { text: '+fresh' }
    },
  }
  const { screen, tap, back, find } = await mount(
    t,
    React.createElement(Files, {
      client,
      tree: { cwd: 'a' },
      nav: { back: assert.fail },
      changes: true,
    }),
  )
  assert.ok(find('image   바이너리').props.disabled)
  await tap('one   신규')
  await back()
  await tap('two   신규')
  await act(async () => stale.resolve({ text: '+stale' }))
  const content = screen.root.findAllByType('Text').map((n) => n.props.children)
  assert.ok(content.includes('+fresh'))
  assert.ok(!content.includes('+stale'))
})

test('a terminal attachment that finishes after leaving the page is detached', async (t) => {
  const pending = Promise.withResolvers()
  const detach = []
  const client = {
    async api(op, args) {
      if (op === 'terminal') return args.sessionId ? pending.promise : { sessions: [] }
      detach.push([op, args])
    },
  }
  const { tap, update } = await mount(
    t,
    React.createElement(TerminalPage, {
      client,
      tree: { cwd: 'a' },
      nav: { back: assert.fail },
      foreground: true,
    }),
  )
  await tap('새 셸 열기')
  await update(null)
  await act(async () => pending.resolve({ id: 'old' }))
  assert.deepEqual(detach, [['termPoll', { viewId: 'old', detach: true }]])
})

test('a rejected native pairing never opens a workspace', async (t) => {
  const { Pair } = require('../src/Home.tsx')
  const errors = []
  t.mock.method(rn.Alert, 'alert', (_, message) => errors.push(message))
  const { tap, screen } = await mount(
    t,
    React.createElement(Pair, {
      bridge: {
        pair: async () => {
          throw Error('storage unavailable')
        },
      },
      join: assert.fail,
    }),
  )
  await tap('직접 연결 · 고급 설정')
  await act(async () => screen.root.findAllByType('TextInput').at(-1).props.onChangeText('test'))
  await tap('연결')
  assert.deepEqual(errors, ['storage unavailable'])
})

test('Android system Back leaves the pairing camera', async (t) => {
  const { Pair } = require('../src/Home.tsx')
  const { screen, tap, back, find } = await mount(
    t,
    React.createElement(Pair, { bridge: {}, join: assert.fail }),
  )
  await tap('QR 코드 스캔')
  assert.equal(screen.root.findAllByType('Camera').length, 1)
  await back()
  assert.ok(find('연결 링크 붙여넣기'))
})
for (const ack of [true, false])
  test('terminal write completed during suspension, acknowledged=' + ack, async (t) => {
    const session = { id: 'p', cols: 80, rows: 28, name: 'shell' }
    const result = { events: [], info: {}, exited: false, removed: false }
    let resolve,
      reject,
      attachments = 0,
      sends = 0
    const client = {
      api: async (op, b) => {
        if (op === 'terminal')
          return b.sessionId ? { session, id: String(++attachments), head: 0 } : { sessions: [session] }
        if (!b.input) return result
        sends++
        return new Promise((ok, err) => {
          resolve = ok
          reject = err
        })
      },
    }
    const page = (foreground) =>
      React.createElement(TerminalPage, {
        client,
        tree: { cwd: 'a' },
        nav: { back: assert.fail },
        foreground,
      })
    const { screen, tap, find, update } = await mount(t, page(true))
    const field = () => screen.root.findByType('TextInput')
    await tap('새 셸 열기')
    await act(async () => field().props.onChangeText('once'))
    await tap('전송')
    await update(page(false))
    await act(async () => {
      if (ack) resolve(result)
      else reject(Error('offline'))
    })
    await update(page(true))
    assert.equal(sends, 1)
    assert.equal(field().props.value, ack ? '' : 'once')
    assert.equal(!!find('확인했어요'), !ack)
    if (!ack) {
      assert.equal(find('전송').props.disabled, true)
      await tap('확인했어요')
      assert.equal(!!find('전송').props.disabled, false)
    }
  })

test('desktop theme migration stays stable after saving and a PC device link explains the mobile QR', async () => {
  const { savedTheme } = require('../src/ui.tsx')
  for (const [old, current] of Object.entries({
    Neutral: 'Charcoal',
    Charcoal: 'Black',
    Light: 'Paper',
    Graphite: 'Ink',
  })) {
    assert.equal(savedTheme(old), current)
    assert.equal(savedTheme(current, 2), current)
  }
  const client = new Client({
    pair() {
      throw Error('must not pair')
    },
  })
  await assert.rejects(client.pair('worky://device/abc'), /휴대폰용 QR/)
})
test('terminal preserves RGB, indexed backgrounds, bold and wide Korean characters', async () => {
  const { createTerminal } = require('../src/emulator.ts')
  const { styledLines } = require('../src/terminalInput.ts')
  const term = createTerminal(24, 4)
  try {
    await new Promise((resolve) => term.write('\x1b[1;38;2;17;34;51;48;5;196m가A\x1b[0mB', resolve))
    const [row] = styledLines(term.buffer.active)
    assert.equal(row[0].text, '가A')
    assert.equal(row[0].color, '#112233')
    assert.equal(row[0].bg, 'rgb(255,0,0)')
    assert.ok(row[0].bold)
    assert.equal(row[1].text, 'B')
    assert.equal(row[1].color, undefined)
  } finally {
    term.dispose()
  }
})
test('PC question uses option IDs and replaces an exclusive choice with a typed response', async (t) => {
  const { DesktopAsk } = require('../src/DesktopChat.tsx')
  let sent
  const request = {
    key: 'id',
    here: true,
    label: 'PC',
    questions: [
      {
        id: 'which',
        question: 'Which?',
        options: [
          { id: 'a', label: '첫째' },
          { id: 'b', label: '둘째' },
        ],
        other: true,
      },
    ],
  }
  const { screen, tap, find } = await mount(
    t,
    React.createElement(DesktopAsk, { request, draft: draft(), busy: false, answer: (v) => (sent = v) }),
  )
  assert.ok(find('답변 보내기').props.disabled)
  await tap('첫째')
  await tap('둘째')
  await tap('답변 보내기')
  assert.deepEqual(sent.answers[0].options, ['b'])
  await act(async () => screen.root.findByType('TextInput').props.onChangeText('custom'))
  await tap('답변 보내기')
  assert.deepEqual(sent.answers, [{ questionId: 'which', options: [], text: 'custom' }])
})
test('PC sleep only wakes in foreground, and does not send or overwrite a draft', async (t) => {
  const d = draft(),
    calls = []
  d.text = 'unsent'
  const client = {
    api: async (...args) => {
      calls.push(args)
      return {}
    },
  }
  const session = {
    id: 'pc:sleep',
    desktop: true,
    agent: 'claude',
    asleep: true,
    resumable: true,
    ready: false,
    models: [],
    queue: [],
    pending: [],
    messages: [],
    steps: [],
    model: 'pro',
  }
  const page = (foreground, changes = {}) =>
    React.createElement(Chat, {
      draft: d,
      session: { ...session, ...changes },
      client,
      nav: { back() {} },
      tree: { project: 'test' },
      refresh: async () => {},
      foreground,
    })
  const { update, find } = await mount(t, page(false))
  const wait = async () =>
    act(async () => {
      await new Promise((r) => setTimeout(r, 405))
    })
  await wait()
  assert.equal(calls.length, 0)
  await update(page(true))
  await wait()
  await update(page(true))
  await wait()
  assert.deepEqual(calls, [['connect', { id: 'pc:sleep' }]])
  await update(
    page(true, {
      asleep: false,
      ready: true,
      readable: true,
      can: ['send'],
      draftOnPc: true,
      models: [{ id: 'pro', efforts: [] }],
    }),
  )
  assert.ok(find('전송').props.disabled)
  assert.equal(d.text, 'unsent')
})
test('Markdown code is copied without the fence and tool output stays collapsed until opened', async (t) => {
  const { Timeline } = require('../src/Conversation.tsx')
  let copied
  const clipboard = mocks['expo-clipboard']
  clipboard.setStringAsync = async (value) => {
    copied = value
  }
  t.after(() => delete clipboard.setStringAsync)
  const rows = [
    { id: 'reply', text: '# Heading\n\n```ts\nconst x = 42\n```' },
    { id: 'tool', title: 'Build', output: 'output', status: 'done', at: 1 },
  ]
  const { tap, screen } = await mount(t, React.createElement(Timeline, { rows, agent: 'codex' }))
  await tap('코드 복사')
  assert.equal(copied, 'const x = 42\n')
  const output = () => screen.root.findAllByType('Text').some((n) => n.props.children === 'output')
  assert.equal(output(), false)
  await tap('Build · done')
  assert.equal(output(), true)
})
test('PC account chooser filters by agent and reads usage for the selected account', async (t) => {
  const { Accounts } = require('../src/Board.tsx')
  const calls = [],
    client = {
      api: async (op, body) => {
        calls.push([op, body])
        return op === 'accounts'
          ? {
              accounts: [
                { id: 'me', agent: 'codex', name: 'Current' },
                { id: 'other', agent: 'claude' },
              ],
            }
          : { primary: { usedPercent: 60 } }
      },
    }
  let chosen
  const { tap, screen } = await mount(
    t,
    React.createElement(Accounts, { client, agent: 'codex', choose: (id) => (chosen = id) }),
  )
  assert.equal(screen.root.findAllByType('Pressable').length, 2)
  await tap('계정 선택')
  await tap('사용량 확인')
  assert.equal(chosen, 'me')
  assert.deepEqual(calls.at(-1), ['usage', { account: 'me' }])
})

test('team changes target the displayed team and background boards suspend polling', async (t) => {
  const { Board } = require('../src/Board.tsx')
  const calls = []
  const client = {
    api: async (op, body) => {
      calls.push({ op, ...body })
      if (op === 'teamAction') return { queued: false }
      const teams = [
        { id: 'one', name: 'Alpha' },
        { id: 'two', name: 'Beta' },
      ]
      return { teams, team: { id: body.team || 'one', members: [], items: [], status: 'open' }, runs: [] }
    },
  }
  const page = (foreground) =>
    React.createElement(Board, { client, nav: { back() {} }, tree: { cwd: 'p', branch: 'main' }, foreground })
  const { screen, tap, update } = await mount(t, page(false))
  assert.equal(calls.length, 0)
  await update(page(true))
  await tap('Beta')
  await act(async () => screen.root.findByType('TextInput').props.onChangeText('Check'))
  await tap('추가')
  const req = calls.find((x) => x.op === 'teamAction')
  assert.equal(req.team, 'two')
  assert.equal(req.command.title, 'Check')
  assert.match(req.command.id, /^[a-f0-9]{32}$/)
})
test('parallel task answer carries the displayed decision, generation and attempt', async (t) => {
  const { Board } = require('../src/Board.tsx')
  const calls = []
  const client = {
    api: async (op, body) => {
      calls.push({ op, ...body })
      if (op === 'board')
        return { teams: [], runs: [{ id: 'run', title: 'Test', passed: 0, total: 1, status: 'running' }] }
      if (op === 'runAnswer') return {}
      return {
        title: 'Test',
        status: 'running',
        tasks: [
          {
            id: 'job',
            name: 'Job',
            status: 'waiting_input',
            attempt: { id: 'attempt', generation: 7, decision: { id: 'decision', question: 'next?' } },
          },
        ],
      }
    },
  }
  const { screen, tap, back, find } = await mount(
    t,
    React.createElement(Board, { client, nav: { back() {} }, tree: { cwd: 'p', branch: 'main' } }),
  )
  await tap('Test · 실행 중 · 0/1')
  await act(async () => screen.root.findByType('TextInput').props.onChangeText('go'))
  await tap('답변 보내기')
  const req = calls.find((x) => x.op === 'runAnswer')
  assert.deepEqual(
    [req.run, req.task, req.decision, req.attempt, req.generation, req.choice],
    ['run', 'job', 'decision', 'attempt', 7, 'go'],
  )
  await back()
  assert.ok(find('Test · 실행 중 · 0/1'))
})
test('truncated permission opens a terminal and a plain refusal needs no comment', async (t) => {
  const { DesktopAsk } = require('../src/DesktopChat.tsx')
  const d = draft()
  let accepted,
    terminal = false
  const render = (incomplete) =>
    React.createElement(DesktopAsk, {
      request: {
        key: 'r',
        here: true,
        incomplete,
        label: 'Command',
        detail: 'partial',
        options: [{ decision: 'deny', reply: true, id: 'no' }],
      },
      busy: false,
      draft: d,
      answer: (v) => (accepted = v),
      terminal: () => (terminal = true),
    })
  const { tap, find, update } = await mount(t, render(true))
  assert.equal(find('거절'), undefined)
  await tap('터미널에서 답변')
  assert.ok(terminal)
  await update(render(false))
  await tap('거절')
  assert.equal(accepted.choice, 'no')
  assert.equal(accepted.text, undefined)
})
test('project keeps its launch choice through PC disconnection and recovery', async (t) => {
  const { Project } = require('../src/Home.tsx')
  const calls = []
  const client = {
    api: async (op, body) => {
      calls.push([op, body])
      return { id: 'created' }
    },
  }
  const page = (available) =>
    React.createElement(Project, {
      client,
      tree: { cwd: 'project', project: 'P', branch: 'main' },
      nav: { open() {}, back() {} },
      prefs: { agent: 'codex' },
      data: { list: [], features: available ? { agents: ['codex'] } : undefined },
    })
  const { tap, find, update } = await mount(t, page(true))
  await update(page(false))
  assert.ok(find('대화 시작').props.disabled)
  await update(page(true))
  await tap('대화 시작')
  assert.equal(calls.at(-1)[0], 'pcCreate')
  await tap('모바일 전용')
  await update(page(false))
  await update(page(true))
  await tap('대화 시작')
  assert.equal(calls.at(-1)[0], 'create')
})
test('team retry keeps its original id after another action and releases it on success', async (t) => {
  const { Board } = require('../src/Board.tsx')
  t.mock.method(rn.Alert, 'alert', () => {})
  const commands = []
  const client = {
    api: async (op, body) => {
      if (op === 'teamAction') {
        commands.push(body.command)
        if (commands.length === 1) throw Error('response lost')
        return {}
      }
      return {
        teams: [{ id: 't', name: 'team' }],
        team: {
          id: 't',
          me: 'me',
          status: 'open',
          members: [],
          items: [{ id: 'one', title: 'work', state: 'open' }],
        },
        runs: [],
      }
    },
  }
  const { screen, tap } = await mount(
    t,
    React.createElement(Board, { client, tree: { cwd: 'p', branch: 'main' }, nav: { back() {} } }),
  )
  const enter = () => act(async () => screen.root.findByType('TextInput').props.onChangeText('task'))
  await enter()
  await tap('추가')
  await tap('내가 맡기')
  await tap('추가')
  assert.equal(commands[0].id, commands[2].id)
  assert.notEqual(commands[0].id, commands[1].id)
  await enter()
  await tap('추가')
  assert.notEqual(commands[0].id, commands[3].id)
})
test('PC interrupt follows required main and terminal-only asks and stale handoff never navigates', async (t) => {
  const d = draft(),
    pages = []
  let release
  const client = {
    api: async () =>
      new Promise((resolve) => {
        release = resolve
      }),
  }
  t.mock.method(rn.Alert, 'alert', (_title, _body, buttons) => buttons.at(-1).onPress())
  const session = {
    id: 'pc:one',
    terminalId: 'one',
    desktop: true,
    agent: 'claude',
    ready: true,
    busy: true,
    runId: 'turn',
    can: ['interrupt'],
    readable: true,
    models: [],
    queue: [],
    messages: [],
    steps: [],
    model: '',
  }
  const page = (props) =>
    React.createElement(Chat, {
      session: { ...session, pending: [{ key: 'r', native: true, here: true, label: 'request', ...props }] },
      tree: { cwd: 'project', project: 'P' },
      client,
      draft: d,
      nav: { go: (p) => pages.push(p), back() {} },
      pty: true,
      refresh: async () => {},
    })
  const { tap, find, update } = await mount(t, page({}))
  assert.ok(find('중지').props.disabled)
  await update(page({ taskId: 'child', here: false }))
  assert.ok(find('중지').props.disabled)
  await update(page({ taskId: 'child' }))
  assert.ok(!find('중지').props.disabled)
  await tap('터미널')
  assert.ok(release)
  await update(null)
  await act(async () => release({}))
  assert.deepEqual(pages, [])
})
test('Codex account panel offers usage without moving an existing conversation', async (t) => {
  const client = { api: async () => ({ accounts: [{ id: 'two', agent: 'codex', name: 'Other' }] }) }
  const session = {
    id: 'pc:one',
    desktop: true,
    agent: 'codex',
    account: 'one',
    canMoveAccount: true,
    limited: true,
    ready: true,
    readable: true,
    models: [],
    queue: [],
    messages: [],
    steps: [],
    pending: [],
    model: '',
  }
  const { tap, find } = await mount(
    t,
    React.createElement(Chat, {
      session,
      accounts: true,
      draft: draft(),
      client,
      tree: { project: 'P' },
      nav: { back() {} },
      refresh: async () => {},
    }),
  )
  await tap('계정 및 사용량')
  assert.ok(find('사용량 확인'))
  assert.equal(find('계정 선택'), undefined)
})

test('PC answer drafts survive a disconnected view and clear only after authoritative resolution', async (t) => {
  const d = draft()
  d.answers.set('q', new Map([['text:x', 'reply']]))
  const page = (readable, offline) =>
    React.createElement(Chat, {
      draft: d,
      nav: { back() {} },
      tree: { project: 'p' },
      client: {},
      refresh: async () => {},
      session: {
        id: 'pc:1',
        desktop: true,
        ready: true,
        agent: 'codex',
        readable,
        offline,
        models: [],
        queue: [],
        messages: [],
        steps: [],
        pending: [],
        model: '',
      },
    })
  const { update } = await mount(t, page(false, true))
  await update(page(false, false))
  assert.equal(d.answers.get('q').get('text:x'), 'reply')
  await update(page(true, false))
  assert.equal(d.answers.has('q'), false)
})
test('parallel history can advance a page and go back to the newest', async (t) => {
  const { Board } = require('../src/Board.tsx')
  const client = {
    api: async (op, p) => ({
      teams: [],
      runs: [{ id: 'r', status: 'running', title: p.before ? 'Older' : 'Latest', total: 1, passed: 0 }],
      next: p.before ? undefined : 17,
    }),
  }
  const { tap, find } = await mount(
    t,
    React.createElement(Board, { client, nav: { back() {} }, tree: { cwd: 'p', branch: 'main' } }),
  )
  await tap('이전 작업')
  assert.ok(find('Older · 실행 중 · 0/1'))
  await tap('더 최근 작업')
  assert.ok(find('Latest · 실행 중 · 0/1'))
})
test('resuming a held queue forwards the accepted session to activity tracking', async (t) => {
  const d = draft(),
    accepted = []
  const session = {
    id: 'm',
    agent: 'codex',
    limited: true,
    ready: true,
    models: [],
    queue: [{ id: 'a', text: 'next' }],
    messages: [],
    steps: [],
    pending: [],
    model: '',
  }
  const client = {
    api: async (op, args) => {
      assert.equal(op, 'resumeQueue')
      assert.equal(args.key, 'a')
      return { ...session, busy: true }
    },
  }
  const { tap } = await mount(
    t,
    React.createElement(Chat, {
      session,
      client,
      draft: d,
      tree: { project: 'P' },
      nav: { back() {} },
      refresh: async () => {},
      sent: (r) => accepted.push(r),
    }),
  )
  await tap('보류된 예약 재개')
  assert.equal(accepted[0].busy, true)
})

test('PC composer keeps separate drafts for conversations sharing the same terminal', async (t) => {
  const api = Client.prototype.api
  let conversation = 'A'
  t.mock.method(Client.prototype, 'api', async function (op, args) {
    const r = await api.call(this, op, args)
    if (op === 'sync' && r.active)
      r.active = {
        ...r.active,
        desktop: true,
        readable: true,
        conversation,
        terminalId: 'shared',
        can: ['send'],
      }
    return r
  })
  const { tap, back, screen } = await mount(t, React.createElement(App))
  await tap('예시 대화 둘러보기')
  const open = () => tap('한글 입력 오류 수정')
  const editor = () => screen.root.findAllByType('TextInput').find((n) => n.props.maxLength === 16000)
  await open()
  await act(async () => editor().props.onChangeText('only A'))
  await back()
  conversation = 'B'
  await open()
  assert.equal(editor().props.value, '')
  await back()
  conversation = 'A'
  await open()
  assert.equal(editor().props.value, 'only A')
})
test('expired Claude limit readings are hidden', async (t) => {
  const { Accounts } = require('../src/Board.tsx')
  const client = {
    api: async (op) =>
      op === 'accounts'
        ? { accounts: [{ id: 'claude', agent: 'claude' }] }
        : { at: '2026-01-01T00:00:00Z', primary: { usedPercent: 100, resetsAt: 1234 } },
  }
  const { screen, tap } = await mount(t, React.createElement(Accounts, { client }))
  await tap('사용량 확인')
  assert.ok(screen.root.findAllByType('Text').some((n) => n.props.children === '사용량 정보가 없어요.'))
})
test('Claude usage expires while its panel stays open without a parent refresh', async (t) => {
  const { Accounts } = require('../src/Board.tsx')
  const client = {
    api: async (op) =>
      op === 'accounts'
        ? { accounts: [{ id: 'claude', agent: 'claude' }] }
        : { primary: { usedPercent: 100, resetsAt: Date.now() + 150 } },
  }
  const { screen, tap } = await mount(t, React.createElement(Accounts, { client }))
  await tap('사용량 확인')
  const expired = () =>
    screen.root.findAllByType('Text').some((n) => n.props.children === '사용량 정보가 없어요.')
  assert.equal(expired(), false)
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 225))
  })
  assert.equal(expired(), true)
})
