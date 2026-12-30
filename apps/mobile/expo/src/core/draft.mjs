// Retain a submission across an uncertain network failure, not across edits
// to the message. A confirmed second send of identical text gets a new ID.
const unconfirmed = new WeakMap()

function requestId() {
  const bytes = crypto.getRandomValues(new Uint8Array(16))
  return Array.from(bytes, (byte) => byte.toString(16).padStart(2, '0')).join('')
}

// Only the first selection follows the session. Losing an effort never
// changes the model, and a disconnected session has no authoritative list.
export function syncDraft(draft, session) {
  const pending = unconfirmed.get(draft)
  if (pending && session.accepted?.includes(pending.id)) acknowledge(draft, pending)
  if (!session.busy || !session.steer) draft.mode = 'queue'
  if (session.desktop) {
    draft.model = session.model
    draft.effort = session.effort
    return
  }
  if (draft.choosing || !session.ready || !session.models.length) return
  let model = session.models.find((m) => m.id === draft.model)
  if (!model) {
    if (draft.model && (draft.text || draft.ref || draft.photo)) return
    draft.model = session.model
    draft.effort = ''
    model = session.models.find((m) => m.id === draft.model)
  }
  if (!model || model.efforts.includes(draft.effort)) return
  const level = model.id === session.model ? session.effort : model.default
  draft.effort = model.efforts.includes(level) ? level : ''
}

export async function chooseModel(draft, session, model, choose) {
  if (draft.choosing) throw Error('모델 변경이 진행 중입니다.')
  // Idle ACP sessions discover effort options immediately. Queued turns switch models at start.
  if (choose && !session.busy && ['gemini', 'agy'].includes(session.agent)) {
    draft.choosing = true
    try {
      const result = await choose(model.id)
      if (result.model !== model.id) throw Error('선택한 모델로 변경하지 못했어요.')
      const selected = result.models?.find((m) => m.id === model.id)
      if (draft.model !== model.id || !selected?.efforts.includes(draft.effort))
        draft.effort = result.effort || ''
      draft.model = model.id
    } finally {
      delete draft.choosing
    }
    return
  }
  draft.model = model.id
  draft.effort =
    [draft.effort, model.default, 'medium'].find((v) => model.efforts.includes(v)) || model.efforts[0] || ''
}

// A queued turn can replace the active one without an intervening idle state.
// Use the live selection for steering and keep the draft's own selection for later.
export function draftSettings(draft, session) {
  return session.busy && draft.mode === 'steer' ? session : draft
}

export async function sendDraft(draft, session, send, newId = requestId) {
  if (draft.choosing) throw Error('모델 변경이 끝난 뒤 전송하세요.')
  const { text, ref, photo, mode } = draft
  const { model, effort } = draftSettings(draft, session)
  const previous = unconfirmed.get(draft)
  const retry = previous && previous.text === text && previous.ref === ref && previous.photo === photo
  const attempt = { id: retry ? previous.id : newId(), text, ref, photo, mode }
  unconfirmed.set(draft, attempt)
  const result = await send({
    requestId: attempt.id,
    ...(session.desktop ? { conversation: session.conversation } : {}),
    text: (ref ? ref.text + '\n\n' : '') + text.trim(),
    model,
    effort,
    mode: session.busy && (!session.desktop || session.runId) ? mode : 'start',
    ...(session.busy && session.runId ? { runId: session.runId } : {}),
    photo,
  })
  acknowledge(draft, attempt)
  return result
}

function acknowledge(draft, attempt) {
  if (unconfirmed.get(draft) !== attempt) return
  unconfirmed.delete(draft)
  if (draft.text === attempt.text) draft.text = ''
  if (draft.ref === attempt.ref) draft.ref = null
  if (draft.photo === attempt.photo) draft.photo = ''
  if (draft.mode === attempt.mode) draft.mode = 'queue'
}
