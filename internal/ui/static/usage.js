import { api } from './api.js'
import { el } from './dom.js'

export function mountUsage(root) {
  const title = el('h2', {}, 'Usage')
  const status = el('span', { class: 'muted' })
  const refreshBtn = el('button', { type: 'button', class: 'icon-btn', title: 'Refresh', 'aria-label': 'Refresh usage' }, '↻')
  const toolbar = el('div', { class: 'graph-toolbar' }, title, el('div', { class: 'graph-actions' }, status, refreshBtn))
  const body = el('div', { class: 'usage-body' })
  const card = el('div', { class: 'graph-card usage-card' }, toolbar, body)
  root.append(card)

  const load = async () => {
    try {
      const data = await api.usage()
      render(body, data)
      const n = (data.models || []).length
      status.textContent = n ? n + ' model' + (n === 1 ? '' : 's') : 'no usage yet'
    } catch (err) {
      body.replaceChildren(el('p', { class: 'graph-empty' }, 'Could not load usage: ' + (err.message || 'unavailable')))
      status.textContent = ''
    }
  }
  refreshBtn.addEventListener('click', load)
  return { load }
}

export async function renderUsage(root) {
  const mounted = mountUsage(root)
  return mounted.load()
}

function render(root, data) {
  const models = data.models || []
  const kids = []
  if (data.note) kids.push(el('p', { class: 'usage-note muted' }, data.note))
  const bits = ['source ' + (data.source || 'unknown'), 'price table ' + (data.price_table || 'unknown')]
  if (data.fresh_at) bits.push('fresh ' + data.fresh_at)
  if (data.load_error) bits.push(data.load_error)
  if (data.flush_error) bits.push(data.flush_error)
  kids.push(el('p', { class: 'muted' }, bits.join(' · ')))
  if (!models.length) {
    kids.push(el('p', { class: 'muted' }, 'No model usage recorded yet.'))
    root.replaceChildren(...kids)
    return
  }
  for (const model of models) kids.push(modelBlock(model))
  const capped = data.capped || []
  if (capped.length) {
    kids.push(el('h3', { class: 'usage-sub' }, 'Cap rejections'))
    for (const item of capped) {
      kids.push(el('p', {}, (item.model || '') + ' ' + (item.limit || '') + ' resets ' + (item.reset_at || '')))
    }
  }
  root.replaceChildren(...kids)
}

function modelBlock(model) {
  const box = el('section', { class: 'usage-model' })
  const title = model.model + (model.provider_model && model.provider_model !== model.model ? ' (' + model.provider_model + ')' : '')
  box.append(el('h3', {}, title))
  const cost = model.cost_status === 'estimated' && model.cost_usd != null
    ? 'estimated $' + Number(model.cost_usd).toFixed(8) + ' (not an invoice)'
    : 'cost ' + (model.cost_status || 'unknown')
  box.append(el('p', {}, [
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
  for (const name of ['rpm', 'tpm', 'rph', 'tph', 'rpd', 'tpd', 'vpd', 'cpd']) {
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
