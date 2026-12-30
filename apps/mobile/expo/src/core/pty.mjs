// xterm uses onData for both typing and replies. Only forward answers emitted
// during query parsing. Explicit user input goes through key() separately.
export function queryReplies(screen, offsets, head, send) {
  const parser = screen.parser
  let answering = false
  const replies = []
  const query = () => {
    if (!answering) {
      answering = true
      queueMicrotask(() => {
        answering = false
        if (replies.length) send(replies.splice(0))
      })
    }
    return false
  }
  for (const spec of [
    { final: 'c' },
    { prefix: '>', final: 'c' },
    { prefix: '=', final: 'c' },
    { final: 'n' },
    { prefix: '?', final: 'n' },
    { final: 't' },
    { intermediates: '$', final: 'p' },
    { prefix: '?', intermediates: '$', final: 'p' },
    { prefix: '?', final: 'u' },
    { prefix: '>', final: 'q' },
  ])
    parser.registerCsiHandler(spec, query)
  for (const intermediates of ['$', '+']) parser.registerDcsHandler({ intermediates, final: 'q' }, query)
  for (const code of [4, 10, 11, 12]) parser.registerOscHandler(code, query)
  screen.onData((data) => {
    const offset = offsets[0]
    if (answering && offset > head) replies.push({ offset, data })
  })
}
export function summary(session) {
  const status = session.removed
    ? '닫힘'
    : session.asleep
      ? '절전'
      : session.limited
        ? '사용 한도 도달'
        : session.status === 'exited'
          ? '종료' + (session.exitCode == null ? '' : ' · ' + session.exitCode)
          : { working: '작업 중', waiting: '답변 필요', done: '완료' }[session.state] || '실행 중'
  return [session.title || session.name, status, session.model].filter(Boolean).join(' · ')
}
