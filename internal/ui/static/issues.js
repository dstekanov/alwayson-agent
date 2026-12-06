import { api } from './api.js'
import { ago, el, sev } from './dom.js'

export function mountIssues(root, { onIssue } = {}) {
  const state = { status: 'open', min_severity: '', service: '' }
  const select = (key, options) => {
    const node = el('select')
    for (const [v, label] of options) {
      const opt = el('option', { value: v }, label)
      if (v === state[key]) opt.selected = true
      node.append(opt)
    }
    node.addEventListener('change', () => {
      state[key] = node.value
      load()
    })
    return node
  }
  const service = el('input', { placeholder: 'service' })
  service.addEventListener('change', () => {
    state.service = service.value.trim()
    load()
  })
  const status = el('span', { class: 'muted' })
  const body = el('tbody')
  root.append(
    el('div', { class: 'filters' },
      select('status', [['open', 'open'], ['closed', 'closed'], ['any', 'any']]),
      select('min_severity', [['', 'any severity'], ['info', '≥ info'], ['warning', '≥ warning'], ['critical', 'critical']]),
      service, status),
    el('table', {}, el('thead', {}, el('tr', {},
      ...['id', 'severity', 'service', 'status', 'events', 'last seen', 'reason'].map((h) => el('th', {}, h)))), body),
  )

  async function load() {
    try {
      const { issues = [], total = 0, note } = await api.issues({
        status: state.status || undefined,
        min_severity: state.min_severity || undefined,
        service: state.service || undefined,
        limit: 100,
      })
      body.replaceChildren(...issues.map((i) => {
        const row = el('tr', { class: 'click' },
          el('td', {}, i.issue_id || ''),
          el('td', {}, sev(i.severity), i.starting_severity ? el('span', { class: 'muted' }, ' starting ' + i.starting_severity) : ''),
          el('td', {}, i.service || ''),
          el('td', {}, i.status || ''),
          el('td', {}, i.event_count ?? ''),
          el('td', { title: i.last_seen || '' }, ago(i.last_seen)),
          el('td', {}, (i.events && i.events[0] && i.events[0].reason) || ''))
        row.addEventListener('click', () => onIssue?.(i.issue_id))
        return row
      }))
      status.textContent = issues.length + ' of ' + total + (note ? ' · ' + note : '')
    } catch (err) {
      status.textContent = 'error: ' + (err.message || 'issues unavailable')
    }
  }
  load()
  setInterval(() => { if (root.classList.contains('active')) load() }, 15000)
  return { load }
}
