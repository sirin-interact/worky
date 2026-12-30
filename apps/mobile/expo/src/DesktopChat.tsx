import React, { useState } from 'react'
import { View } from 'react-native'
import type { Client, Approval, Draft, Line, Session } from './protocol'
import { Button, Txt, Panel, Field, s, useColors, useTask, confirm } from './ui'
import { Timeline } from './Conversation'

export function DesktopAsk({
  request: a,
  draft,
  busy,
  answer,
  terminal,
}: {
  request: Approval
  draft: Draft
  busy: boolean
  answer: (v: unknown) => void
  terminal: () => void
}) {
  const c = useColors(),
    [values, update] = useState(() => draft.answers.get(a.key) || new Map<string, string>())
  function set(id: string, value: string) {
    const next = new Map(values).set(id, value)
    for (const q of a.questions || []) {
      if (q.many) continue
      if (id === 'options:' + q.id && value !== '[]') next.delete('text:' + q.id)
      if (id === 'text:' + q.id && value.trim()) next.delete('options:' + q.id)
    }
    draft.answers.set(a.key, next)
    update(next)
  }
  const questions = a.questions || []
  const chosen = (id: string) => JSON.parse(values.get('options:' + id) || '[]') as string[]
  const answers = questions.map((q) => ({
    questionId: q.id,
    options: chosen(q.id),
    text: values.get('text:' + q.id)?.trim() || undefined,
  }))
  return (
    <Panel>
      <Txt bold color={c.gold}>
        {a.label} · {a.optional ? '선택 사항' : '답변 필요'}
      </Txt>
      {!!a.detail && <Txt selectable>{a.detail}</Txt>}
      {a.incomplete && (
        <Txt color={c.gold}>
          승인할 내용이 일부 생략됐어요. PC 또는 터미널에서 전체 내용을 확인한 뒤 답변하세요.
        </Txt>
      )}
      {a.incomplete || !a.here || (!questions.length && !a.options?.length) ? (
        <Button disabled={busy} label="터미널에서 답변" onPress={terminal} />
      ) : questions.length ? (
        <>
          {questions.map((q) => (
            <View key={q.id} style={{ gap: 8 }}>
              <Txt bold>{q.question}</Txt>
              {q.options?.map((o) => {
                const id = o.id!,
                  items = chosen(q.id),
                  active = items.includes(id)
                return (
                  <Button
                    key={id}
                    active={active}
                    label={[o.label, o.text].filter(Boolean).join(' · ')}
                    onPress={() => {
                      set(
                        'options:' + q.id,
                        JSON.stringify(
                          active ? items.filter((x) => x !== id) : q.many ? [...items, id] : [id],
                        ),
                      )
                    }}
                  />
                )
              })}
              {(q.other || !q.options?.length) && (
                <Field
                  placeholder="직접 답변"
                  value={values.get('text:' + q.id) || ''}
                  onChangeText={(v) => set('text:' + q.id, v)}
                />
              )}
            </View>
          ))}
          <Button
            primary
            label="답변 보내기"
            disabled={busy || answers.some((x) => !x.text && !x.options.length)}
            onPress={() => answer({ answers })}
          />
        </>
      ) : (
        a.options?.map((o) => {
          const reply = values.get('reply:' + o.id)?.trim(),
            scope = ({ session: '세션', project: '프로젝트', user: '사용자 전체' } as Record<string, string>)[
              o.scope || ''
            ]
          const label = [o.decision === 'allow' ? '허용' : '거절', scope, o.rule, o.mode]
            .filter(Boolean)
            .join(' · ')
          const submit = () => answer({ choice: o.id, text: reply || undefined })
          return (
            <View key={o.id} style={{ gap: 6 }}>
              {o.reply && (
                <Field
                  value={values.get('reply:' + o.id) || ''}
                  placeholder="의견 입력 (선택)"
                  onChangeText={(v) => set('reply:' + o.id, v)}
                />
              )}
              <Button
                label={label}
                disabled={busy}
                danger={o.decision === 'deny'}
                onPress={() =>
                  o.rule || o.scope || o.mode
                    ? confirm('이 권한 설정을 적용할까요?', label, submit)
                    : submit()
                }
              />
            </View>
          )
        })
      )}
    </Panel>
  )
}
export function TaskList({ session: f, client }: { session: Session; client: Client }) {
  const [detail, show] = useState<{ id: string; rows: Line[] }>(),
    { run, busy } = useTask()
  if (!f.tasks?.length) return null
  return (
    <Panel>
      <Txt bold>하위 작업 · {f.tasks.length}</Txt>
      {f.tasks.map((t) => (
        <View key={t.id} style={{ gap: 6 }}>
          <Txt>{t.title || t.name}</Txt>
          <Txt small>
            {[
              t.name,
              t.state,
              t.tokens != null ? t.tokens + ' 토큰' : '',
              t.tools != null ? '도구 ' + t.tools + '회' : '',
            ]
              .filter(Boolean)
              .join(' · ')}
          </Txt>
          {t.type === 'agent' && (
            <Button
              label={detail?.id === t.id ? '접기' : '진행 내역 보기'}
              disabled={busy}
              onPress={() =>
                detail?.id === t.id
                  ? show(undefined)
                  : run(async () => {
                      const r = await client.api<{ timeline: Line[] }>('taskDetail', { id: f.id, task: t.id })
                      show({ id: t.id, rows: r.timeline })
                    })
              }
            />
          )}
          {detail?.id === t.id && <Timeline rows={detail.rows} agent={f.agent} />}
        </View>
      ))}
    </Panel>
  )
}
export const progress: Record<string, string> = {
  thinking: '생각 중',
  writing: '작성 중',
  tool: '도구 실행 중',
  asking: '답변 대기',
  agents: '하위 작업 진행 중',
  compacting: '대화 정리 중',
}
