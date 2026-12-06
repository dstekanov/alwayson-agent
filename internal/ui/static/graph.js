import { api } from './api.js'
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

function kindOf(node) {
  if (node.kind === 'critical' || node.severity === 'critical') return 'issue'
  if (node.kind === 'signal' || node.severity === 'warning' || node.severity === 'info') return 'signal'
  return 'noise'
}

function tipText(node) {
  const bits = [node.name || node.id]
  if (node.tier != null) bits.push('tier ' + node.tier)
  if (node.open_issues) bits.push(node.open_issues + ' open issue(s)')
  if (node.event_count) bits.push(node.event_count + ' event(s)')
  if (node.severity) bits.push(node.severity)
  if (node.team) bits.push(node.team)
  if (node.namespace) bits.push(node.namespace)
  return bits.join(' · ')
}

function refreshIcon() {
  return svg('svg', { viewBox: '0 0 24 24', fill: 'none', 'aria-hidden': 'true' },
    svg('path', {
      d: 'M4 4v6h6M20 20v-6h-6M5.2 16.5A7.5 7.5 0 0 0 19 14M18.8 7.5A7.5 7.5 0 0 0 5 10',
      stroke: 'currentColor', 'stroke-width': '1.8', 'stroke-linecap': 'round', 'stroke-linejoin': 'round',
    }))
}

export function mountGraph(root, opts = {}) {
  const onService = opts.onService
  const onHash = opts.onHash
  const title = el('h2', {}, 'Service graph')
  const search = el('input', {
    type: 'search',
    class: 'graph-search',
    id: 'graph-search',
    placeholder: 'Search services…',
    'aria-label': 'Filter services',
    autocomplete: 'off',
    spellcheck: 'false',
  })
  const hopBtn = el('button', { type: 'button', class: 'graph-hop', title: 'Also highlight services one hop from a match', 'aria-pressed': 'false' }, '1-hop')
  const refreshBtn = el('button', { type: 'button', class: 'icon-btn', title: 'Refresh catalog', 'aria-label': 'Refresh catalog' }, refreshIcon())
  const graphBtn = el('button', { type: 'button', class: 'active' }, 'Graph')
  const treeBtn = el('button', { type: 'button' }, 'Treemap')
  const seg = el('div', { class: 'seg', role: 'tablist', 'aria-label': 'Graph view' }, graphBtn, treeBtn)
  const toolbar = el('div', { class: 'graph-toolbar' }, title, el('div', { class: 'graph-actions' }, search, hopBtn, refreshBtn, seg))
  const board = svg('svg', { viewBox: '0 0 1000 1000', preserveAspectRatio: 'xMidYMid meet', role: 'img', 'aria-label': 'Service graph' })
  const empty = el('p', { class: 'graph-empty hidden' })
  const hoverLine = el('div', { class: 'graph-hover hidden' })
  const stage = el('div', { class: 'graph-stage' }, board, empty, hoverLine)

  const kindsOn = { issue: true, signal: true, noise: true }
  const legendBtns = {}
  const legend = el('div', { class: 'graph-legend' })
  for (const k of ['issue', 'signal', 'noise']) {
    const btn = el('button', { type: 'button', class: 'legend-item', 'aria-pressed': 'true', title: 'Show or hide ' + k + ' services' }, el('i', { class: k }), k)
    btn.addEventListener('click', () => {
      kindsOn[k] = !kindsOn[k]
      syncLegend()
      applyFilter()
    })
    legendBtns[k] = btn
    legend.append(btn)
  }
  const card = el('div', { class: 'graph-card' }, toolbar, stage, legend)
  root.replaceChildren(card)

  let mode = 'graph'
  let data = { nodes: [], edges: [] }
  let query = ''
  let hop = false
  let selected = ''
  let hover = ''

  graphBtn.addEventListener('click', () => setMode('graph'))
  treeBtn.addEventListener('click', () => setMode('treemap'))
  hopBtn.addEventListener('click', () => {
    hop = !hop
    syncHop()
    applyFilter()
  })
  refreshBtn.addEventListener('click', () => load(true))
  search.addEventListener('input', () => {
    query = search.value
    applyFilter()
  })
  search.addEventListener('keydown', (event) => {
    if (keyAction(event.key, 'INPUT') === 'open') {
      event.preventDefault()
      openFirst()
    }
    if (keyAction(event.key, 'INPUT') === 'clear') {
      event.preventDefault()
      query = ''
      search.value = ''
      applyFilter()
    }
  })

  function setMode(next) {
    mode = next
    graphBtn.classList.toggle('active', mode === 'graph')
    treeBtn.classList.toggle('active', mode === 'treemap')
    draw()
  }

  function syncHop() {
    hopBtn.classList.toggle('on', hop)
    hopBtn.setAttribute('aria-pressed', hop ? 'true' : 'false')
  }

  function syncLegend() {
    for (const k of ['issue', 'signal', 'noise']) {
      legendBtns[k].classList.toggle('off', !kindsOn[k])
      legendBtns[k].setAttribute('aria-pressed', kindsOn[k] ? 'true' : 'false')
    }
  }

  function visibleNodes() {
    const filtered = filterGraph(data.nodes || [], data.edges || [], query, hop)
    return filtered.map((node) => {
      const k = kindOf(node)
      return { ...node, kind: k, dim: node.dim || !kindsOn[k] }
    })
  }

  function hashQuery() {
    const params = new URLSearchParams()
    if (query) params.set('q', query)
    if (hop) params.set('hop', '1')
    const kinds = ['issue', 'signal', 'noise'].filter((k) => kindsOn[k])
    if (kinds.length < 3) params.set('k', kinds.join(','))
    return params.toString()
  }

  function applyFilter(opts = {}) {
    draw()
    if (!opts.silent) onHash?.(hashQuery())
  }

  function applyHash(qs) {
    const params = new URLSearchParams(qs || '')
    query = params.get('q') || ''
    hop = params.get('hop') === '1'
    const k = params.get('k')
    if (k) {
      const set = new Set(k.split(',').map((s) => s.trim()).filter(Boolean))
      kindsOn.issue = set.has('issue')
      kindsOn.signal = set.has('signal')
      kindsOn.noise = set.has('noise')
    } else {
      kindsOn.issue = kindsOn.signal = kindsOn.noise = true
    }
    search.value = query
    syncHop()
    syncLegend()
    applyFilter({ silent: true })
  }

  function openFirst() {
    const first = visibleNodes().find((node) => !node.dim)
    if (!first) return
    selected = first.id
    draw()
    onService?.(first.name || first.id)
  }

  function draw() {
    const nodes = visibleNodes()
    const shown = nodes.filter((node) => !node.dim).length
    if (!query && kindsOn.issue && kindsOn.signal && kindsOn.noise) {
      title.textContent = nodes.length ? 'Service graph (' + nodes.length + ')' : 'Service graph'
    } else {
      title.textContent = 'Service graph (' + shown + '/' + nodes.length + ')'
    }
    board.replaceChildren()
    if (!nodes.length) return
    if (mode === 'treemap') drawTreemap(nodes)
    else drawCircle(nodes, data.edges || [])
  }

  function drawCircle(nodes, edges) {
    const pos = new Map(circleLayout(nodes, 500, 500, 400).map((item) => [item.id, item]))
    const byId = new Map(nodes.map((node) => [node.id, node]))
    for (const edge of edges) {
      const a = pos.get(edge.source)
      const b = pos.get(edge.target)
      if (!a || !b) continue
      const src = byId.get(edge.source)
      const dst = byId.get(edge.target)
      const dim = Boolean(src && src.dim && dst && dst.dim)
      const hot = hover && (edge.source === hover || edge.target === hover) && !dim
      board.append(svg('path', { d: curve(a.x, a.y, b.x, b.y), class: 'edge' + (hot ? ' hot' : '') + (dim ? ' dim' : '') }))
    }
    for (const node of nodes) {
      const at = pos.get(node.id)
      const k = node.kind || 'noise'
      const g = svg('g', {
        class: 'node ' + k + (node.dim ? ' dim' : '') + (node.id === selected ? ' selected' : '') + (node.id === hover ? ' hot' : ''),
        transform: 'translate(' + at.x + ',' + at.y + ')',
      })
      const dot = svg('circle', { r: k === 'issue' ? '10' : k === 'signal' ? '8' : '5', class: 'node ' + k, fill: k === 'issue' ? '#ef4444' : k === 'signal' ? '#f59e0b' : '#6b7280' })
      const label = svg('text', { class: 'node-label', x: '12', y: '4' })
      label.textContent = node.name || ''
      g.append(dot, label)
      g.addEventListener('pointerenter', () => {
        hover = node.id
        hoverLine.textContent = tipText(node)
        hoverLine.classList.remove('hidden')
      })
      g.addEventListener('pointerleave', () => {
        hover = ''
        hoverLine.classList.add('hidden')
      })
      g.addEventListener('click', () => {
        selected = node.id
        draw()
        onService?.(node.name || node.id)
      })
      board.append(g)
    }
  }

  function drawTreemap(nodes) {
    for (const box of treemapLayout(nodes, 1000, 1000)) {
      const node = nodes.find((item) => item.id === box.id)
      const k = (node && node.kind) || 'noise'
      const g = svg('g', { class: 'tm-leaf ' + k + (node && node.dim ? ' dim' : '') + (node && node.id === selected ? ' selected' : '') })
      const rect = svg('rect', {
        x: box.x + 2, y: box.y + 2, width: Math.max(box.w - 4, 1), height: Math.max(box.h - 4, 1), rx: 6,
        class: 'tile ' + k, fill: k === 'issue' ? '#ef4444' : k === 'signal' ? '#f59e0b' : '#6b7280',
      })
      const label = svg('text', { class: 'tm-label', x: box.x + 8, y: box.y + 20 })
      label.textContent = node ? node.name : ''
      g.append(rect, label)
      g.addEventListener('pointerenter', () => {
        if (!node) return
        hover = node.id
        hoverLine.textContent = tipText(node)
        hoverLine.classList.remove('hidden')
      })
      g.addEventListener('pointerleave', () => {
        hover = ''
        hoverLine.classList.add('hidden')
      })
      g.addEventListener('click', () => {
        if (!node) return
        selected = node.id
        draw()
        onService?.(node.name || node.id)
      })
      board.append(g)
    }
  }

  async function load(force) {
    refreshBtn.disabled = true
    try {
      data = await api.graph(force ? { refresh: true } : {})
    } catch (err) {
      data = { nodes: [], edges: [], note: err.message || 'graph unavailable' }
      empty.textContent = data.note
      empty.classList.remove('hidden')
      title.textContent = 'Service graph'
      board.replaceChildren()
      refreshBtn.disabled = false
      return
    }
    refreshBtn.disabled = false
    if (!data.nodes || data.nodes.length === 0) {
      empty.textContent = data.note || 'The service catalog is empty.'
      empty.classList.remove('hidden')
      title.textContent = 'Service graph'
      board.replaceChildren()
      return
    }
    empty.classList.add('hidden')
    applyFilter({ silent: true })
  }

  if (!keysInstalled) {
    keysInstalled = true
    document.addEventListener('keydown', (event) => {
      if (!root.classList.contains('active')) return
      if (keyAction(event.key, event.target && event.target.tagName) === 'focus') {
        event.preventDefault()
        search.focus()
      }
    })
  }

  load()
  setInterval(() => { if (root.classList.contains('active')) load() }, 30000)
  return { load, applyHash, hashQuery }
}

let keysInstalled = false

export async function loadGraph(refresh) {
  return api.graph(refresh ? { refresh: true } : {})
}
