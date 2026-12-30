import React, { useEffect, useRef, useState } from 'react'
import { View } from 'react-native'
import * as Crypto from 'expo-crypto'
import type { Client, Tree, Agent } from './protocol'
import type { Nav } from './App'
import {
  Header,
  Panel,
  Page,
  Txt,
  Field,
  Button,
  s,
  confirm,
  useTask,
  errorText,
  useColors,
  useInnerBack,
} from './ui'

type Account = { id: string; agent: Agent; name: string; state: string; plan: string }
type Window = { usedPercent: number | null; resetsAt?: number }
type Usage = { primary?: Window; secondary?: Window; at?: string }
function resetTime(w?: Window) {
  const at = w?.resetsAt
  return at ? (at < 1e12 ? at * 1000 : at) : Infinity
}
export function Accounts({
  client,
  agent,
  selected,
  choose,
}: {
  client: Client
  agent?: Agent
  selected?: string
  choose?: (id: string) => void
}) {
  const [rows, set] = useState<Account[]>(),
    [error, show] = useState(''),
    [usage, save] = useState<Record<string, Usage>>({})
  const { run, busy } = useTask(),
    c = useColors()
  useEffect(() => {
    let live = true
    client
      .api<{ accounts: Account[] }>('accounts')
      .then((r) => {
        if (live) set(r.accounts)
      })
      .catch((e) => {
        if (live) show(errorText(e))
      })
    return () => {
      live = false
    }
  }, [client])
  const [, redraw] = useState(0)
  const now = Date.now()
  const next = Math.min(
    ...Object.values(usage)
      .flatMap((info) => [resetTime(info.primary), resetTime(info.secondary)])
      .filter((at) => at > now),
  )
  useEffect(() => {
    if (!Number.isFinite(next)) return
    const timer = setTimeout(
      () => redraw((value) => value + 1),
      Math.max(1, Math.min(2_147_483_647, next - Date.now())),
    )
    return () => clearTimeout(timer)
  })
  const list = rows?.filter((a) => !agent || a.agent === agent)
  return (
    <View style={{ gap: 8 }}>
      <Txt bold>PC 계정</Txt>
      {!!error && <Txt color={c.red}>{error}</Txt>}
      {!error && !list && <Txt small>계정 확인 중…</Txt>}
      {list?.length === 0 && <Txt small>PC에서 계정을 추가하세요.</Txt>}
      {list?.map((a) => {
        const info = usage[a.id]
        const windows = [info?.primary, info?.secondary].map((w) => (resetTime(w) <= now ? undefined : w))
        return (
          <Panel key={a.id}>
            <Txt bold>{[a.agent, a.name, a.plan].filter(Boolean).join(' · ')}</Txt>
            <View style={s.wrap}>
              {choose && (
                <Button
                  active={selected === a.id}
                  disabled={busy || selected === a.id || a.state === 'signed_out'}
                  label={
                    selected === a.id ? '선택됨' : a.state === 'signed_out' ? '로그인 필요' : '계정 선택'
                  }
                  onPress={() => choose(a.id)}
                />
              )}
              <Button
                label="사용량 확인"
                disabled={busy}
                onPress={() =>
                  run(async () => {
                    const r = await client.api<Usage>('usage', { account: a.id })
                    save((old) => ({ ...old, [a.id]: r }))
                  })
                }
              />
            </View>
            {!!info?.at && <Txt small>관측 시각 · {new Date(info.at).toLocaleString()}</Txt>}
            {info &&
              windows.map((w, i) =>
                w && w.usedPercent != null ? (
                  <View key={i} style={{ gap: 5 }}>
                    <Txt small>
                      {i ? '주간' : '단기'} · {Math.round(w.usedPercent)}% 사용
                      {w.resetsAt
                        ? ' · ' +
                          new Date(w.resetsAt < 1e12 ? w.resetsAt * 1000 : w.resetsAt).toLocaleString() +
                          ' 초기화'
                        : ''}
                    </Txt>
                    <View style={{ height: 5, borderRadius: 3, backgroundColor: c.line }}>
                      <View
                        style={{
                          height: 5,
                          borderRadius: 3,
                          width: (Math.max(0, Math.min(100, w.usedPercent)) + '%') as `${number}%`,
                          backgroundColor: w.usedPercent >= 100 ? c.red : c.accent,
                        }}
                      />
                    </View>
                  </View>
                ) : null,
              )}
            {info && windows.every((w) => w?.usedPercent == null) && <Txt small>사용량 정보가 없어요.</Txt>}
          </Panel>
        )
      })}
    </View>
  )
}

type Item = {
  id: string
  title: string
  body: string
  state: string
  owner: string
  branch: string
  textRev: number
  notes: { id: string; by: string; text: string }[]
}
type Brief = { id: string; title: string; status: string; passed: number; total: number }
type Data = {
  next?: number
  teams: { id: string; name: string }[]
  team?: {
    id: string
    me: string
    status: string
    items: Item[]
    members: { id: string; name: string; online?: boolean }[]
    pending?: string[]
  }
  runs: Brief[]
}
type Run = {
  title: string
  status: string
  limited?: string[]
  updates?: { seq: number; from: string; message: string }[]
  tasks: {
    id: string
    name: string
    status: string
    reason?: string
    attempt?: {
      id: string
      generation: number
      sessionId?: string
      changes?: string[]
      summary?: string
      outputSHA?: string
      verify?: string
      verifyLog?: string
      moreChanges?: boolean
      decision?: { id: string; question: string; artifactId?: string; manual?: boolean }
    }
  }[]
}
function RunQuestion({
  client,
  cwd,
  run,
  task,
  refresh,
}: {
  client: Client
  cwd: string
  run: string
  task: Run['tasks'][number]
  refresh: () => void
}) {
  const [text, edit] = useState('')
  const { busy, run: submit } = useTask()
  const retry = useRef({ value: '', id: '' })
  const a = task.attempt!,
    d = a.decision!
  function send(value: string) {
    if (!value.trim() || busy) return
    if (value !== retry.current.value) retry.current = { value, id: uuid() }
    submit(async () => {
      await client.api('runAnswer', {
        cwd,
        run,
        task: task.id,
        attempt: a.id,
        generation: a.generation,
        decision: d.id,
        artifact: d.artifactId,
        choice: value,
        commandId: retry.current.id,
        confirmed: true,
      })
      edit('')
      refresh()
    })
  }
  return (
    <View style={{ gap: 8 }}>
      {d.artifactId ? (
        <>
          <Txt bold>검증된 커밋을 승인할까요?</Txt>
          <Txt selectable>{d.artifactId}</Txt>
          {!!a.verify && <Txt selectable>{a.verify}</Txt>}
          {!!a.verifyLog && (
            <Txt selectable small>
              {a.verifyLog}
            </Txt>
          )}
          <View style={s.wrap}>
            <Button
              disabled={busy}
              danger
              label="반려"
              onPress={() => confirm('커밋을 반려할까요?', d.artifactId!, () => send('reject'))}
            />
            <Button
              disabled={busy}
              primary
              label="커밋 승인"
              onPress={() => confirm('이 커밋을 승인할까요?', d.artifactId!, () => send('approve'))}
            />
          </View>
        </>
      ) : (
        <>
          <Txt bold>{d.question}</Txt>
          {d.manual && <Txt small>답변은 기록으로만 남고 작업 터미널에 전달되지 않아요.</Txt>}
          <Field editable={!busy} value={text} onChangeText={edit} placeholder="직접 답변" />
          <Button
            primary
            disabled={busy || !text.trim()}
            label={d.manual ? '기록' : '답변 보내기'}
            onPress={() => send(text.trim())}
          />
        </>
      )}
    </View>
  )
}
const states: Record<string, string> = {
  open: '할 일',
  doing: '진행 중',
  done: '완료',
  running: '실행 중',
  passed: '통과',
  failed: '실패',
  waiting_input: '답변 필요',
  ready: '시작 대기',
  blocked: '선행 작업 대기',
  succeeded: '완료',
  attention: '확인 필요',
  cancelled: '취소됨',
  verifying: '검증 중',
  awaiting_approval: '승인 대기',
  draft: '초안',
}
const label = (v: string) => states[v] || v
const uuid = () => Crypto.randomUUID().replaceAll('-', '')
type Command = {
  kind: string
  itemId?: string
  title?: string
  text?: string
  body?: string
  expect?: number
  branch?: string
}
function TaskCard({
  item,
  team,
  busy,
  send,
  branch,
}: {
  item: Item
  team: NonNullable<Data['team']>
  busy: boolean
  send: (cmd: Command, done?: () => void) => void
  branch: string
}) {
  const [open, set] = useState(false),
    [note, write] = useState('')
  const member = (id: string) => team.members.find((m) => m.id === id)?.name || '팀원'
  const mine = item.owner === team.me,
    can = !item.owner || mine
  const action = (kind: string, name: string) => (
    <Button
      disabled={busy}
      label={name}
      onPress={() =>
        send({ kind, itemId: item.id, ...(kind === 'claim' && branch !== 'HEAD' ? { branch } : {}) })
      }
    />
  )
  return (
    <Panel>
      <Txt small>
        {[label(item.state), item.owner && (mine ? '나' : member(item.owner)), item.branch]
          .filter(Boolean)
          .join(' · ')}
      </Txt>
      <Txt bold>{item.title}</Txt>
      {!!item.body && <Txt selectable>{item.body}</Txt>}
      <View style={s.wrap}>
        {item.state === 'done' ? (
          action('reopen', '다시 열기')
        ) : (
          <>
            {item.state === 'open' && action('claim', '내가 맡기')}
            {mine && action('release', '맡기 취소')}
            {can && action('done', '완료')}
          </>
        )}
        <Button label={'댓글 ' + (item.notes?.length || 0)} onPress={() => set(!open)} />
      </View>
      {open && (
        <>
          {item.notes?.map((n) => (
            <Txt key={n.id} selectable>
              {member(n.by)} · {n.text}
            </Txt>
          ))}
          <Field value={note} editable={!busy} onChangeText={write} placeholder="댓글 입력" />
          <Button
            disabled={busy || !note.trim()}
            label="댓글 추가"
            onPress={() => send({ kind: 'note', text: note.trim(), itemId: item.id }, () => write(''))}
          />
        </>
      )}
    </Panel>
  )
}
export function Board({
  client,
  tree,
  nav,
  foreground = true,
}: {
  client: Client
  tree: Tree
  nav: Nav
  foreground?: boolean
}) {
  const { cwd } = tree,
    c = useColors(),
    { busy, run } = useTask()
  const [team, select] = useState(''),
    [data, set] = useState<Data>(),
    [pages, turn] = useState<number[]>([0]),
    [runId, open] = useState(''),
    [detail, show] = useState<Run>(),
    [error, report] = useState(''),
    [tick, bump] = useState(0),
    [title, edit] = useState(''),
    [notice, say] = useState('')
  const refresh = () => bump((v) => v + 1)
  const back = () => {
    if (runId) {
      open('')
      show(undefined)
    } else nav.back()
  }
  useInnerBack(!!runId, back)
  useEffect(() => {
    if (!foreground) return
    let live = true,
      loading = false
    const read = async () => {
      if (loading) return
      loading = true
      try {
        if (runId) {
          const r = await client.api<Run>('runDetail', { cwd, run: runId })
          if (live) show(r)
        } else {
          const result = await client.api<Data>('board', { cwd, team, before: pages.at(-1) })
          if (live) {
            set(result)
            if (!team && result.team) select(result.team.id)
          }
        }
        if (live) report('')
      } catch (e) {
        if (live) report(errorText(e))
      } finally {
        loading = false
      }
    }
    void read()
    const timer = setInterval(read, 6000)
    return () => {
      live = false
      clearInterval(timer)
    }
  }, [client, cwd, runId, team, tick, foreground, pages])
  const current = !team || data?.team?.id === team ? data?.team : undefined
  const pending = useRef(new Map<string, string>()).current
  const send = (cmd: Command, done?: () => void) =>
    run(async () => {
      const key = JSON.stringify([current?.id, cmd])
      // Only creates and notes need a durable ID after a lost reply.
      // State transitions are idempotent on the host and can recur after an undo.
      const reusable = cmd.kind === 'add' || cmd.kind === 'note'
      const id = reusable ? (pending.get(key) ?? uuid()) : uuid()
      if (reusable) pending.set(key, id)
      const result = await client.api<{ queued: boolean }>('teamAction', {
        cwd,
        team: current?.id,
        command: { ...cmd, id },
      })
      pending.delete(key)
      done?.()
      say(result.queued ? 'PC에서 팀 동기화를 기다리고 있어요.' : '변경을 저장했어요.')
      refresh()
    })
  return (
    <>
      <Header
        title={runId ? '병렬 작업' : '팀 및 병렬 작업'}
        sub={tree.project + ' · ' + tree.branch}
        back={back}
      >
        <Button icon="refresh-cw" only label="새로고침" onPress={refresh} />
      </Header>
      <Page>
        {!!error && <Txt color={c.red}>{error}</Txt>}
        {runId ? (
          detail ? (
            <>
              <Txt bold>
                {detail.title} · {label(detail.status)}
              </Txt>
              {!!detail.limited?.length && (
                <Txt color={c.gold}>
                  {detail.limited.join(', ')} 사용 한도에 도달했어요. 한도가 풀리면 실패한 작업을 재시도해
                  대기열을 재개하세요.
                </Txt>
              )}
              {detail.tasks.map((t) => {
                const a = t.attempt
                return (
                  <Panel key={t.id}>
                    <Txt small color={t.status === 'failed' ? c.red : c.accent}>
                      {label(t.status)}
                    </Txt>
                    <Txt bold>{t.name}</Txt>
                    {!!t.reason && <Txt>{t.reason}</Txt>}
                    {!!a?.summary && <Txt selectable>{a.summary}</Txt>}
                    {!!a?.outputSHA && (
                      <Txt small selectable>
                        {a.outputSHA.slice(0, 10)}
                      </Txt>
                    )}
                    {!!a?.changes?.length && (
                      <Txt small selectable>
                        {a.changes.join('\n')}
                      </Txt>
                    )}
                    {a?.moreChanges && (
                      <Txt small>변경 파일 일부만 표시했어요. 전체 목록은 PC에서 확인하세요.</Txt>
                    )}
                    {a?.decision && (
                      <RunQuestion key={a.decision.id} {...{ client, cwd, refresh }} run={runId} task={t} />
                    )}
                    {a?.sessionId && <Button label="대화 열기" onPress={() => nav.open(a.sessionId!)} />}
                    {a && t.status === 'failed' && (
                      <Button
                        label="재시도"
                        disabled={busy}
                        onPress={() =>
                          confirm('실패한 작업을 재시도할까요?', t.name, () =>
                            run(async () => {
                              await client.api('retryTask', {
                                cwd,
                                run: runId,
                                task: t.id,
                                attempt: a.id,
                                generation: a.generation,
                                commandId: uuid(),
                                confirmed: true,
                              })
                              refresh()
                            }),
                          )
                        }
                      />
                    )}
                  </Panel>
                )
              })}
              {detail.updates?.map((u) => (
                <Txt small key={u.seq}>
                  {u.from} · {u.message}
                </Txt>
              ))}
            </>
          ) : (
            !error && <Txt>불러오는 중…</Txt>
          )
        ) : data ? (
          <>
            <Txt bold>병렬 작업</Txt>
            {!data.runs.length && <Txt small>PC에서 시작한 병렬 작업이 없어요.</Txt>}
            {data.runs.map((r) => (
              <Button
                key={r.id}
                label={r.title + ' · ' + label(r.status) + ' · ' + r.passed + '/' + r.total}
                onPress={() => open(r.id)}
              />
            ))}
            <View style={s.wrap}>
              {pages.length > 1 && (
                <Button label="더 최근 작업" onPress={() => turn((p) => p.slice(0, -1))} />
              )}
              {!!data.next && (
                <Button
                  label="이전 작업"
                  disabled={pages.includes(data.next)}
                  onPress={() => turn((p) => [...p, data.next!])}
                />
              )}
            </View>
            <Txt bold>팀 할 일</Txt>
            <View style={s.wrap}>
              {data.teams.map((t) => (
                <Button
                  key={t.id}
                  active={t.id === current?.id}
                  disabled={busy}
                  label={t.name}
                  onPress={() => {
                    if (t.id !== current?.id) {
                      select(t.id)
                      set(undefined)
                      edit('')
                      say('')
                    }
                  }}
                />
              ))}
            </View>
            {current ? (
              <>
                <Txt small>
                  {current.status === 'open' ? '연결됨' : current.status} ·{' '}
                  {current.members.map((m) => (m.online ? '● ' : '○ ') + m.name).join(', ')}
                </Txt>
                <View style={s.row}>
                  <Field
                    style={s.flex}
                    editable={!busy}
                    value={title}
                    onChangeText={edit}
                    placeholder="새 할 일"
                  />
                  <Button
                    label="추가"
                    primary
                    disabled={busy || !title.trim()}
                    onPress={() => send({ kind: 'add', title: title.trim() }, () => edit(''))}
                  />
                </View>
                {!!notice && <Txt small>{notice}</Txt>}
                {current.pending?.map((p, i) => (
                  <Txt small key={i} color={c.gold}>
                    {p}
                  </Txt>
                ))}
                {current.items.map((item) => (
                  <TaskCard
                    key={current.id + item.id}
                    {...{ item, busy, send }}
                    team={current}
                    branch={tree.branch}
                  />
                ))}
              </>
            ) : (
              <Txt small>PC에서 프로젝트에 팀을 연결하세요.</Txt>
            )}
          </>
        ) : (
          !error && <Txt>불러오는 중…</Txt>
        )}
      </Page>
    </>
  )
}
