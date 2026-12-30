import React, { useEffect, useRef, useState } from 'react'
import { Text, FlatList, ScrollView, View } from 'react-native'
import { toByteArray } from 'base64-js'
import { createTerminal } from './emulator'
import { queryReplies, summary } from './core/pty.mjs'
import { styledLines, type Span, fitsInput } from './terminalInput'
import { useInnerBack } from './ui'
import { Client, type Tree, ApiError } from './protocol'
import type { Nav } from './App'
import { Button, Field, Header, Page, s, Txt, useTask, useColors, mono, confirm, fail } from './ui'

type Shell = {
  id: string
  title?: string
  name: string
  cols: number
  rows: number
  status: string
  managed?: boolean
  asleep?: boolean
  limited?: boolean
  conversation?: boolean
}
type Attachment = { id: string; head: number; session: Shell }
type Reply = { offset: number; data: string }
type Frame = { type: string; cols: number; rows: number; offset: number; payload?: string }
type Result = { events: Frame[]; exited: boolean; removed: boolean; info: Partial<Shell> }
type Props = { client: Client; nav: Nav; tree: Tree; foreground: boolean; initial?: string }
export function TerminalPage({ client, nav, tree, foreground, initial }: Props) {
  const [list, setList] = useState<Shell[]>([]),
    [view, setView] = useState<Attachment>()
  const { run, busy } = useTask(),
    live = useRef(true)
  const cwd = tree.cwd
  function load() {
    run(async () => {
      const r = await client.api<{ sessions: Shell[] }>('terminal', { cwd })
      setList(r.sessions)
    })
  }
  function attach(sessionId: string) {
    run(async () => {
      const result = await client.api<Attachment>('terminal', { cwd, sessionId })
      if (!live.current) {
        detach(client, result.id)
        return
      }
      setView(result)
    })
  }
  useEffect(() => {
    live.current = true
    if (initial) attach(initial)
    else load()
    return () => {
      live.current = false
    }
  }, [])
  function close() {
    setView(undefined)
    load()
  }
  useInnerBack(!!view, close)
  if (view) return <Console {...{ view, client, foreground, cwd }} back={close} replace={setView} />
  return (
    <>
      <Header title="터미널" sub={tree.branch} back={nav.back}>
        <Button only label="새로고침" icon="refresh-cw" onPress={load} />
      </Header>
      <Page>
        <Button label="새 셸 열기" icon="plus" primary disabled={busy} onPress={() => attach('new')} />
        {list.map((item) => (
          <Button key={item.id} label={summary(item)} onPress={() => attach(item.id)} disabled={busy} />
        ))}
      </Page>
    </>
  )
}
function detach(client: Client, viewId: string) {
  void client.api('termPoll', { viewId, detach: true }).catch(() => {})
}
function Console({
  view,
  client,
  foreground,
  back,
  cwd,
  replace,
}: {
  cwd: string
  replace: (view: Attachment) => void
  view: Attachment
  client: Client
  foreground: boolean
  back: () => void
}) {
  const [lines, show] = useState<Span[][]>([]),
    [input, set] = useState(''),
    [size, zoom] = useState(13)
  const [state, update] = useState({
    info: view.session,
    exited: view.session.status === 'exited',
    removed: false,
  })
  const [failed, stop] = useState(false),
    { busy, run } = useTask(),
    c = useColors()
  const [ready, setReady] = useState(false)
  const [attempt, retry] = useState(0)
  const [sending, setSending] = useState(false)
  const [uncertain, setUncertain] = useState(false)
  const writePending = useRef(false)
  const send = useRef<(input?: string, typed?: boolean) => void>(() => {}),
    list = useRef<FlatList<Span[]>>(null),
    follow = useRef(true)
  const viewId = view.id
  const attached = useRef(true)
  useEffect(() => {
    // Leave the actual shell running, but drop its short-lived view while
    // suspended. Reattach by session ID and never replay pending writes.
    setReady(false)
    if (!foreground) {
      if (attached.current) detach(client, viewId)
      attached.current = false
      return
    }
    stop(false)
    if (!attached.current) {
      let cancelled = false
      void client
        .api<Attachment>('terminal', { cwd, sessionId: view.session.id })
        .then((result) => {
          if (cancelled) {
            detach(client, result.id)
            return
          }
          attached.current = true
          replace(result)
        })
        .catch((error) => {
          if (!cancelled) {
            stop(true)
            fail(error)
          }
        })
      return () => {
        cancelled = true
      }
    }
    show([])
    const term = createTerminal(view.session.cols, view.session.rows)
    const offsets: (number | null)[] = []
    let alive = true,
      timer: ReturnType<typeof setTimeout>
    let chain = Promise.resolve()
    function pull(input?: string, replies?: Reply[], typed = false) {
      let submitted = false
      chain = chain
        .then(async () => {
          if (!alive) return
          submitted = !!input
          const r = await client.api<Result>('termPoll', { viewId, input, replies })
          if (typed) {
            set((value) => (value === input ? '' : value))
            setUncertain(false)
          }
          if (!alive) return
          for (const event of r.events) {
            if (event.type === 'reset' || event.type === 'resize') {
              if (event.type === 'reset') term.reset()
              term.resize(event.cols, event.rows)
            } else if (event.payload) {
              const bytes = toByteArray(event.payload)
              offsets.push(event.type === 'output' ? event.offset + bytes.length : null)
              await new Promise<void>((resolve) =>
                term.write(bytes, () => {
                  offsets.shift()
                  resolve()
                }),
              )
              if (!alive) return
            }
          }
          if (r.events.length) {
            const buffer = term.buffer.active
            show(styledLines(buffer))
          }
          setReady(true)
          update({
            info: { ...view.session, ...r.info, status: r.exited ? 'exited' : 'running' },
            exited: r.exited,
            removed: r.removed,
          })
        })
        .catch((e) => {
          if (submitted && !(e instanceof ApiError && e.status === 400)) setUncertain(true)
          if (!alive) return
          if (input && e instanceof ApiError && e.status === 400) {
            // A rejected write is not itself proof that the view died.
            fail(e)
            return
          }
          alive = false
          attached.current = false
          setReady(false)
          detach(client, viewId)
          stop(true)
          fail(input ? '입력 전달 여부를 확인하지 못했어요. 재연결 후 결과를 확인하세요.' : e)
        })
        .finally(() => {
          if (typed) {
            writePending.current = false
            setSending(false)
          }
        })
      return chain
    }
    queryReplies(term, offsets, view.head, (replies: Reply[]) => void pull(undefined, replies))
    send.current = (value, typed) => void pull(value, undefined, typed)
    async function poll() {
      await pull()
      if (alive) timer = setTimeout(poll, 400)
    }
    void poll()
    return () => {
      alive = false
      clearTimeout(timer)
      if (attached.current) detach(client, viewId)
      attached.current = false
      term.dispose()
    }
  }, [viewId, foreground, attempt])
  const disabled = !foreground || !ready || failed || sending || uncertain || state.exited || state.removed
  return (
    <>
      <Header
        title="터미널"
        back={back}
        sub={failed ? '연결 끊김' : !ready ? '연결 중…' : summary({ ...state.info, removed: state.removed })}
      >
        {failed && <Button label="재연결" onPress={() => retry((n) => n + 1)} />}
        <Button label="축소" icon="minus" only onPress={() => zoom(Math.max(7, size - 1))} />
        <Button label="확대" icon="plus" only onPress={() => zoom(Math.min(28, size + 1))} />
      </Header>
      <View style={{ flex: 1, backgroundColor: '#101215' }}>
        <ScrollView horizontal contentContainerStyle={{ minWidth: '100%' }}>
          <FlatList
            ref={list}
            data={lines}
            style={{ minWidth: Math.ceil(size * 0.62 * view.session.cols) + 14 }}
            contentContainerStyle={{ padding: 6 }}
            onScroll={(e) => {
              const n = e.nativeEvent
              follow.current = n.contentOffset.y + n.layoutMeasurement.height > n.contentSize.height - 48
            }}
            onContentSizeChange={() => {
              if (follow.current) list.current?.scrollToEnd({ animated: false })
            }}
            keyExtractor={(_, i) => String(i)}
            renderItem={({ item }) => (
              <Txt
                selectable
                color="#e5ebef"
                style={{ fontFamily: mono, fontSize: size, lineHeight: size + 4 }}
              >
                {item.length
                  ? item.map((v, i) => (
                      <Text
                        key={i}
                        style={{
                          color: v.color || '#e5ebef',
                          backgroundColor: v.bg,
                          fontWeight: v.bold ? '700' : '400',
                          fontStyle: v.italic ? 'italic' : 'normal',
                          textDecorationLine: v.underline ? 'underline' : 'none',
                        }}
                      >
                        {v.text}
                      </Text>
                    ))
                  : ' '}
              </Txt>
            )}
          />
        </ScrollView>
      </View>
      <View style={[s.dock, { borderColor: c.line }]}>
        {uncertain && (
          <View style={s.row}>
            <Txt small style={s.flex} color={c.gold}>
              전달 여부가 불확실해요. 터미널 출력을 먼저 확인하세요.
            </Txt>
            <Button label="확인했어요" onPress={() => setUncertain(false)} />
          </View>
        )}
        {ready && state.exited && !state.removed && !failed ? (
          <Button
            label={
              state.info.managed
                ? '병렬 작업에서 재시도'
                : state.info.asleep
                  ? '깨우기'
                  : state.info.conversation
                    ? '대화 이어가기'
                    : '다시 실행'
            }
            disabled={busy || !!state.info.managed}
            onPress={() =>
              confirm(
                state.info.asleep || state.info.conversation
                  ? '기존 대화를 이어갈까요?'
                  : '이전 명령을 다시 실행할까요?',
                summary(state.info),
                () =>
                  run(async () => {
                    await client.api('termRestart', { viewId })
                    send.current()
                  }),
              )
            }
          />
        ) : (
          <>
            <ScrollView horizontal contentContainerStyle={s.row}>
              {Object.entries({
                Esc: '\x1b',
                Tab: '\t',
                'Ctrl C': '\x03',
                'Ctrl D': '\x04',
                '↑': '\x1b[A',
                '↓': '\x1b[B',
                '←': '\x1b[D',
                '→': '\x1b[C',
                '⌫': '\x7f',
                Enter: '\r',
              }).map(([label, value]) => (
                <Button key={label} label={label} disabled={disabled} onPress={() => send.current(value)} />
              ))}
            </ScrollView>
            <View style={s.row}>
              <Field
                style={s.flex}
                value={input}
                editable={!disabled}
                onChangeText={set}
                placeholder="입력 전송 후 Enter로 실행"
              />
              <Button
                disabled={disabled || !input}
                active
                label="전송"
                onPress={() => {
                  if (!fitsInput(input)) {
                    fail('터미널 입력은 UTF-8 기준 65,536바이트까지 보낼 수 있어요.')
                    return
                  }
                  if (writePending.current) return
                  writePending.current = true
                  setSending(true)
                  send.current(input, true)
                }}
              />
            </View>
          </>
        )}
      </View>
    </>
  )
}
