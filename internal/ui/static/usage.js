import { getJSON } from './api.js'
import { el } from './dom.js'

export async function renderUsage(root) {
  root.replaceChildren(el('p', null, 'Loading usage…'))
  let body
  try {
    body = await getJSON('/api/usage')
  } catch (err) {
    root.replaceChildren(el('p', { class: 'note' }, err.message || 'usage unavailable'))
    return
  }
  const card = el('section', { class: 'card' })
  card.append(el('h2', null, 'Usage'))
  if (body.note) card.append(el('p', { class: 'note' }, body.note))
  const fresh = el('p', { class: 'muted' })
  const bits = ['source ' + (body.source || 'unknown'), 'price table ' + (body.price_table || 'unknown')]
  if (body.fresh_at) bits.push('fresh ' + body.fresh_at)
  if (body.load_error) bits.push(body.load_error)
  if (body.flush_error) bits.push(body.flush_error)
  fresh.textContent = bits.join(' · ')
  card.append(fresh)
  const models = body.models || []
  if (!models.length) card.append(el('p', null, 'No model usage recorded yet.'))
  for (const model of models) card.append(modelBlock(model))
  const capped = body.capped || []
  if (capped.length) {
    card.append(el('h3', null, 'Cap rejections'))
    for (const item of capped) {
      card.append(el('p', null, (item.model || '') + ' ' + (item.limit || '') + ' resets ' + (item.reset_at || '')))
    }
  }
  root.replaceChildren(card)
}

function modelBlock(model) {
  const box = el('section', { class: 'usage-model' })
  const title = model.model + (model.provider_model && model.provider_model !== model.model ? ' (' + model.provider_model + ')' : '')
  box.append(el('h3', null, title))
  const cost = model.cost_status === 'estimated' && model.cost_usd != null
    ? 'estimated $' + Number(model.cost_usd).toFixed(8) + ' (not an invoice)'
    : 'cost ' + (model.cost_status || 'unknown')
  box.append(el('p', null, [
    (model.requests || 0) + ' requests',
    (model.errors || 0) + ' errors',
    (model.input_tokens || 0) + ' input',
    (model.output_tokens || 0) + ' output',
    (model.thinking_tokens || 0) + ' thinking',
    (model.unknown_usage || 0) + ' unknown usage',
    cost,
  ].join(' · ')))
  if (model.voice_seconds) box.append(el('p', { class: 'muted' }, 'voice ' + model.voice_seconds + 's' + (model.audio_bytes ? ', audio ' + model.audio_bytes + ' bytes' : '')))
  const caps = model.caps || {}
  for (const name of ['rpm', 'tpm', 'rpd', 'vpd', 'cpd']) {
    const cap = caps[name]
    if (!cap) continue
    const limit = Number(cap.limit) > 0 ? String(cap.limit) : 'unlimited'
    box.append(el('p', { class: cap.blocked ? 'note' : 'muted' }, name + ' used ' + cap.used + ' / ' + limit + ' resets ' + (cap.reset_at || '')))
  }
  for (const component of model.components || []) {
    box.append(el('p', { class: 'muted' }, component.component + ': ' + (component.requests || 0) + ' requests, ' + (component.errors || 0) + ' errors'))
  }
  if (model.persist) box.append(el('p', { class: 'muted' }, 'persist ' + model.persist + (model.persisted_version ? ' v' + model.persisted_version : '')))
  return box
}
