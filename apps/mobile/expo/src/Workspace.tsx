import React, { useEffect, useRef, useState } from 'react'
import { Alert, FlatList, Pressable, View } from 'react-native'
import {
  Button,
  Field,
  Header,
  Page,
  Panel,
  s,
  Txt,
  useColors,
  useTask,
  mono,
  confirm,
  errorText,
} from './ui'
import { sourceRows, quote } from './lines'
import { followJob } from './jobs'
import { useInnerBack } from './ui'
import type { Client, Tree } from './protocol'
import type { Nav } from './App'

type Props = { client: Client; tree: Tree; nav: Nav }
type Entry = { name: string; dir?: boolean; binary?: boolean; add?: number; del?: number; new?: boolean }
type Browse = { entries?: Entry[]; files?: Entry[]; text?: string; truncated?: boolean }
function Lines({ text, select, diff }: { text: string; select?: (line: string) => void; diff: boolean }) {
  const c = useColors()
  return (
    <FlatList
      key={text.length}
      data={React.useMemo(() => sourceRows(text, diff), [text, diff])}
      keyExtractor={(_, i) => String(i)}
      contentContainerStyle={{ padding: 12 }}
      renderItem={({ item, index }) => (
        <Pressable
          disabled={!select || item.number === undefined}
          onPress={() => select?.(quote(item, diff))}
          style={[s.row, { alignItems: 'flex-start', paddingVertical: 3 }]}
        >
          <Txt small style={{ fontFamily: mono, minWidth: 32 }}>
            {item.number}
          </Txt>
          <Txt
            selectable={!select}
            style={{ fontFamily: mono, fontSize: 13, flex: 1, lineHeight: 19 }}
            color={
              diff && item.text.startsWith('+') ? c.accent : diff && item.text.startsWith('-') ? c.red : c.ink
            }
          >
            {item.text || ' '}
          </Txt>
        </Pressable>
      )}
    />
  )
}
export function Files({
  client,
  tree,
  nav,
  watch,
  changes,
  attach,
}: Props & { watch: unknown; changes: boolean; attach?: (text: string) => void }) {
  const [path, set] = useState(''),
    [result, show] = useState<Browse>(),
    [error, report] = useState(''),
    [tick, reload] = useState(0)
  useEffect(() => {
    let active = true,
      busy = false
    async function load() {
      if (busy) return
      busy = true
      try {
        const data = await client.api<Browse>(changes ? (path ? 'diff' : 'changes') : 'files', {
          cwd: tree.cwd,
          path,
        })
        if (active) {
          show(data)
          report('')
        }
      } catch (e) {
        if (active) {
          report(errorText(e))
          show(undefined)
        }
      } finally {
        busy = false
      }
    }
    void load()
    const t = setInterval(load, 15000)
    return () => {
      active = false
      clearInterval(t)
    }
  }, [path, watch, tick])
  function open(value: string) {
    show(undefined)
    report('')
    set(value)
  }
  const back = () => (path ? open(changes ? '' : path.split('/').slice(0, -1).join('/')) : nav.back())
  useInnerBack(!!path, back)
  const entries = result?.entries || result?.files || []
  return (
    <>
      <Header
        title={path || (changes ? '전체 변경 검토' : '파일')}
        sub={tree.project + ' · ' + tree.branch}
        back={back}
      >
        <Button icon="refresh-cw" only label="새로고침" onPress={() => reload(tick + 1)} />
      </Header>
      {error ? (
        <View style={s.center}>
          <Txt>{error}</Txt>
        </View>
      ) : result?.text !== undefined ? (
        <>
          {attach && (
            <View style={[s.wrap, { padding: 10 }]}>
              <Button label="경로 인용" onPress={() => attach('@' + path)} />
              <Txt small>한 줄을 눌러 대화에 인용하세요.</Txt>
            </View>
          )}
          <Lines
            diff={changes}
            text={result.text}
            select={attach ? (line) => attach('@' + path + line) : undefined}
          />
        </>
      ) : (
        <FlatList
          data={entries}
          keyExtractor={(x) => x.name}
          contentContainerStyle={s.pad}
          ListHeaderComponent={result?.truncated ? <Txt small>일부 파일만 표시됩니다.</Txt> : null}
          ListEmptyComponent={<Txt small>{result ? '표시할 항목이 없어요.' : '불러오는 중…'}</Txt>}
          renderItem={({ item: x }) => (
            <Button
              style={{ marginBottom: 6, justifyContent: 'flex-start' }}
              icon={x.dir ? 'folder' : 'file'}
              disabled={x.binary}
              label={
                x.name +
                (changes
                  ? x.binary
                    ? '   바이너리'
                    : x.new
                      ? '   신규'
                      : '   +' + x.add + '  −' + x.del
                  : '')
              }
              onPress={() => open(path ? path + '/' + x.name : x.name)}
            />
          )}
        />
      )}
    </>
  )
}

type FileState = { path: string; index: string; worktree: string }
type Status = {
  branch: string
  upstream?: string
  head?: string
  ahead: number
  behind: number
  stamp: string
  busy: boolean
  truncated: boolean
  files: FileState[]
  branches: { name: string; remote: boolean; worktree?: string }[]
  moreBranches?: boolean
}
type Patch = {
  file: string
  staged: boolean
  text: string
  truncated: boolean
  binary: boolean
  version: string
}
const staged = (x: FileState) => !['.', '?'].includes(x.index)
const actions = {
  stage: '스테이지에 추가',
  unstage: '스테이지에서 제외',
  discard: '변경 버리기',
  switch: '브랜치 전환',
  fetch: 'Fetch',
  push: 'Push',
  pull: 'Pull',
  commit: '커밋',
}
type Action = keyof typeof actions
export function Git({
  client,
  tree,
  nav,
  refreshGit,
  gitRevision,
  watch,
}: Props & { refreshGit: (reload?: boolean) => void; gitRevision: number; watch: unknown }) {
  const { cwd } = tree
  const [status, set] = useState<Status>(),
    [patch, view] = useState<Patch>(),
    [message, edit] = useState(''),
    [branches, tab] = useState(false)
  const { busy, run } = useTask(),
    live = useRef(true)
  const back = () => (patch ? view(undefined) : nav.back())
  useInnerBack(!!patch, back)
  const seen = useRef({ gitRevision, watch })
  const [retrying, setRetrying] = useState(false)
  async function load() {
    const data = await client.api<Status>('gitStatus', { cwd })
    if (live.current) {
      if (data.stamp !== status?.stamp || data.branch !== status?.branch) view(undefined)
      set(data)
      if (data.branch !== tree.branch) refreshGit(false)
    }
  }
  useEffect(() => {
    live.current = true
    run(load)
    return () => {
      live.current = false
    }
  }, [])
  useEffect(() => {
    if (busy) return
    if (gitRevision !== seen.current.gitRevision || watch !== seen.current.watch) {
      seen.current = { gitRevision, watch }
      run(load)
      return
    }
    if (!status?.busy) return
    const timer = setTimeout(() => run(load), 1800)
    return () => clearTimeout(timer)
  }, [gitRevision, watch, busy, status])
  function open(file: string, staged: boolean) {
    run(async () => {
      const result = await client.api<Patch>('gitPatch', { cwd, file, staged, stamp: status?.stamp })
      view({ ...result, file, staged })
    })
  }
  function act(action: Action, branch?: string) {
    if (!status || busy || status.busy) return
    const submit = () =>
      run(async () => {
        if (!live.current) return
        try {
          const { id } = await client.api<{ id: string }>('gitAction', {
            cwd,
            action,
            branch,
            stamp: status.stamp,
            file: patch?.file,
            version: patch?.version,
            message: action === 'commit' ? message.trim() : undefined,
            confirmed: true,
          })
          const result = await followJob(client, id, undefined, (waiting) => {
            if (live.current) setRetrying(waiting)
          })
          if (action === 'commit' && live.current) edit('')
          if (!client.closed) Alert.alert(actions[action] + ' 완료', result.head?.slice(0, 8))
        } finally {
          if (!client.closed) refreshGit()
          if (live.current) setRetrying(false)
        }
      })
    if (action === 'stage' || action === 'unstage') {
      submit()
      return
    }
    const detail = {
      discard: patch?.file + '\n스테이지되지 않은 변경을 버리고 새 파일은 삭제해요. 되돌릴 수 없어요.',
      commit:
        message.trim() +
        '\n\n' +
        status.files
          .filter(staged)
          .map((x) => x.path)
          .join('\n'),
      push: '커밋 전송 · ' + (status.upstream || status.branch),
      pull: '빨리 감기만 허용 · ' + status.upstream,
      fetch: '원격 정보를 가져옵니다.',
      switch: branch + '로 전환합니다. 실행 중인 작업에 영향을 줄 수 있어요.',
    }[action]
    confirm(actions[action], [cwd, status.branch, detail].join('\n'), submit, action === 'discard')
  }
  function button(action: Action, disabled = false) {
    return (
      <Button
        label={actions[action]}
        danger={action === 'discard'}
        disabled={busy || status?.busy || disabled}
        onPress={() => act(action)}
      />
    )
  }
  return (
    <>
      <Header
        title={patch?.file || 'Git'}
        sub={
          status
            ? [status.branch || 'HEAD', status.upstream, '↑ ' + status.ahead + '  ↓ ' + status.behind]
                .filter(Boolean)
                .join(' · ')
            : tree.project
        }
        back={back}
      >
        <Button label="새로고침" icon="refresh-cw" only disabled={busy} onPress={() => run(load)} />
      </Header>
      {(busy || status?.busy) && (
        <Txt small style={{ padding: 10 }}>
          {retrying ? '연결 복구 후 Git 작업 결과를 다시 확인합니다.' : 'Git 작업 중…'}
        </Txt>
      )}
      {patch ? (
        <>
          {patch.truncated && <Txt>일부 변경만 표시됩니다.</Txt>}
          <Lines text={patch.binary ? '바이너리 파일' : patch.text || '빈 파일'} diff />
          <View style={[s.wrap, { padding: 12 }]}>
            {patch.staged ? (
              button('unstage')
            ) : (
              <>
                {button('stage')}
                {button('discard', patch.binary || patch.truncated || !patch.text)}
              </>
            )}
          </View>
        </>
      ) : (
        status && (
          <Page>
            <View style={s.wrap}>
              <Button active={!branches} label={'변경 ' + status.files.length} onPress={() => tab(false)} />
              <Button active={branches} label="브랜치" onPress={() => tab(true)} />
            </View>
            <View style={s.wrap}>
              {button('fetch')}
              {button('pull', !status.upstream || !!status.files.length)}
              {button('push', !status.branch || !status.head)}
            </View>
            {status.truncated && <Txt small>일부 파일만 표시됩니다. PC에서 커밋하세요.</Txt>}
            {branches ? (
              <>
                {status.moreBranches && <Txt small>일부 브랜치만 표시됩니다.</Txt>}
                {status.branches.map((b) => (
                  <Button
                    key={String(b.remote) + b.name}
                    label={
                      b.name +
                      (b.remote
                        ? ' · 원격'
                        : b.name === status.branch
                          ? ' · 현재'
                          : b.worktree
                            ? ' · 사용 중'
                            : ' · 전환')
                    }
                    disabled={
                      busy ||
                      status.busy ||
                      b.remote ||
                      !!b.worktree ||
                      b.name === status.branch ||
                      status.truncated ||
                      !!status.files.length
                    }
                    onPress={() => act('switch', b.name)}
                  />
                ))}
              </>
            ) : (
              <>
                {!status.files.length && <Txt small>변경 파일이 없어요.</Txt>}
                {[false, true].map((index) => (
                  <Panel key={String(index)}>
                    <Txt bold>{index ? '스테이지 · 커밋 대상' : '작업 폴더'}</Txt>
                    {status.files
                      .filter((x) => (index ? staged(x) : x.worktree !== '.'))
                      .map((x) => (
                        <Button
                          key={x.path}
                          disabled={busy}
                          label={(index ? x.index : x.worktree) + '   ' + x.path}
                          onPress={() => open(x.path, index)}
                        />
                      ))}
                  </Panel>
                ))}
                {status.files.some(staged) && !status.truncated && (
                  <>
                    <Field
                      value={message}
                      editable={!busy}
                      onChangeText={edit}
                      placeholder="커밋 메시지"
                      maxLength={4000}
                    />
                    {button('commit', !message.trim())}
                  </>
                )}
              </>
            )}
          </Page>
        )
      )}
    </>
  )
}
