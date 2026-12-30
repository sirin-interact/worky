import React, { useEffect, useRef, useState } from 'react'
import {
  ActivityIndicator,
  Alert,
  AppState,
  BackHandler,
  KeyboardAvoidingView,
  StatusBar,
  View,
  useWindowDimensions,
} from 'react-native'
import { SafeAreaProvider, SafeAreaView } from 'react-native-safe-area-context'
import { requireOptionalNativeModule } from 'expo'
import AsyncStorage from '@react-native-async-storage/async-storage'
import {
  Client,
  Sync,
  draft,
  type Agent,
  type Snapshot,
  type Session,
  type Bridge,
  type Tree,
  type Draft,
} from './protocol'
import { useColors, themes, savedTheme, Palette, s, Button, Txt, errorText, fail } from './ui'
import { Pair, Home, Settings, Project } from './Home'
import { Activity } from './activity'
import { Chat } from './Chat'
import { Files, Git } from './Workspace'
import { Board } from './Board'
import { TerminalPage } from './Terminal'

const bridge = requireOptionalNativeModule<Bridge>('WorkyBridge')
type Screen =
  | { page: 'home' | 'projects' | 'settings' }
  | { page: 'chat'; id: string }
  | { page: 'project' | 'terminal' | 'git' | 'files' | 'changes' | 'board'; tree: Tree; terminalId?: string }
export type Nav = { go: (screen: Screen) => void; back: () => void; open: (id: string) => void }
export type Preferences = {
  theme: keyof typeof themes
  notify: boolean
  agent: Agent
  stars: string[]
  seen: Record<string, number>
  group: boolean
}
const defaults: Preferences = {
  theme: 'Ink',
  notify: false,
  agent: 'codex',
  stars: [],
  seen: {},
  group: false,
}
export type SettingsProps = { prefs: Preferences; save: (p: Partial<Preferences>) => void }
const storageKey = 'worky.preferences.v1'

export default function App() {
  const [ready, setReady] = useState(false),
    [client, setClient] = useState<Client>(),
    [prefs, setPrefs] = useState(defaults)
  function leave() {
    setClient(undefined)
    setPrefs((p) => ({ ...defaults, theme: p.theme, agent: p.agent }))
  }
  function join(next: Client) {
    next.revoked = () => {
      leave()
      Alert.alert('PC에서 등록이 해제됐어요.', '다시 연결해 주세요.')
    }
    setClient(next)
  }
  useEffect(() => {
    ;(async () => {
      const raw = await AsyncStorage.getItem(storageKey).catch(() => null)
      const saved = raw ? JSON.parse(raw) : {}
      saved.theme = savedTheme(saved.theme, saved.themeVersion)
      if (await bridge?.connected()) {
        setPrefs({ ...defaults, ...saved })
        join(new Client(bridge))
      } else
        setPrefs({ ...defaults, theme: saved.theme || defaults.theme, agent: saved.agent || defaults.agent })
    })()
      .catch(fail)
      .finally(() => setReady(true))
  }, [])
  useEffect(() => {
    if (ready && !client?.sample)
      void AsyncStorage.setItem(storageKey, JSON.stringify({ ...prefs, themeVersion: 2 })).catch(fail)
  }, [ready, prefs, client])
  const c = themes[prefs.theme] || themes.Ink
  return (
    <SafeAreaProvider>
      <Palette.Provider value={c}>
        <SafeAreaView style={[s.flex, { backgroundColor: c.bg }]}>
          <StatusBar barStyle={prefs.theme === 'Paper' ? 'dark-content' : 'light-content'} />
          <KeyboardAvoidingView style={s.flex} behavior="padding">
            {!ready ? (
              <View style={s.center}>
                <ActivityIndicator color={c.accent} />
              </View>
            ) : client ? (
              <Workspace
                {...{ client, prefs, leave }}
                save={(patch) => setPrefs((p) => ({ ...p, ...patch }))}
              />
            ) : (
              <Pair {...{ bridge, join }} />
            )}
          </KeyboardAvoidingView>
        </SafeAreaView>
      </Palette.Provider>
    </SafeAreaProvider>
  )
}
function Workspace({ client, prefs, save, leave }: SettingsProps & { client: Client; leave: () => void }) {
  const [stack, setStack] = useState<Screen[]>([{ page: 'home' }])
  const [data, setData] = useState<Snapshot>({ host: '', revision: -1, trees: [], list: [] })
  const [error, setError] = useState(''),
    [watch, setWatch] = useState<unknown>()
  const [foreground, setForeground] = useState(AppState.currentState !== 'background')
  const [sync] = useState(() => new Sync())
  const [activity] = useState(() => new Activity(client, fail))
  const [route, setRoute] = useState(client.route)
  const [gitRevision, gitChanged] = useState(0)
  const treesPending = useRef(0)
  const refreshed = useRef(0)
  const lastWaiting = useRef('')
  const navigation = useRef(stack)
  navigation.current = stack
  useEffect(() => {
    void activity.configure(prefs.notify)
  }, [prefs.notify, activity])
  const drafts = useRef(new Map<string, Draft>()).current
  const lastDraftKeys = useRef(new Map<string, string>()).current
  const screen = stack[stack.length - 1],
    wide = useWindowDimensions().width >= 800
  const parent = stack[stack.length - 2]
  const chat =
    screen.page === 'chat' ? screen : parent?.page === 'chat' && 'tree' in screen ? parent : undefined
  const id = chat?.id || ''
  const tree = 'tree' in screen ? data.trees.find((t) => t.cwd === screen.tree.cwd) : undefined
  const c = useColors()
  const nav: Nav = {
    back: () => setStack((prev) => (prev.length > 1 ? prev.slice(0, -1) : prev)),
    go: (next) => setStack((prev) => (prev[prev.length - 1] === screen ? [...prev, next] : prev)),
    open: (id) => {
      if (data.list.some((row) => row.id === id && row.waiting)) lastWaiting.current = id
      setStack([{ page: 'home' }, { page: 'chat', id }])
    },
  }
  useEffect(() => {
    const back = BackHandler.addEventListener('hardwareBackPress', () => {
      if (navigation.current.length <= 1) return false
      nav.back()
      return true
    })
    return () => back.remove()
  }, [])
  useEffect(() => {
    const sub = AppState.addEventListener('change', (a) => setForeground(a === 'active'))
    return () => sub.remove()
  }, [])
  const current = useRef<() => Promise<void>>(async () => {})
  useEffect(() => {
    if (!foreground) return
    activity.resume()
    let alive = true
    async function poll(force = false, refresh = false) {
      try {
        const pending = treesPending.current
        const result = await sync.read(
          client,
          id,
          force,
          refresh || pending !== refreshed.current,
          tree?.cwd,
          screen.page === 'chat',
        )
        if (!alive || !result?.state) return
        refreshed.current = pending
        setRoute(result.route)
        void activity.synced(result.state)
        setData(result.state)
        setWatch(result.watch)
        setError('')
        if (id && !result.state.active) {
          setStack([{ page: 'home' }])
          Alert.alert('대화를 찾을 수 없어요.')
        }
      } catch (e) {
        if (alive) {
          activity.resume()
          setError(errorText(e))
        }
      }
    }
    current.current = () => poll(true, screen.page === 'projects')
    void poll(true, screen.page === 'projects')
    const timer = setInterval(() => void poll(), id ? 1400 : 3500)
    return () => {
      alive = false
      sync.invalidate()
      clearInterval(timer)
      current.current = async () => {}
    }
  }, [screen, foreground, prefs.notify, tree?.cwd])
  const refresh = () => current.current()
  function refreshGit(reload = true) {
    treesPending.current++
    if (reload) gitChanged((v) => v + 1)
    void refresh()
  }
  function sent(session: Session) {
    if (client.closed) return
    void activity.sent(session, data.instance)
  }
  const active = data.active?.id === id ? data.active : undefined
  // A terminal can switch conversations while the composer or file picker
  // is open. Keep text, attachments and unconfirmed sends with their owner.
  const draftKey =
    active?.desktop && active.conversation
      ? JSON.stringify([id, active.conversation])
      : lastDraftKeys.get(id) || id
  const attachmentTarget = useRef<string | undefined>(undefined)
  if (screen.page === 'chat' && active) attachmentTarget.current = draftKey
  useEffect(() => {
    if (active && screen.page === 'chat' && foreground && prefs.seen[id] !== active.updated)
      save({ seen: { ...prefs.seen, [id]: active.updated } })
  }, [active?.updated, id, screen, foreground])
  const home = (
    <Home
      {...{ data, prefs, save, nav, refresh, id }}
      lastWaiting={lastWaiting.current}
      projects={screen.page === 'projects'}
      sample={client.sample}
    />
  )
  function detail() {
    if ('tree' in screen && !tree)
      return (
        <View style={s.center}>
          <Txt>작업 폴더를 찾을 수 없어요.</Txt>
          <Button label="뒤로" onPress={nav.back} />
        </View>
      )
    switch (screen.page) {
      case 'home':
      case 'projects':
        return home
      case 'settings':
        return <Settings {...{ client, prefs, save, nav, leave, data, route }} />
      case 'project':
        return <Project {...{ client, nav, prefs, data }} tree={tree!} />
      case 'files':
      case 'changes':
        return (
          <Files
            {...{ client, nav, watch }}
            tree={tree!}
            changes={screen.page === 'changes'}
            attach={
              parent?.page === 'chat' && active && active.cwd === tree?.cwd && parent.id === active.id
                ? (text) => {
                    const d = drafts.get(attachmentTarget.current || draftKey)
                    if (d) d.ref = { text }
                    nav.back()
                  }
                : undefined
            }
          />
        )
      case 'git':
        return <Git {...{ client, nav, refreshGit, gitRevision, watch }} tree={tree!} />
      case 'board':
        return <Board foreground={foreground} client={client} nav={nav} tree={tree!} />
      case 'terminal':
        return <TerminalPage initial={screen.terminalId} {...{ client, nav, foreground }} tree={tree!} />
      case 'chat': {
        if (!active)
          return (
            <View style={s.center}>
              {!error && <ActivityIndicator color={c.accent} />}
              <Button label="대화 목록" onPress={nav.back} />
            </View>
          )
        if (!drafts.has(draftKey)) {
          drafts.set(draftKey, drafts.get(id) || draft())
          if (draftKey !== id) drafts.delete(id)
        }
        lastDraftKeys.set(id, draftKey)
        const tree = data.trees.find((x) => x.cwd === active.cwd)!
        return (
          <Chat
            key={draftKey}
            {...{ client, nav, refresh, tree, sent }}
            accounts={data.features?.accounts}
            foreground={foreground}
            offline={!!error}
            pty={!!data.pty}
            session={active}
            draft={drafts.get(draftKey)!}
          />
        )
      }
    }
  }
  return (
    <>
      {!!error && (
        <View style={[s.row, { paddingHorizontal: 12, backgroundColor: c.panel }]}>
          <Txt small color={c.red} style={s.flex} lines={2}>
            {error}
          </Txt>
          <Button label="다시 연결" icon="refresh-cw" only onPress={refresh} />
        </View>
      )}
      <View style={{ flex: 1, flexDirection: 'row' }}>
        {wide && screen.page === 'chat' && (
          <View style={{ width: 312, borderRightWidth: 1, borderColor: c.line }}>{home}</View>
        )}
        <View style={s.flex} key={screen.page}>
          {detail()}
        </View>
      </View>
    </>
  )
}
