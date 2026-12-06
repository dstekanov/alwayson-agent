import { getJSON } from './api.js'
import { el } from './dom.js'

export async function renderHealth(root) {
  root.replaceChildren(el('p', null, 'Loading health…'))
  let body
  try {
    body = await getJSON('/api/health')
  } catch (err) {
    root.replaceChildren(el('p', { class: 'note' }, err.message || 'health unavailable'))
    return
  }
  const status = body.status || 'unavailable'
  const card = el('section', { class: 'card' })
  card.append(el('h2', null, 'Reflection'))
  card.append(el('p', { class: 'status ' + status }, status))
  if (body.note) card.append(el('p', { class: 'note' }, body.note))
  const record = (body.records || [])[0]
  if (record) {
    if (record.summary) card.append(el('p', null, record.summary))
    const when = record.at || record.last_attempt_at
    if (when) card.append(el('p', { class: 'muted' }, 'updated ' + when))
    if (status === 'stale') card.append(el('p', { class: 'note' }, 'This summary is stale.'))
    if (record.last_error) card.append(el('p', { class: 'note' }, record.last_error))
    if (record.prompt_status) card.append(el('p', { class: 'muted' }, 'prompt ' + record.prompt_status + ' ' + (record.prompt_version || '')))
  } else if (!body.note) {
    card.append(el('p', { class: 'note' }, 'No reflection pass has been attempted in this process.'))
  }
  root.replaceChildren(card)
}
