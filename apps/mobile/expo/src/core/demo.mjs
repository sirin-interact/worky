// Local walkthrough. It has no credentials, filesystem access, or network calls.
// Hermes may not provide structuredClone. Demo data only contains JSON values.
const clone = (value) => JSON.parse(JSON.stringify(value))
const trees = [
  { project: 'Worky', cwd: 'worky', branch: 'fix/ime-resize' },
  { project: 'Worky', cwd: 'sidebar', branch: 'feat/session-order' },
  { project: 'Atlas', cwd: 'atlas', branch: 'main' },
]
const models = {
  agy: [{ id: 'agy', label: 'Gemini', efforts: ['low', 'medium', 'high', 'xhigh'], image: true }],
  codex: [{ id: 'codex', label: 'Codex', efforts: ['low', 'medium', 'high', 'xhigh'], image: true }],
  claude: [
    { id: 'sonnet', label: 'Sonnet', efforts: ['low', 'medium', 'high', 'xhigh', 'max'], image: true },
  ],
  gemini: [{ id: 'auto', label: 'Gemini', efforts: [], image: true }],
}
const start = Date.now()
const list = [
  [
    '한글 입력 오류 수정',
    'codex',
    0,
    '한글을 입력하고 엔터를 누르면 마지막 글자가 두 번 전송돼. 고쳐 줘.',
    '한글 조합 중 발생하는 Enter 이벤트를 걸러냈어요. 마지막 글자가 한 번만 전송됩니다.',
  ],
  [
    '세션 상태 정렬',
    'claude',
    1,
    '답변이 필요한 대화를 먼저 보여 줘.',
    '목록 순서를 변경했어요. 테스트 실행을 승인해 주세요.',
  ],
  [
    '검색 결과 필터',
    'gemini',
    2,
    '프로젝트별 검색 필터를 추가해 줘.',
    '필터를 추가하고 테스트를 확인하고 있어요.',
  ],
  [
    '원격 연결 재시도',
    'codex',
    0,
    '네트워크 연결을 복구해 줘.',
    '마지막으로 읽은 위치부터 이어서 표시합니다.',
  ],
].map(([name, agent, i, prompt, text], n) => ({
  id: 'preview' + n,
  name,
  cwd: trees[i].cwd,
  agent,
  model: models[agent][0].id,
  models: models[agent],
  effort: agent === 'gemini' ? '' : 'medium',
  busy: n === 1 || n === 2,
  updated: start - 180000 * n,
  pending:
    n === 1
      ? [{ key: 'demo', label: '명령 실행 요청', choices: ['decline', 'accept'], detail: 'pnpm test' }]
      : [],
  messages: [{ mine: true, text: prompt }, { text }],
  steps:
    n === 0
      ? [
          { title: 'TerminalView.tsx 수정', status: 'completed', at: start - 42000 },
          { title: 'pnpm test', status: 'completed', at: start, output: '24 tests passed' },
        ]
      : [],
  ready: n !== 3,
  steer: agent === 'codex',
  queue: [],
  version: 1,
}))
const files = [
  { name: 'src/TerminalView.tsx', add: 1, del: 0 },
  { name: 'src/input.test.ts', add: 2, del: 0 },
]
const source = [
  'function onEnter(e: KeyboardEvent) {\n  if (e.isComposing) return\n  send(input.value)\n}',
  'enter({ isComposing: true })\nexpect(send).not.toHaveBeenCalled()',
]
let revision = 1
function update(f) {
  revision++
  f.version++
  f.updated = Date.now()
}
const timers = new Map()
function finish(f, text) {
  clearTimeout(timers.get(f))
  timers.delete(f)
  f.busy = false
  f.messages.push({ text })
  if (f.queue.length) simulate(f, f.queue.shift())
  update(f)
}
function schedule(f) {
  if (timers.has(f) || f.pending.length) return
  timers.set(
    f,
    setTimeout(() => {
      finish(f, '미리보기에서 요청을 확인했어요. 실제 작업은 PC 연결 후 실행됩니다.')
    }, 6000),
  )
}
function simulate(f, m) {
  f.busy = true
  f.model = m.model
  f.effort = m.effort
  f.messages.push({ mine: true, text: (m.photo ? '[사진] ' : '') + m.text })
  schedule(f)
}
export async function demo(b) {
  const f = list.find((x) => x.id === b.id)
  switch (b.op) {
    case 'sync':
      return clone({
        trees,
        revision,
        host: '예시 PC',
        list: list.map((x) => ({
          ...x,
          last: x.messages[x.messages.length - 1]?.text,
          waiting: x.pending.length,
        })),
        active: f,
      })
    case 'create': {
      const model = models[b.agent][0]
      const next = {
        id: 'demo' + revision,
        name: '새 대화',
        cwd: b.cwd,
        agent: b.agent,
        models: models[b.agent],
        model: model.id,
        effort: model.efforts[1] || '',
        ready: true,
        steer: b.agent === 'codex',
        messages: [],
        steps: [],
        queue: [],
        pending: [],
        version: 0,
      }
      list.unshift(next)
      update(next)
      return clone(next)
    }
    case 'connect':
      f.ready = true
      break
    case 'changes':
      return { files: b.cwd === 'worky' ? files : [] }
    case 'files':
      if (!b.path) return { entries: [{ dir: true, name: 'src' }] }
      if (b.path === 'src') return { entries: files.map((x) => ({ name: x.name.slice(4) })) }
      return { text: source[files.findIndex((x) => x.name === b.path)] }
    case 'diff':
      return {
        text:
          b.path === files[0].name
            ? '@@ -84,3 +84,4 @@\n function onEnter(e: KeyboardEvent) {\n+  if (e.isComposing) return\n   send(input.value)\n }'
            : '@@ -0,0 +1,2 @@\n+' + source[1].replace('\n', '\n+'),
      }
    case 'send':
      if (!f.messages.length) f.name = b.text.slice(0, 26)
      if (b.mode === 'queue' && f.busy) {
        if (f.queue.length >= 8) throw Error('예약은 8건까지 가능합니다.')
        f.queue.push({ ...b, id: 'q' + revision })
        schedule(f)
      } else simulate(f, b)
      break
    case 'cancel':
      f.queue = f.queue.filter((q) => q.id !== b.key)
      break
    case 'answer':
      f.pending = []
      finish(f, b.value === 'accept' ? '테스트를 승인했어요.' : '실행을 거절했어요.')
      return clone(f)
    case 'stop':
      clearTimeout(timers.get(f))
      timers.delete(f)
      f.queue = []
      f.pending = []
      f.busy = false
      f.messages.push({ text: '작업을 중지했어요.' })
      break
    default:
      throw Error('PC 연결이 필요합니다.')
  }
  update(f)
  return clone(f)
}
