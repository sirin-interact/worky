import React, { useMemo, useState } from 'react'
import { ScrollView, Text, View, Linking } from 'react-native'
import * as Clipboard from 'expo-clipboard'
import MarkdownIt from 'markdown-it'
import hljs from 'highlight.js/lib/core'
import javascript from 'highlight.js/lib/languages/javascript'
import typescript from 'highlight.js/lib/languages/typescript'
import python from 'highlight.js/lib/languages/python'
import json from 'highlight.js/lib/languages/json'
import bash from 'highlight.js/lib/languages/bash'
import rust from 'highlight.js/lib/languages/rust'
import go from 'highlight.js/lib/languages/go'
import diff from 'highlight.js/lib/languages/diff'
import { Button, Panel, s, Txt, useColors, mono, fail } from './ui'
import type { Line, Session } from './protocol'
import { agents } from './protocol'

const md = new MarkdownIt({ html: false, linkify: false, breaks: true })
for (const [key, grammar] of Object.entries({ javascript, typescript, python, json, bash, rust, go, diff }))
  hljs.registerLanguage(key, grammar)
type Token = ReturnType<typeof md.parse>[number]
type CodeNode = { scope?: string; children: (CodeNode | string)[] }
function Code({ source, language }: { source: string; language: string }) {
  const c = useColors(),
    [copied, set] = useState('')
  const code = useMemo(() => {
    if (!language || source.length > 18000 || !hljs.getLanguage(language)) return source
    try {
      const result = hljs.highlight(source, { language, ignoreIllegals: true })
      const walk = (node: CodeNode | string, i: number): React.ReactNode => {
        if (typeof node === 'string') return node
        const v = node.scope || ''
        const color = /comment/.test(v)
          ? c.muted
          : /string|addition/.test(v)
            ? c.bg === '#fdfcf9'
              ? '#23794a'
              : '#8ed3a0'
            : /keyword|type|built_in/.test(v)
              ? c.accent
              : /number|literal/.test(v)
                ? c.gold
                : /deletion/.test(v)
                  ? c.red
                  : undefined
        return (
          <Text key={i} style={color ? { color } : undefined}>
            {node.children.map(walk)}
          </Text>
        )
      }
      return walk((result._emitter as unknown as { root: CodeNode }).root, 0)
    } catch {
      return source
    }
  }, [language, source, c])
  return (
    <Panel>
      <View style={s.row}>
        <Txt small style={s.flex}>
          {language || '코드'}
        </Txt>
        <Button
          icon="copy"
          label={copied && copied === source ? '복사됨' : '코드 복사'}
          onPress={() =>
            void Clipboard.setStringAsync(source)
              .then(() => set(source))
              .catch(fail)
          }
        />
      </View>
      <ScrollView horizontal>
        <Txt selectable style={{ fontFamily: mono, fontSize: 13, lineHeight: 20 }}>
          {code}
        </Txt>
      </ScrollView>
    </Panel>
  )
}
function Inline({ token, bold, size }: { token: Token; bold: boolean; size: number }) {
  const c = useColors()
  let strong = 0,
    em = 0,
    del = 0,
    link = ''
  return (
    <Txt selectable style={{ fontSize: size, lineHeight: size + 8 }}>
      {token.children?.map((t, i) => {
        switch (t.type) {
          case 'strong_open':
            strong++
            return null
          case 'strong_close':
            strong--
            return null
          case 'em_open':
            em++
            return null
          case 'em_close':
            em--
            return null
          case 's_open':
            del++
            return null
          case 's_close':
            del--
            return null
          case 'link_open':
            link = t.attrGet('href') || ''
            return null
          case 'link_close':
            link = ''
            return null
          case 'hardbreak':
          case 'softbreak':
            return '\n'
        }
        const url = link,
          code = t.type === 'code_inline'
        return (
          <Text
            key={i}
            onPress={/^https?:\/\//i.test(url) ? () => void Linking.openURL(url).catch(fail) : undefined}
            style={{
              fontFamily: code ? mono : undefined,
              fontWeight: bold || strong ? '700' : '400',
              fontStyle: em ? 'italic' : 'normal',
              textDecorationLine: del ? 'line-through' : url ? 'underline' : 'none',
              color: code || url ? c.accent : c.ink,
              backgroundColor: code ? c.raised : undefined,
            }}
          >
            {t.content}
          </Text>
        )
      })}
    </Txt>
  )
}
export const Markdown = React.memo(function Markdown({ value }: { value: string }) {
  const c = useColors(),
    tokens = useMemo(() => {
      try {
        return md.parse(value, {})
      } catch {
        return []
      }
    }, [value])
  if (!tokens.length) return <Txt selectable>{value}</Txt>
  let quote = 0,
    heading = 0,
    bullet = '',
    table = false
  const lists: number[] = []
  return (
    <View style={{ gap: 7 }}>
      {tokens.map((t, i) => {
        switch (t.type) {
          case 'fence':
          case 'code_block':
            return <Code key={i} language={t.info.trim().split(/\s/)[0]} source={t.content} />
          case 'heading_open':
            heading = Number(t.tag.slice(1))
            break
          case 'heading_close':
            heading = 0
            break
          case 'blockquote_open':
            quote++
            break
          case 'blockquote_close':
            quote--
            break
          case 'bullet_list_open':
            lists.push(-1)
            break
          case 'ordered_list_open':
            lists.push(Number(t.attrGet('start') || 1))
            break
          case 'ordered_list_close':
          case 'bullet_list_close':
            lists.pop()
            break
          case 'list_item_open':
            bullet = lists.at(-1) === -1 ? '•' : String(lists[lists.length - 1]++) + '.'
            break
          case 'hr':
            return <View key={i} style={{ height: 1, backgroundColor: c.line }} />
          case 'table_open':
            table = true
            break
          case 'table_close':
            table = false
            break
          case 'tr_open': {
            const cells = []
            for (let j = i + 1; j < tokens.length && tokens[j].type !== 'tr_close'; j++)
              if (tokens[j].type === 'inline') cells.push(tokens[j])
            return (
              <View
                key={i}
                style={[s.row, { alignItems: 'flex-start', borderBottomWidth: 1, borderColor: c.line }]}
              >
                {cells.map((x, k) => (
                  <View style={s.flex} key={k}>
                    <Inline token={x} bold={tokens[i + 1].tag === 'th'} size={13} />
                  </View>
                ))}
              </View>
            )
          }
          case 'inline': {
            if (table) return null
            const prefix = bullet
            bullet = ''
            return (
              <View
                key={i}
                style={[
                  s.row,
                  {
                    alignItems: 'flex-start',
                    marginLeft: Math.max(0, lists.length - 1) * 12,
                    borderLeftWidth: quote ? 3 : 0,
                    borderColor: c.line,
                    paddingLeft: quote ? 10 : 0,
                  },
                ]}
              >
                {!!prefix && <Txt color={c.muted}>{prefix}</Txt>}
                <View style={s.flex}>
                  <Inline token={t} bold={!!heading} size={heading ? Math.max(16, 23 - heading * 2) : 15} />
                </View>
              </View>
            )
          }
        }
        return null
      })}
    </View>
  )
})
function Step({ item }: { item: Extract<Line, { title: string }> }) {
  const c = useColors(),
    [expanded, set] = useState(item.status === 'failed')
  return (
    <View style={{ gap: 6 }}>
      <Button
        icon={expanded ? 'chevron-down' : 'chevron-right'}
        label={item.title + ' · ' + item.status}
        danger={item.status === 'failed'}
        style={{ justifyContent: 'flex-start' }}
        onPress={() => set(!expanded)}
      />
      {expanded && (
        <>
          <Txt small color={c.muted}>
            {new Date(item.at).toLocaleTimeString()}
          </Txt>
          {item.truncated && (
            <Txt small color={c.gold}>
              일부 출력이 생략됐어요. PC에서 전체 내용을 확인하세요.
            </Txt>
          )}
          {!!item.output && (
            <Code language={item.output.startsWith('@@') ? 'diff' : ''} source={item.output} />
          )}
        </>
      )}
    </View>
  )
}
export function Timeline({ rows, agent }: { rows: Line[]; agent: Session['agent'] }) {
  const c = useColors()
  return (
    <>
      {rows.map((m, i) =>
        'title' in m ? (
          <Step key={'step:' + (m.id || i)} item={m} />
        ) : m.mine ? (
          <View
            key={m.id || i}
            style={{
              backgroundColor: c.raised,
              alignSelf: 'flex-end',
              maxWidth: '90%',
              padding: 13,
              borderRadius: 18,
              borderBottomRightRadius: 5,
            }}
          >
            {m.truncated && (
              <Txt small color={c.gold}>
                일부 생략 · PC에서 전체 보기
              </Txt>
            )}
            <Txt selectable>{m.text}</Txt>
          </View>
        ) : (
          <View key={m.id || i} style={{ gap: 6 }}>
            <Txt small color={c.accent} bold>
              {agents[agent]}
            </Txt>
            {m.truncated && (
              <Txt small color={c.gold}>
                일부 생략 · PC에서 전체 보기
              </Txt>
            )}
            <Markdown value={m.text} />
          </View>
        ),
      )}
    </>
  )
}
export function Conversation({ session: f }: { session: Session }) {
  const rows = f.timeline || [...f.messages, ...f.steps].sort((a, b) => (a.at || 0) - (b.at || 0))
  return <Timeline rows={rows} agent={f.agent} />
}
