import React, { useState, useRef, useEffect } from 'react'
import {
  Alert,
  FlatList,
  Image,
  PermissionsAndroid,
  Platform,
  Pressable,
  ScrollView,
  View,
} from 'react-native'
import { CameraView, useCameraPermissions } from 'expo-camera'
import * as Clipboard from 'expo-clipboard'
import { Accounts } from './Board'
import { agents, Client, type Bridge, type Agent, type Snapshot, type Tree, type Session } from './protocol'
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
  themes,
  confirm,
  useInnerBack,
} from './ui'
import type { Nav, Preferences, SettingsProps } from './App'

export function Pair({ bridge, join }: { bridge: Bridge | null; join: (client: Client) => void }) {
  const [permission, ask] = useCameraPermissions()
  const [scan, setScan] = useState(false),
    [manual, setManual] = useState(false),
    [link, setLink] = useState('')
  const [address, setAddress] = useState(Platform.OS === 'android' ? 'http://127.0.0.1:7463' : 'https://'),
    [code, setCode] = useState('')
  const { busy, run } = useTask(),
    c = useColors()
  function connect(value: string, secret?: string) {
    setScan(false)
    run(async () => {
      const client = new Client(bridge)
      await client.pair(value, secret)
      join(client)
    })
  }
  useInnerBack(scan, () => setScan(false))
  if (scan)
    return (
      <>
        <Header title="QR 코드 스캔" back={() => setScan(false)} />
        <CameraView
          style={s.flex}
          barcodeScannerSettings={{ barcodeTypes: ['qr'] }}
          onBarcodeScanned={({ data }) => connect(data)}
        />
      </>
    )
  return (
    <ScrollView
      keyboardShouldPersistTaps="handled"
      contentContainerStyle={{ flexGrow: 1, justifyContent: 'center', padding: 24 }}
    >
      <View style={{ gap: 16, width: '100%', maxWidth: 430, alignSelf: 'center' }}>
        <View style={s.row}>
          <Image source={require('../assets/icon.png')} style={{ width: 44, height: 44, borderRadius: 12 }} />
          <Txt bold style={{ fontSize: 22, lineHeight: 28 }}>
            Worky
          </Txt>
        </View>
        <Txt bold style={{ fontSize: 29, lineHeight: 38, marginTop: 24 }}>
          PC에 연결하기
        </Txt>
        <Txt color={c.muted}>
          PC의 Worky에서 모바일 연결을 열고 기기 추가를 선택하세요. 연결 링크는 5분간 유효해요.
        </Txt>
        <Button
          label={busy ? '연결 중…' : 'QR 코드 스캔'}
          icon="camera"
          primary
          disabled={busy || !bridge}
          style={{ minHeight: 54 }}
          onPress={() =>
            run(async () => {
              if (permission?.granted || (await ask()).granted) setScan(true)
              else throw Error('카메라 접근을 허용하거나 연결 링크를 사용하세요.')
            })
          }
        />
        <Button
          label="연결 링크 붙여넣기"
          icon="clipboard"
          disabled={busy || !bridge}
          onPress={() =>
            run(async () => {
              const text = await Clipboard.getStringAsync()
              if (!text) throw Error('복사한 링크가 없어요.')
              setLink(text)
              setManual(true)
            })
          }
        />
        <Button
          label="직접 연결 · 고급 설정"
          icon={manual ? 'chevron-up' : 'chevron-down'}
          onPress={() => setManual(!manual)}
          disabled={busy}
        />
        {manual && (
          <Panel>
            <Field placeholder="worky://pair#…" value={link} secureTextEntry onChangeText={setLink} />
            {!link && (
              <>
                <Field value={address} onChangeText={setAddress} placeholder="HTTPS 주소" />
                <Field value={code} secureTextEntry onChangeText={setCode} placeholder="PC 연결 코드" />
              </>
            )}
            <Button
              label="연결"
              active
              disabled={!bridge || busy || (!link && !code)}
              onPress={() => (link ? connect(link) : connect(address, code))}
            />
          </Panel>
        )}
        {!bridge && <Txt small>PC 연결에는 Worky 전용 빌드가 필요해요.</Txt>}
        <Button
          label="예시 대화 둘러보기"
          disabled={busy}
          active
          onPress={() => join(new Client(null, true))}
        />
      </View>
    </ScrollView>
  )
}
type Common = { data: Snapshot; nav: Nav }
export function Home({
  data,
  nav,
  projects,
  refresh,
  prefs,
  save,
  id,
  lastWaiting,
  sample,
}: Common &
  SettingsProps & {
    projects: boolean
    refresh: () => void
    id: string
    lastWaiting?: string
    sample: boolean
  }) {
  const c = useColors(),
    [query, setQuery] = useState(''),
    [filter, setFilter] = useState(0),
    [search, setSearch] = useState(false)
  const tree = (cwd: string) => data.trees.find((x) => x.cwd === cwd)
  const star = (key: string) => prefs.stars.includes(key)
  const matches = (...parts: (string | undefined)[]) =>
    parts.join(' ').toLowerCase().includes(query.trim().toLowerCase())
  const all = data.list.filter((x) =>
    matches(x.name, x.last, x.agent, x.model, x.effort, tree(x.cwd)?.project, tree(x.cwd)?.branch),
  )
  const rows = all
    .filter((x) => [true, x.waiting, x.busy, star(x.id)][filter])
    .sort(
      (a, b) =>
        (prefs.group ? (tree(a.cwd)?.project || '').localeCompare(tree(b.cwd)?.project || '') : 0) ||
        Number(star(b.id)) - Number(star(a.id)) ||
        b.updated - a.updated,
    )
  const used = new Set(data.list.filter((x) => x.ready || x.asleep || x.busy).map((x) => x.cwd))
  const unused = (t: Tree) => !!t.foreign && !used.has(t.cwd)
  const shown = data.trees.filter((t) => matches(t.project, t.branch, t.title))
  const [expanded, expand] = useState(false)
  const waiting = all.filter((x) => x.waiting)
  const create = () => nav.go({ page: 'projects' })
  return (
    <>
      <Header
        title={projects ? '프로젝트' : '대화'}
        sub={sample ? '미리보기' : undefined}
        back={projects ? nav.back : undefined}
      >
        <Button
          only
          label="검색"
          icon="search"
          onPress={() => {
            setSearch(!search)
            setQuery('')
          }}
        />
        <Button
          only
          label={projects ? '새로고침' : '새 대화'}
          icon={projects ? 'refresh-cw' : 'edit'}
          active
          onPress={projects ? refresh : create}
        />
      </Header>
      {search && (
        <Field
          autoFocus
          style={{ margin: 12 }}
          placeholder="대화, 프로젝트, 브랜치 검색"
          value={query}
          onChangeText={setQuery}
        />
      )}
      {projects ? (
        <Page>
          {shown
            .filter((t) => !unused(t) || !!query.trim())
            .map((t) => (
              <Pressable key={t.cwd} onPress={() => nav.go({ page: 'project', tree: t })}>
                <Panel>
                  <Txt bold>{t.project}</Txt>
                  <Txt small>{[t.title, t.branch].filter(Boolean).join('  ·  ') || t.cwd}</Txt>
                </Panel>
              </Pressable>
            ))}
          {!query.trim() && shown.some(unused) && (
            <>
              <Button
                label={'미사용 워크트리 ' + shown.filter(unused).length}
                icon={expanded ? 'chevron-up' : 'chevron-down'}
                onPress={() => expand(!expanded)}
              />
              {expanded &&
                shown
                  .filter(unused)
                  .map((t) => (
                    <Button
                      key={t.cwd}
                      label={[t.project, t.branch, t.title].filter(Boolean).join(' · ')}
                      onPress={() => nav.go({ page: 'project', tree: t })}
                    />
                  ))}
            </>
          )}
          {!data.trees.length && <Txt small>PC의 모바일 연결에서 프로젝트를 선택하세요.</Txt>}
        </Page>
      ) : (
        <>
          <View>
            <ScrollView
              horizontal
              showsHorizontalScrollIndicator={false}
              contentContainerStyle={[s.row, { padding: 10 }]}
            >
              {[
                '전체 ' + all.length,
                '답변 필요 ' + all.filter((x) => x.waiting).length,
                '진행 중 ' + all.filter((x) => x.busy).length,
                '즐겨찾기',
              ].map((x, i) => (
                <Button key={i} label={x} active={filter === i} onPress={() => setFilter(i)} />
              ))}
              <Button
                label="프로젝트로 묶기"
                icon="layers"
                only
                active={prefs.group}
                onPress={() => save({ group: !prefs.group })}
              />
            </ScrollView>
          </View>
          {!!waiting.length && (
            <Button
              label={
                waiting.length === 1
                  ? '답변하기 · ' + waiting[0].name
                  : '다음 답변 요청 · ' + waiting.length + '건'
              }
              active
              icon="message-square"
              onPress={() =>
                nav.open(
                  waiting[(waiting.findIndex((x) => x.id === (id || lastWaiting)) + 1) % waiting.length].id,
                )
              }
            />
          )}
          <FlatList
            data={rows}
            keyExtractor={(x) => x.id}
            keyboardShouldPersistTaps="handled"
            refreshing={false}
            onRefresh={refresh}
            ListEmptyComponent={
              <View style={s.center}>
                <Txt color={c.muted}>{data.revision < 0 ? '불러오는 중…' : '표시할 대화가 없어요.'}</Txt>
                <Button active label="새 대화" onPress={create} />
              </View>
            }
            renderItem={({ item: x, index }) => {
              const t = tree(x.cwd),
                unread = (prefs.seen[x.id] || 0) < x.updated
              return (
                <>
                  {prefs.group && (!index || tree(rows[index - 1].cwd)?.project !== t?.project) && (
                    <Txt small bold style={{ padding: 12, backgroundColor: c.panel }}>
                      {t?.project}
                    </Txt>
                  )}
                  <View
                    style={[
                      s.row,
                      {
                        backgroundColor: id === x.id ? c.tint : c.bg,
                        paddingHorizontal: 14,
                        borderBottomWidth: 0.5,
                        borderColor: c.line,
                      },
                    ]}
                  >
                    <Pressable
                      style={{ flex: 1, paddingVertical: 15, gap: 5 }}
                      onPress={() => nav.open(x.id)}
                    >
                      <View style={s.row}>
                        <Txt small color={x.waiting ? c.gold : x.busy ? c.accent : c.muted}>
                          {x.offline
                            ? 'PC 연결 끊김'
                            : x.waiting
                              ? '답변 필요'
                              : x.limited
                                ? '한도 도달'
                                : x.asleep
                                  ? '절전'
                                  : x.busy
                                    ? '진행 중'
                                    : x.ready
                                      ? '대기 중'
                                      : x.resumable
                                        ? '이어가기 가능'
                                        : '종료됨'}
                        </Txt>
                        <Txt small style={s.flex} lines={1}>
                          {x.desktop ? 'PC · ' : ''}
                          {agents[x.agent]} · {t?.project}
                        </Txt>
                        <Txt small>{new Date(x.updated).toLocaleDateString()}</Txt>
                      </View>
                      <View style={s.row}>
                        {unread && (
                          <View style={{ width: 7, height: 7, borderRadius: 4, backgroundColor: c.accent }} />
                        )}
                        <Txt bold lines={1} style={s.flex}>
                          {x.name}
                        </Txt>
                      </View>
                      <Txt small lines={1}>
                        {[t?.branch, x.model, x.effort].filter(Boolean).join(' · ')}
                      </Txt>
                      <Txt small lines={2}>
                        {x.last || t?.branch}
                      </Txt>
                    </Pressable>
                    <Button
                      only
                      icon="star"
                      label="즐겨찾기"
                      active={star(x.id)}
                      onPress={() =>
                        save({
                          stars: star(x.id) ? prefs.stars.filter((k) => k !== x.id) : [...prefs.stars, x.id],
                        })
                      }
                    />
                  </View>
                </>
              )
            }}
          />
          <View style={[s.row, s.dock, { borderColor: c.line }]}>
            <Button
              style={s.flex}
              label="대화"
              icon="message-circle"
              active
              onPress={() => {
                setFilter(0)
                setQuery('')
              }}
            />
            <Button style={s.flex} label="프로젝트" icon="folder" onPress={create} />
            <Button label="설정" icon="settings" only onPress={() => nav.go({ page: 'settings' })} />
          </View>
        </>
      )}
    </>
  )
}
function AgentPicker({ agent, select }: { agent: Agent; select: (a: Agent) => void }) {
  return (
    <View style={s.wrap}>
      {(Object.keys(agents) as Agent[]).map((a) => (
        <Button label={agents[a]} key={a} active={agent === a} onPress={() => select(a)} />
      ))}
    </View>
  )
}
export function Project({
  tree,
  data,
  client,
  nav,
  prefs,
}: Common & { tree: Tree; client: Client; prefs: Preferences }) {
  const c = useColors()
  const [account, pick] = useState(''),
    [shared, share] = useState(() => !!data.features?.agents.includes(prefs.agent))
  const [agent, set] = useState(prefs.agent),
    { busy, run } = useTask()
  const supported = !!data.features?.agents.includes(agent),
    unavailable = shared && (!supported || (!!account && !data.features?.accounts))
  const live = useRef(true)
  useEffect(() => {
    live.current = true
    return () => {
      live.current = false
    }
  }, [])
  return (
    <>
      <Header title={tree.project} sub={tree.branch} back={nav.back} />
      <Page>
        <Panel>
          <Txt bold>새 대화</Txt>
          <AgentPicker
            agent={agent}
            select={(a) => {
              if (a === agent) return
              set(a)
              share(!!data.features?.agents.includes(a))
              pick('')
            }}
          />
          {(supported || shared) && (
            <View style={s.wrap}>
              <Button active={shared} label="PC와 공유" onPress={() => share(true)} />
              <Button active={!shared} label="모바일 전용" onPress={() => share(false)} />
            </View>
          )}
          {unavailable && (
            <Txt color={c.gold}>PC 공유를 사용할 수 없어요. 다시 연결하거나 모바일 전용을 선택하세요.</Txt>
          )}
          {shared && data.features?.accounts && (
            <>
              <Button label="PC 기본 계정" active={!account} onPress={() => pick('')} />
              <Accounts client={client} agent={agent} selected={account} choose={pick} />
            </>
          )}
          <Button
            primary
            label={busy ? '시작 중…' : '대화 시작'}
            disabled={busy || unavailable}
            onPress={() =>
              run(async () => {
                const session = await client.api<Session>(shared ? 'pcCreate' : 'create', {
                  agent,
                  cwd: tree.cwd,
                  account: shared ? account : undefined,
                })
                if (live.current) nav.open(session.id)
              })
            }
          />
        </Panel>
        {(data.features?.teams || data.features?.runs) && (
          <Button label="팀 및 병렬 작업" icon="users" onPress={() => nav.go({ page: 'board', tree })} />
        )}
        <Txt bold>워크트리</Txt>
        <Button icon="folder" label="파일" onPress={() => nav.go({ page: 'files', tree })} />
        <Button icon="file-text" label="전체 변경 검토" onPress={() => nav.go({ page: 'changes', tree })} />
        {data.pty && (
          <>
            <Button
              icon="git-branch"
              label="Git · 변경 및 브랜치"
              onPress={() => nav.go({ page: 'git', tree })}
            />
            <Button
              icon="terminal"
              label="워크트리 터미널"
              onPress={() => nav.go({ page: 'terminal', tree })}
            />
          </>
        )}
        {data.list
          .filter((x) => x.cwd === tree.cwd)
          .map((x) => (
            <Button label={x.name} key={x.id} onPress={() => nav.open(x.id)} />
          ))}
      </Page>
    </>
  )
}
export function Settings({
  route,
  data,
  client,
  nav,
  prefs,
  save,
  leave,
}: Common & SettingsProps & { client: Client; route: string; leave: () => void }) {
  const { busy, run } = useTask()
  function disconnect(local = false) {
    run(async () => {
      try {
        await client.disconnect(local)
        leave()
      } catch (e) {
        if (local) throw e
        if (!client.closed)
          Alert.alert('PC 등록 해제 실패', '휴대폰에서만 삭제하면 PC에서도 기기 권한을 직접 해제해야 해요.', [
            { text: '취소' },
            { text: '휴대폰에서 삭제', style: 'destructive', onPress: () => disconnect(true) },
          ])
      }
    })
  }
  return (
    <>
      <Header title="설정" back={nav.back} />
      <Page>
        <Panel>
          <Txt bold>{data.host || '등록된 PC'}</Txt>
          <Txt small>{client.sample ? '미리보기' : route || '연결 확인 중'}</Txt>
          <Button
            danger
            disabled={busy}
            label={client.sample ? '미리보기 종료' : '연결 해제'}
            onPress={() =>
              client.sample
                ? disconnect()
                : confirm(
                    '연결을 해제할까요?',
                    '다시 연결하려면 PC에서 새 QR 코드를 발급하세요.',
                    () => disconnect(),
                    true,
                  )
            }
          />
        </Panel>
        {data.features?.accounts && <Accounts client={client} />}
        <Txt bold>테마</Txt>
        <View style={s.wrap}>
          {(Object.keys(themes) as Preferences['theme'][]).map((theme) => (
            <Button
              label={theme}
              key={theme}
              active={prefs.theme === theme}
              onPress={() => save({ theme })}
            />
          ))}
        </View>
        <Txt bold>기본 에이전트</Txt>
        <AgentPicker agent={prefs.agent} select={(agent) => save({ agent })} />
        {!client.sample && (
          <Button
            label={'작업 알림 · ' + (prefs.notify ? '켜짐' : '꺼짐')}
            icon="bell"
            disabled={busy}
            active={prefs.notify}
            onPress={() =>
              run(async () => {
                if (!prefs.notify) {
                  const allowed =
                    Platform.OS === 'ios'
                      ? await client.bridge?.alerts()
                      : Number(Platform.Version) < 33 ||
                        (await PermissionsAndroid.request(
                          PermissionsAndroid.PERMISSIONS.POST_NOTIFICATIONS,
                        )) === 'granted'
                  if (!allowed) throw Error('기기 설정에서 알림 권한을 허용하세요.')
                }
                save({ notify: !prefs.notify })
              })
            }
          />
        )}
      </Page>
    </>
  )
}
