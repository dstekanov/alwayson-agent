import { api } from './api.js'
import { ago, el } from './dom.js'

const windows = { '15m': 15 * 60 * 1000, '1h': 3600 * 1000, '6h': 6 * 3600 * 1000, '24h': 24 * 3600 * 1000, '7d': 7 * 24 * 3600 * 1000 }

function sinceRFC3339(rel) {
  const ms = windows[rel]
  if (!ms) return undefined
  return new Date(Date.now() - ms).toISOString()
}

export function mountEvents(root, { onService } = {}) {
  const state = { reason: '', namespace: '', service: '', since: '1h', auto: true }
  const input = (key, placeholder) => {
    const node = el('input', { placeholder, value: state[key] })
    node.addEventListener('change', () => {
      state[key] = node.value.trim()
      load()
    })
    return node
  }
  const auto = el('input', { type: 'checkbox' })
  auto.checked = true
  auto.addEventListener('change', () => { state.auto = auto.checked })
  const since = el('select')
  for (const v of ['15m', '1h', '6h', '24h', '7d', '']) {
    const opt = el('option', { value: v }, v || 'all')
    if (v === state.since) opt.selected = true
    since.append(opt)
  }
  since.addEventListener('change', () => {
    state.since = since.value
    load()
  })
  const status = el('span', { class: 'muted' })
  const body = el('tbody')
  root.append(
    el('div', { class: 'filters' },
      input('reason', 'reason'), input('namespace', 'namespace'), input('service', 'service'),
      since, el('label', {}, auto, ' auto-refresh'), status),
    el('table', {}, el('thead', {}, el('tr', {},
      ...['last seen', 'reason', 'object', 'count', 'service', 'outcome', 'message'].map((h) => el('th', {}, h)))), body),
  )

  async function load() {
    try {
      const { events = [], total = 0, note } = await api.events({
        reason: state.reason || undefined,
        namespace: state.namespace || undefined,
        service: state.service || undefined,
        since: sinceRFC3339(state.since),
        limit: 100,
      })
      body.replaceChildren(...events.map((e) => {
        const row = el('tr', { class: e.service ? 'click' : '' },
          el('td', { title: e.last_seen || '' }, ago(e.last_seen)),
          el('td', {}, e.reason || ''),
          el('td', {}, (e.involved_kind || '') + ' ' + (e.involved_namespace || '') + '/' + (e.involved_name || '')),
          el('td', {}, e.series_count ?? e.count ?? ''),
          el('td', {}, e.service || ''),
          el('td', { class: 'muted' }, e.outcome || ''),
          el('td', {}, e.message || ''))
        if (e.service) row.addEventListener('click', () => onService?.(e.service))
        return row
      }))
      status.textContent = events.length + ' of ' + total + (note ? ' · ' + note : '')
    } catch (err) {
      status.textContent = 'error: ' + (err.message || 'events unavailable')
    }
  }
  load()
  setInterval(() => { if (state.auto && root.classList.contains('active')) load() }, 10000)
  return { load }
}
