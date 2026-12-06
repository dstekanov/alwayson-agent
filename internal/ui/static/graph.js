import { el, svg } from './dom.js'

export function normalize(value) {
  return String(value || '').toLowerCase().replace(/[^a-z0-9]+/g, '')
}

export function matches(node, query) {
  const q = normalize(query)
  if (!q) return true
  return [node.name, node.namespace, node.team, node.domain, node.qn, node.id].some((field) => normalize(field).includes(q))
}

export function filterGraph(nodes, edges, query, hop) {
  const q = String(query || '').trim()
  const matched = new Set()
  for (const node of nodes) if (matches(node, q)) matched.add(node.id)
  const visible = new Set(matched)
  if (hop && q) {
    for (const edge of edges || []) {
      if (matched.has(edge.source)) visible.add(edge.target)
      if (matched.has(edge.target)) visible.add(edge.source)
    }
  }
  return (nodes || []).map((node) => ({ ...node, dim: q ? !visible.has(node.id) : false }))
}

export function readHash(hash) {
  const raw = String(hash || '')
  const body = raw.startsWith('#') ? raw.slice(1) : raw
  const [view, query = ''] = body.split('?')
  const params = new URLSearchParams(query)
  return { view: view || 'graph', q: params.get('q') || '', hop: params.get('hop') === '1' }
}

export function writeHash(q, hop) {
  const params = new URLSearchParams()
  if (q) params.set('q', q)
  if (hop) params.set('hop', '1')
  const tail = params.toString()
  return tail ? '#graph?' + tail : '#graph'
}

export function keyAction(key, tag) {
  const name = String(tag || '').toUpperCase()
  if (key === '/' && name !== 'INPUT' && name !== 'TEXTAREA') return 'focus'
  if (key === 'Enter' && name === 'INPUT') return 'open'
  if (key === 'Escape') return 'clear'
  return ''
}

export function curve(x1, y1, x2, y2) {
  const mx = (x1 + x2) / 2
  const my = (y1 + y2) / 2
  const dx = x2 - x1
  const dy = y2 - y1
  const len = Math.hypot(dx, dy) || 1
  const cx = mx - (dy / len) * 28
  const cy = my + (dx / len) * 28
  return `M ${x1.toFixed(1)} ${y1.toFixed(1)} Q ${cx.toFixed(1)} ${cy.toFixed(1)} ${x2.toFixed(1)} ${y2.toFixed(1)}`
}

export function circleLayout(nodes, cx, cy, radius) {
  const count = Math.max(nodes.length, 1)
  return nodes.map((node, index) => {
    const angle = -Math.PI / 2 + (index * 2 * Math.PI) / count
    return { id: node.id, x: cx + radius * Math.cos(angle), y: cy + radius * Math.sin(angle) }
  })
}

export function treemapLayout(nodes, width, height) {
  const groups = new Map()
  for (const node of nodes) {
    const key = node.namespace || node.domain || 'catalog'
    if (!groups.has(key)) groups.set(key, [])
    groups.get(key).push(node)
  }
  const names = [...groups.keys()].sort()
  const rowH = height / Math.max(names.length, 1)
  const boxes = []
  names.forEach((name, row) => {
    const items = groups.get(name)
    const weight = items.reduce((sum, node) => sum + Math.max(node.event_count || 0, 1), 0)
    let x = 0
    for (const node of items) {
      const w = width * (Math.max(node.event_count || 0, 1) / weight)
      boxes.push({ id: node.id, x, y: row * rowH, w, h: rowH, group: name })
      x += w
    }
  })
  return boxes
}

export function mountGraph(root, data, onOpen) {
  const state = readHash(location.hash)
  let mode = 'graph'
  let query = state.q
  let hop = state.hop
  const card = el('section', { class: 'card graph-card' })
  const head = el('div', { class: 'graph-head' })
  const title = el('h2')
  const search = el('input', { type: 'search', id: 'graph-search', placeholder: 'Search name, namespace, team, domain, qn', 'aria-label': 'Search services' })
  search.value = query
  const hopBox = el('label', { class: 'hop' })
  const hopInput = el('input', { type: 'checkbox' })
  hopInput.checked = hop
  hopBox.append(hopInput, document.createTextNode(' 1-hop'))
  const toggle = el('button', { type: 'button', class: 'pill' }, 'Treemap')
  head.append(title, search, hopBox, toggle)
  const note = el('p', { class: 'note' })
  const legend = el('ul', { class: 'legend' })
  for (const [kind, label] of [['critical', 'Critical'], ['signal', 'Signal'], ['noise', 'Catalog only']]) {
    const item = el('li')
    item.append(el('i', { class: 'dot ' + kind }), document.createTextNode(' ' + label))
    legend.append(item)
  }
  const canvas = el('div', { class: 'canvas' })
  card.append(head, legend, note, canvas)
  root.replaceChildren(card)

  function draw() {
    const nodes = filterGraph(data.nodes || [], data.edges || [], query, hop)
    const shown = nodes.filter((node) => !node.dim).length
    title.textContent = `Service graph (${shown}/${nodes.length})`
    if (!data.nodes || data.nodes.length === 0) note.textContent = data.note || 'catalog is missing'
    else if (data.stale) note.textContent = data.note || 'catalog is stale'
    else note.textContent = data.source ? `source ${data.source}` : ''
    canvas.replaceChildren()
    if (mode === 'treemap') canvas.append(drawTreemap(nodes))
    else canvas.append(drawCircle(nodes, data.edges || []))
    const next = writeHash(query, hop)
    if (location.hash !== next) history.replaceState(null, '', next)
  }

  search.addEventListener('input', () => {
    query = search.value
    draw()
  })
  hopInput.addEventListener('change', () => {
    hop = hopInput.checked
    draw()
  })
  toggle.addEventListener('click', () => {
    mode = mode === 'graph' ? 'treemap' : 'graph'
    toggle.textContent = mode === 'graph' ? 'Treemap' : 'Graph'
    draw()
  })
  search.addEventListener('keydown', (event) => {
    if (keyAction(event.key, 'INPUT') === 'open') {
      event.preventDefault()
      const first = filterGraph(data.nodes || [], data.edges || [], query, hop).find((node) => !node.dim)
      if (first && onOpen) onOpen(first)
    }
    if (keyAction(event.key, 'INPUT') === 'clear') {
      query = ''
      search.value = ''
      draw()
    }
  })
  currentSearch = search
  if (!keysInstalled) {
    keysInstalled = true
    document.addEventListener('keydown', (event) => {
      if (!currentSearch) return
      if (keyAction(event.key, event.target && event.target.tagName) === 'focus') {
        event.preventDefault()
        currentSearch.focus()
      }
    })
  }
  draw()
  return { search }
}

let keysInstalled = false
let currentSearch = null

function drawCircle(nodes, edges) {
  const board = svg('svg', { viewBox: '0 0 640 420', class: 'chord' })
  const pos = new Map(circleLayout(nodes, 320, 210, 150).map((item) => [item.id, item]))
  for (const edge of edges) {
    const a = pos.get(edge.source)
    const b = pos.get(edge.target)
    if (!a || !b) continue
    const dim = nodes.find((node) => node.id === edge.source)?.dim && nodes.find((node) => node.id === edge.target)?.dim
    board.append(svg('path', { d: curve(a.x, a.y, b.x, b.y), class: dim ? 'edge dim' : 'edge' }))
  }
  for (const node of nodes) {
    const at = pos.get(node.id)
    const dot = svg('circle', { cx: at.x, cy: at.y, r: 8, class: 'node ' + (node.kind || 'noise') + (node.dim ? ' dim' : '') })
    const label = svg('text', { x: at.x + 12, y: at.y + 4, class: node.dim ? 'dim' : '' })
    label.textContent = node.name || ''
    dot.addEventListener('click', () => document.dispatchEvent(new CustomEvent('alwayson-open', { detail: node })))
    board.append(dot, label)
  }
  return board
}

function drawTreemap(nodes) {
  const board = svg('svg', { viewBox: '0 0 640 420', class: 'treemap' })
  for (const box of treemapLayout(nodes, 640, 420)) {
    const node = nodes.find((item) => item.id === box.id)
    const rect = svg('rect', { x: box.x + 2, y: box.y + 2, width: Math.max(box.w - 4, 1), height: Math.max(box.h - 4, 1), class: 'tile ' + ((node && node.kind) || 'noise') + (node && node.dim ? ' dim' : '') })
    const label = svg('text', { x: box.x + 8, y: box.y + 20, class: node && node.dim ? 'dim' : '' })
    label.textContent = node ? node.name : ''
    board.append(rect, label)
  }
  return board
}

export async function loadGraph(refresh) {
  const path = refresh ? '/api/graph?refresh=true' : '/api/graph'
  const response = await fetch(path, { headers: { Accept: 'application/json' } })
  if (!response.ok) throw new Error('graph unavailable')
  return response.json()
}
