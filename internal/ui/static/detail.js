import { api } from './api.js'
import { ago, dl, el, sev } from './dom.js'

export function mountDetail(root) {
  const close = () => root.classList.add('hidden')

  function header(title) {
    const btn = el('button', { type: 'button', title: 'close' }, '×')
    btn.addEventListener('click', close)
    return el('h2', {}, title, btn)
  }

  async function service(name) {
    if (!name) return
    root.classList.remove('hidden')
    root.replaceChildren(header(name), el('p', { class: 'muted' }, 'loading…'))
    try {
      const [svc, iss, evs] = await Promise.all([
        api.services({ name }),
        api.issues({ service: name, status: 'any', limit: 20 }),
        api.events({ service: name, limit: 20 }),
      ])
      const s = (svc.services || [])[0] || {}
      root.replaceChildren(
        header(name),
        dl({
          qn: s.qn, namespace: s.namespace, tier: s.tier, team: s.team, domain: s.domain,
          blast_radius: s.blast_radius, dependents: s.dependents, open_issues: s.open_issue_count,
          upstream: (s.upstream || []).join(', '), downstream: (s.downstream || []).join(', '),
        }),
        svc.note ? el('p', { class: 'muted' }, svc.note) : '',
        el('h3', {}, 'Issues (' + (iss.total ?? (iss.issues || []).length) + ')'),
        ...(iss.issues || []).map((i) => el('div', {}, sev(i.severity), ' ', i.issue_id, ' ', el('span', { class: 'muted' }, (i.status || '') + ' · ' + ago(i.last_seen)))),
        el('h3', {}, 'Events (' + (evs.total ?? (evs.events || []).length) + ')'),
        ...(evs.events || []).map((e) => el('div', {}, el('strong', {}, e.reason || ''), ' ×' + (e.series_count ?? e.count ?? ''), ' ', el('span', { class: 'muted' }, ago(e.last_seen)), el('div', { class: 'muted' }, e.message || ''))),
      )
    } catch (err) {
      root.replaceChildren(header(name), el('p', { class: 'error' }, err.message || 'unavailable'))
    }
  }

  async function issue(id) {
    if (!id) return
    root.classList.remove('hidden')
    root.replaceChildren(header(id), el('p', { class: 'muted' }, 'loading…'))
    try {
      const { issues = [] } = await api.issues({ issue_id: id, status: 'any' })
      const i = issues[0]
      if (!i) throw new Error('issue not found')
      const d = i.decision || {}
      root.replaceChildren(
        header(id),
        el('p', {}, sev(i.severity), ' ', i.status || ''),
        dl({
          service: i.service, starting_severity: i.starting_severity, events: i.event_count,
          series_count: i.series_count, first_seen: i.first_seen, last_seen: i.last_seen,
          workspace: i.workspace, tier: i.tier, team: i.team,
        }),
        i.decision ? el('h3', {}, 'Last decision') : '',
        i.decision ? dl({ verdict: d.verdict, model: d.model, state: d.state, fallback: d.fallback, probability: d.probability }) : '',
        el('h3', {}, 'Events'),
        ...(i.events || []).map((e) => el('div', {}, el('strong', {}, e.reason || ''), ' ×' + (e.series_count ?? ''), ' ', el('span', { class: 'muted' }, e.event_name || ''), el('div', { class: 'muted' }, e.note || ''))),
      )
    } catch (err) {
      root.replaceChildren(header(id), el('p', { class: 'error' }, err.message || 'unavailable'))
    }
  }

  return { service, issue }
}

export function renderDetail(node) {
  const card = el('aside', { class: 'card detail' })
  if (!node) {
    card.append(el('p', {}, 'Select a service.'))
    return card
  }
  card.append(el('h2', {}, node.name || 'service'))
  const rows = [
    ['qn', node.qn],
    ['namespace', node.namespace],
    ['team', node.team],
    ['domain', node.domain],
    ['blast', node.blast_radius != null ? String(node.blast_radius) : ''],
    ['status', node.kind || node.severity],
    ['open issues', String(node.open_issues || 0)],
    ['events', String(node.event_count || 0)],
    ['upstream', (node.upstream || []).join(', ') || 'none'],
    ['downstream', (node.downstream || []).join(', ') || 'none'],
  ]
  for (const [label, value] of rows) {
    card.append(el('p', {}, el('span', { class: 'k' }, label + ': '), value || 'unknown'))
  }
  return card
}
