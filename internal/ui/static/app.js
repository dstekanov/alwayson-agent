import { api } from './api.js'
import { mountChat } from './chat.js'
import { mountDetail } from './detail.js'
import { mountEvents } from './events.js'
import { mountGraph } from './graph.js'
import { renderBanner } from './health.js'
import { mountIssues } from './issues.js'
import { mountUsage } from './usage.js'

const $ = (sel) => document.querySelector(sel)

function parseHash() {
  const raw = (location.hash || '#').slice(1)
  const i = raw.indexOf('?')
  let view = (i >= 0 ? raw.slice(0, i) : raw) || 'graph'
  if (view === 'health' || view === 'chat') view = 'graph'
  const qs = i >= 0 ? raw.slice(i + 1) : ''
  return { view, qs }
}

function writeHash(view, qs) {
  const next = qs ? '#' + view + '?' + qs : '#' + view
  if (location.hash !== next) history.replaceState(null, '', next)
}

async function main() {
  const config = await api.config().catch(() => ({ chat: false, voice: false }))
  $('#meta').textContent = [config.workspace, config.version].filter(Boolean).join(' · ')

  const detail = mountDetail($('#detail'))
  const views = {
    graph: mountGraph($('#view-graph'), {
      onService: (name) => detail.service(name),
      onHash: (qs) => {
        if ($('#view-graph').classList.contains('active')) writeHash('graph', qs)
      },
    }),
    events: mountEvents($('#view-events'), { onService: (name) => detail.service(name) }),
    issues: mountIssues($('#view-issues'), { onIssue: (id) => detail.issue(id) }),
    usage: mountUsage($('#view-usage')),
  }
  mountChat($('#chat'), config, {
    onIssue: (id) => detail.issue(id),
    onService: (name) => {
      detail.service(name)
      if (views.graph.applyHash) views.graph.applyHash('q=' + encodeURIComponent(name))
    },
  })

  const show = (name) => {
    if (!views[name]) name = 'graph'
    document.querySelectorAll('#tabs button').forEach((b) => b.classList.toggle('active', b.dataset.view === name))
    document.querySelectorAll('.view').forEach((v) => v.classList.toggle('active', v.id === 'view-' + name))
    views[name].load()
    const qs = name === 'graph' && views.graph.hashQuery ? views.graph.hashQuery() : ''
    writeHash(name, qs)
  }
  document.querySelectorAll('#tabs button').forEach((b) => b.addEventListener('click', () => show(b.dataset.view)))

  const initial = parseHash()
  if (initial.view === 'graph' && initial.qs && views.graph.applyHash) views.graph.applyHash(initial.qs)
  show(initial.view)

  window.addEventListener('hashchange', () => {
    const { view, qs } = parseHash()
    if (view === 'graph' && views.graph.applyHash) views.graph.applyHash(qs)
    show(view)
  })

  const health = $('#health')
  renderBanner(health)
  setInterval(() => renderBanner(health), 60000)
}

main()
