import { api } from './api.js'
import { el, svg } from './dom.js'

export function normalize(value) {
  return String(value || '').toLowerCase().replace(/[^a-z0-9]+/g, '')
}

export function matchScore(node, query) {
  const raw = String(query || '').trim().toLowerCase()
  if (!raw) return 1
  const folded = normalize(raw)
  const fields = [node.id, node.name, node.qn, node.namespace, node.team, node.domain].filter(Boolean).map((s) => String(s))
  let best = 0
  for (const field of fields) {
    const lower = field.toLowerCase()
    const compact = normalize(field)
    if (lower === raw || compact === folded) best = Math.max(best, 3)
    else if (lower.includes(raw) || compact.includes(folded)) best = Math.max(best, 2)
    else if (fuzzyHas(lower, raw) || fuzzyHas(compact, folded)) best = Math.max(best, 1)
  }
  return best
}

function fuzzyHas(hay, needle) {
  let j = 0
  for (let i = 0; i < hay.length && j < needle.length; i++) {
    if (hay[i] === needle[j]) j += 1
  }
  return j === needle.length
}

export function matches(node, query) {
  return matchScore(node, query) > 0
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

function layoutTree(nodes, width, height) {
  const groups = new Map()
  for (const node of nodes) {
    const key = node.namespace || node.domain || 'catalog'
    if (!groups.has(key)) groups.set(key, [])
    groups.get(key).push(node)
  }
  const items = [...groups.entries()].map(([name, kids]) => ({
    name,
    size: kids.reduce((sum, node) => sum + Math.max(node.event_count || 0, 1), 0),
    children: kids.map((node) => ({ ...node, size: Math.max(node.event_count || 0, 1) })),
  })).sort((a, b) => b.size - a.size || a.name.localeCompare(b.name))
  const pad = Math.min(16, width / 20, height / 20)
  return sliceDice(items, pad, pad, Math.max(width - pad * 2, 1), Math.max(height - pad * 2, 1), false)
}

function sliceDice(items, x, y, w, h, vertical) {
  const groups = []
  const leaves = []
  const total = items.reduce((sum, item) => sum + item.size, 0) || 1
  let offset = 0
  for (const item of items) {
    const frac = item.size / total
    let bx = x
    let by = y
    let bw = w
    let bh = h
    if (vertical) {
      bh = frac * h
      by = y + offset
      offset += bh
    } else {
      bw = frac * w
      bx = x + offset
      offset += bw
    }
    if (item.children) {
      groups.push({ name: item.name, x: bx, y: by, w: bw, h: bh })
      const head = Math.min(20, Math.max(0, bh))
      const inner = sliceDice(item.children, bx, by + head, bw, Math.max(0, bh - head), !vertical)
      for (const leaf of inner.leaves) leaves.push({ ...leaf, group: item.name })
    } else {
      leaves.push({ id: item.id, x: bx, y: by, w: bw, h: bh, group: item.group || '' })
    }
  }
  return { groups, leaves }
}

export function treemapLayout(nodes, width, height) {
  return layoutTree(nodes, width, height).leaves
}

export function treemapGroups(nodes, width, height) {
  return layoutTree(nodes, width, height).groups
}

function kindOf(node) {
  if (node.kind === 'critical' || node.severity === 'critical') return 'issue'
  if (node.kind === 'signal' || node.severity === 'warning' || node.severity === 'info') return 'signal'
  return 'noise'
}

function radiusOf(node) {
  const k = kindOf(node)
  const base = k === 'issue' ? 10 : k === 'signal' ? 8 : 5
  const tier = node.tier
  return base + ((tier === 0 || tier === 1) ? 2 : 0)
}

function tipText(node) {
  const bits = [node.name || node.id]
  if (node.tier != null) bits.push('tier ' + node.tier)
  if (node.blast_radius != null) bits.push('blast ' + node.blast_radius)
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
  const stage = el('div', { class: 'graph-stage' }, board, empty)
  const tipBg = svg('rect', { class: 'graph-svg-tip-bg', x: '0', y: '-14', height: '20', rx: '4' })
  const tipLabel = svg('text', { class: 'graph-svg-tip', x: '6', y: '0' })
  const tipGroup = svg('g', { class: 'graph-svg-tip-g', visibility: 'hidden', 'pointer-events': 'none' }, tipBg, tipLabel)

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
    const ranked = visibleNodes().filter((node) => !node.dim).sort((a, b) => matchScore(b, query) - matchScore(a, query) || String(a.name || a.id).localeCompare(String(b.name || b.id)))
    const first = ranked[0]
    if (!first) return
    selected = first.id
    draw()
    onService?.(first.name || first.id)
  }

  function hideTip() {
    hover = ''
    tipGroup.setAttribute('visibility', 'hidden')
    board.querySelectorAll('path.edge').forEach((path) => path.classList.remove('hot'))
    board.querySelectorAll('g.node, g.tm-leaf').forEach((g) => g.classList.remove('hot'))
  }

  function showTip(node, at) {
    hover = node.id
    tipLabel.textContent = tipText(node)
    const width = Math.min(460, Math.max(48, 12 + tipLabel.textContent.length * 6.2))
    tipBg.setAttribute('width', String(width))
    let x = (at && at.x != null) ? at.x + 14 : 20
    let y = (at && at.y != null) ? at.y - 16 : 24
    if (x + width > 980) x = 980 - width
    if (x < 12) x = 12
    if (y < 18) y = 18
    tipGroup.setAttribute('transform', 'translate(' + x + ',' + y + ')')
    tipGroup.setAttribute('visibility', 'visible')
    const mark = '\x00' + node.id + '\x00'
    board.querySelectorAll('path.edge').forEach((path) => {
      path.classList.toggle('hot', (path.getAttribute('data-ends') || '').includes(mark))
    })
    board.querySelectorAll('g.node, g.tm-leaf').forEach((g) => {
      g.classList.toggle('hot', g.getAttribute('data-id') === node.id)
    })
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
      board.append(svg('path', {
        d: curve(a.x, a.y, b.x, b.y),
        class: 'edge' + (dim ? ' dim' : ''),
        'data-ends': '\x00' + edge.source + '\x00' + edge.target + '\x00',
      }))
    }
    for (const node of nodes) {
      const at = pos.get(node.id)
      const k = node.kind || 'noise'
      const r = radiusOf(node)
      const g = svg('g', {
        class: 'node ' + k + (node.dim ? ' dim' : '') + (node.id === selected ? ' selected' : ''),
        transform: 'translate(' + at.x + ',' + at.y + ')',
        'data-id': node.id,
      })
      const fill = k === 'issue' ? '#ef4444' : k === 'signal' ? '#f59e0b' : '#6b7280'
      const dot = svg('circle', { r: String(r), class: 'node ' + k, fill })
      const label = svg('text', { class: 'node-label', x: String(r + 6), y: '4' })
      label.textContent = node.name || ''
      g.append(dot, label)
      g.addEventListener('pointerenter', () => showTip(node, at))
      g.addEventListener('pointerleave', hideTip)
      g.addEventListener('click', () => {
        selected = node.id
        draw()
        onService?.(node.name || node.id)
      })
      board.append(g)
    }
    board.append(tipGroup)
    if (hover) {
      const still = nodes.find((node) => node.id === hover)
      if (still) showTip(still, pos.get(still.id))
      else hideTip()
    }
  }

  function drawTreemap(nodes) {
    const laid = layoutTree(nodes, 1000, 1000)
    for (const group of laid.groups) {
      board.append(svg('rect', { class: 'tm-group', x: group.x, y: group.y, width: Math.max(group.w, 1), height: Math.max(group.h, 1), rx: 10 }))
      if (group.h > 22 && group.w > 40) {
        const label = svg('text', { class: 'tm-group-label', x: group.x + 8, y: group.y + 16 })
        label.textContent = group.name
        board.append(label)
      }
    }
    for (const box of laid.leaves) {
      const node = nodes.find((item) => item.id === box.id)
      const k = (node && node.kind) || 'noise'
      const g = svg('g', { class: 'tm-leaf ' + k + (node && node.dim ? ' dim' : '') + (node && node.id === selected ? ' selected' : ''), 'data-id': node ? node.id : '' })
      const fill = k === 'issue' ? '#ef4444' : k === 'signal' ? '#f59e0b' : '#6b7280'
      const rect = svg('rect', {
        x: box.x + 2, y: box.y + 2, width: Math.max(box.w - 4, 1), height: Math.max(box.h - 4, 1), rx: 6,
        class: 'tile ' + k, fill,
      })
      g.append(rect)
      if (node && box.w > 36 && box.h > 18) {
        const label = svg('text', { class: 'tm-label', x: box.x + 8, y: box.y + 20 })
        label.textContent = node.name || ''
        g.append(label)
      }
      g.addEventListener('pointerenter', () => {
        if (!node) return
        showTip(node, { x: box.x + box.w / 2, y: box.y + 12 })
      })
      g.addEventListener('pointerleave', hideTip)
      g.addEventListener('click', () => {
        if (!node) return
        selected = node.id
        draw()
        onService?.(node.name || node.id)
      })
      board.append(g)
    }
    board.append(tipGroup)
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
