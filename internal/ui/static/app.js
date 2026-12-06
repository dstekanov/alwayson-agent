import { getJSON } from './api.js'
import { renderChat } from './chat.js'
import { renderDetail } from './detail.js'
import { el } from './dom.js'
import { renderEvents } from './events.js'
import { loadGraph, mountGraph } from './graph.js'
import { renderHealth } from './health.js'
import { renderIssues } from './issues.js'

const view = document.querySelector('#view')
const banner = document.querySelector('#status')
let config = { chat: false, voice: false }
let graph

async function boot() {
  try {
    config = await getJSON('/api/config')
  } catch (err) {
    banner.textContent = err.message || 'config unavailable'
  }
  document.querySelectorAll('nav button').forEach((button) => {
    button.addEventListener('click', () => show(button.dataset.view))
  })
  document.addEventListener('alwayson-open', (event) => {
    const detail = document.querySelector('#detail')
    if (detail) detail.replaceChildren(renderDetail(event.detail))
  })
  const hash = location.hash.replace('#', '').split('?')[0]
  show(hash || 'graph')
}

async function show(name) {
  document.querySelectorAll('nav button').forEach((button) => {
    button.classList.toggle('on', button.dataset.view === name)
  })
  if (name === 'events') return renderEvents(view)
  if (name === 'issues') return renderIssues(view)
  if (name === 'health') return renderHealth(view)
  if (name === 'chat') return renderChat(view, config)
  view.replaceChildren(el('p', null, 'Loading catalog…'))
  try {
    graph = graph || await loadGraph(false)
  } catch (err) {
    view.replaceChildren(el('p', { class: 'note' }, err.message || 'catalog unavailable'))
    return
  }
  const wrap = el('div', { class: 'graph-wrap' })
  const detail = el('div', { id: 'detail' })
  detail.append(renderDetail(null))
  view.replaceChildren(wrap, detail)
  mountGraph(wrap, graph, (node) => detail.replaceChildren(renderDetail(node)))
  if (graph.note && (!graph.nodes || graph.nodes.length === 0)) banner.textContent = graph.note
  else if (graph.stale) banner.textContent = graph.note || 'catalog is stale'
  else banner.textContent = ''
}

boot()
