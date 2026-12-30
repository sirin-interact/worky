import { BackHandler } from 'react-native'
import React, { createContext, useContext, type ReactNode } from 'react'
import {
  Alert,
  Platform,
  Pressable,
  Text,
  TextInput,
  View,
  StyleSheet,
  ScrollView,
  type TextInputProps,
  type TextStyle,
  type ViewStyle,
} from 'react-native'
import Feather from '@expo/vector-icons/Feather'
const dark = {
  bg: '#18171b',
  panel: '#131216',
  raised: '#222127',
  line: '#343239',
  ink: '#f1eff5',
  muted: '#a19eab',
  accent: '#8fbdf5',
  tint: '#253244',
  on: '#171619',
  red: '#f08a83',
  gold: '#ffbd7d',
  key: '#f7f6f9',
}
export const themes = {
  Ink: dark,
  Charcoal: {
    ...dark,
    bg: '#171716',
    panel: '#121211',
    raised: '#212120',
    ink: '#efeeeb',
    muted: '#a09f9a',
    line: '#343430',
  },
  Black: {
    ...dark,
    bg: '#060607',
    panel: '#000000',
    raised: '#17171a',
    ink: '#f0eff2',
    muted: '#9c9aa4',
    line: '#2a2a2d',
  },
  Paper: {
    bg: '#fdfcf9',
    panel: '#f4f2ec',
    raised: '#f0eee7',
    line: '#dedbd4',
    ink: '#1b1a1e',
    muted: '#625f69',
    accent: '#2b6cc4',
    tint: '#e5eff9',
    on: '#fdfcf9',
    red: '#b8372e',
    gold: '#a8650a',
    key: '#1f1d23',
  },
}
export function savedTheme(value: unknown, version?: number): keyof typeof themes {
  if (!version && value === 'Charcoal') return 'Black'
  if (value === 'Light') return 'Paper'
  if (value === 'Neutral') return 'Charcoal'
  return typeof value === 'string' && Object.hasOwn(themes, value) ? (value as keyof typeof themes) : 'Ink'
}
export const Palette = createContext(dark)
export const useColors = () => useContext(Palette)
export const mono = Platform.OS === 'ios' ? 'Menlo' : 'monospace'
export const s = StyleSheet.create({
  flex: { flex: 1 },
  row: { flexDirection: 'row', alignItems: 'center', gap: 8 },
  wrap: { flexDirection: 'row', alignItems: 'center', gap: 8, flexWrap: 'wrap' },
  pad: { padding: 16, gap: 12 },
  center: { flex: 1, alignItems: 'center', justifyContent: 'center', gap: 14, padding: 22 },
  card: { padding: 14, gap: 10, borderRadius: 16, borderWidth: StyleSheet.hairlineWidth },
  dock: { gap: 8, padding: 10, borderTopWidth: StyleSheet.hairlineWidth },
})
export type Icon = React.ComponentProps<typeof Feather>['name']
export function Txt({
  children,
  small,
  bold,
  color,
  style,
  lines,
  selectable,
}: {
  children?: ReactNode
  small?: boolean
  bold?: boolean
  color?: string
  style?: TextStyle
  lines?: number
  selectable?: boolean
}) {
  const c = useColors()
  return (
    <Text
      selectable={selectable}
      numberOfLines={lines}
      style={[
        {
          color: color ?? (small ? c.muted : c.ink),
          fontSize: small ? 13 : 15,
          lineHeight: small ? 19 : 23,
          fontWeight: bold ? '700' : '400',
        },
        style,
      ]}
    >
      {children}
    </Text>
  )
}
export function Button({
  label,
  icon,
  only,
  onPress,
  active,
  primary,
  danger,
  disabled,
  style,
}: {
  label: string
  icon?: Icon
  only?: boolean
  onPress: () => void
  active?: boolean
  primary?: boolean
  danger?: boolean
  disabled?: boolean
  style?: ViewStyle
}) {
  const c = useColors(),
    color = primary ? c.on : danger ? c.red : active ? c.accent : c.ink
  return (
    <Pressable
      accessibilityRole="button"
      accessibilityLabel={label}
      accessibilityState={{ disabled, selected: active }}
      disabled={disabled}
      onPress={onPress}
      style={({ pressed }) => [
        s.row,
        {
          minHeight: 42,
          minWidth: 42,
          borderRadius: 14,
          justifyContent: 'center',
          paddingHorizontal: only ? 8 : 12,
          backgroundColor: primary ? c.key : active ? c.tint : only ? 'transparent' : c.raised,
          opacity: disabled ? 0.38 : pressed ? 0.65 : 1,
        },
        style,
      ]}
    >
      {icon && <Feather name={icon} size={only ? 21 : 17} color={color} />}
      {!only && (
        <Txt bold color={color} style={{ fontSize: 14, flexShrink: 1 }}>
          {label}
        </Txt>
      )}
    </Pressable>
  )
}
export function Field(props: TextInputProps) {
  const c = useColors()
  return (
    <TextInput
      placeholderTextColor={c.muted}
      selectionColor={c.accent}
      autoCorrect={false}
      autoCapitalize="none"
      {...props}
      style={[
        {
          color: c.ink,
          fontSize: 16,
          borderRadius: 14,
          minHeight: 44,
          padding: 12,
          backgroundColor: c.raised,
        },
        props.style,
      ]}
    />
  )
}
export function Header({
  title,
  sub,
  back,
  children,
}: {
  title: string
  sub?: string
  back?: () => void
  children?: ReactNode
}) {
  const c = useColors()
  return (
    <View
      style={[
        s.row,
        {
          paddingHorizontal: back ? 6 : 16,
          paddingVertical: 9,
          borderBottomWidth: StyleSheet.hairlineWidth,
          borderColor: c.line,
        },
      ]}
    >
      {back && <Button icon="chevron-left" label="뒤로" only onPress={back} />}
      <View style={s.flex}>
        <Txt bold lines={1} style={{ fontSize: 19, lineHeight: 26 }}>
          {title}
        </Txt>
        {!!sub && (
          <Txt small lines={1}>
            {sub}
          </Txt>
        )}
      </View>
      {children}
    </View>
  )
}
export function Panel({ children }: { children: ReactNode }) {
  const c = useColors()
  return <View style={[s.card, { backgroundColor: c.panel, borderColor: c.line }]}>{children}</View>
}
export function Page({ children }: { children: ReactNode }) {
  return (
    <ScrollView keyboardShouldPersistTaps="handled" contentContainerStyle={s.pad}>
      {children}
    </ScrollView>
  )
}
export function errorText(e: unknown) {
  return e instanceof Error ? e.message : String(e)
}
export function fail(e: unknown) {
  Alert.alert('Worky', errorText(e))
}
export function confirm(title: string, body: string, action: () => void, danger = false) {
  Alert.alert(title, body, [
    { text: '취소', style: 'cancel' },
    { text: '확인', style: danger ? 'destructive' : 'default', onPress: action },
  ])
}
// Nested views handle Android Back before the workspace's stable listener.
export function useInnerBack(enabled: boolean, back: () => void) {
  React.useEffect(() => {
    if (!enabled || Platform.OS !== 'android') return
    const listener = BackHandler.addEventListener('hardwareBackPress', () => {
      back()
      return true
    })
    return () => listener.remove()
  }, [enabled, back])
}
export function useTask() {
  const ref = React.useRef(false)
  const [busy, set] = React.useState(false)
  function run(task: () => Promise<void>) {
    if (ref.current) return
    ref.current = true
    set(true)
    void task()
      .catch(fail)
      .finally(() => {
        ref.current = false
        set(false)
      })
  }
  return { busy, run }
}
