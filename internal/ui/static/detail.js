import { el } from './dom.js'

export function renderDetail(node) {
  const card = el('aside', { class: 'card detail' })
  if (!node) {
    card.append(el('p', null, 'Select a service.'))
    return card
  }
  card.append(el('h2', null, node.name || 'service'))
  const rows = [
    ['qn', node.qn],
    ['namespace', node.namespace],
    ['team', node.team],
    ['domain', node.domain],
    ['status', node.kind || node.severity],
    ['open issues', String(node.open_issues || 0)],
    ['events', String(node.event_count || 0)],
    ['upstream', (node.upstream || []).join(', ') || 'none'],
    ['downstream', (node.downstream || []).join(', ') || 'none'],
  ]
  for (const [label, value] of rows) {
    const row = el('p')
    row.append(el('span', { class: 'k' }, label + ': '), document.createTextNode(value || 'unknown'))
    card.append(row)
  }
  return card
}
