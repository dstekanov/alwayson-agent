import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { circleLayout, curve, filterGraph, keyAction, matchScore, readHash, treemapGroups, treemapLayout, writeHash } from './graph.js'

const nodes = [
  { id: 'web-0', name: 'web-0', namespace: 'alwayson-learn', team: 'learn', domain: 'edge', qn: 'catalog//catalog.catalog.json::web-0' },
  { id: 'payments', name: 'payments', namespace: 'alwayson-learn', team: 'learn', domain: 'billing', qn: 'catalog//catalog.catalog.json::payments' },
  { id: 'web', name: 'web', namespace: 'other', team: 'learn', domain: 'edge', qn: 'catalog//catalog.catalog.json::web' },
]
const edges = [{ source: 'web-0', target: 'payments' }]

test('filter is local and dims nonmatches', () => {
  globalThis.fetch = () => { throw new Error('filter must not use the network') }
  const all = filterGraph(nodes, edges, '', false)
  assert.equal(all.filter((node) => node.dim).length, 0)
  const hit = filterGraph(nodes, edges, 'billing', false)
  assert.equal(hit.find((node) => node.id === 'payments').dim, false)
  assert.equal(hit.find((node) => node.id === 'web-0').dim, true)
  const hop = filterGraph(nodes, edges, 'payments', true)
  assert.equal(hop.find((node) => node.id === 'web-0').dim, false)
  assert.equal(hop.find((node) => node.id === 'web').dim, true)
  const team = filterGraph(nodes, edges, 'alwaysonlearn', false)
  assert.equal(team.filter((node) => !node.dim).length, 2)
})

test('fuzzy in-order characters match without a network call', () => {
  globalThis.fetch = () => { throw new Error('filter must not use the network') }
  assert.equal(matchScore({ name: 'payments' }, 'payments'), 3)
  assert.equal(matchScore({ name: 'payments' }, 'pay'), 2)
  assert.equal(matchScore({ name: 'payments' }, 'paymnts'), 1)
  assert.equal(matchScore({ name: 'web-0' }, 'paymnts'), 0)
  const hit = filterGraph(nodes, edges, 'paymnts', false)
  assert.equal(hit.find((node) => node.id === 'payments').dim, false)
  assert.equal(hit.find((node) => node.id === 'web-0').dim, true)
  const py = filterGraph(nodes, edges, 'py', false)
  assert.equal(py.find((node) => node.id === 'payments').dim, false)
  assert.equal(py.find((node) => node.id === 'web-0').dim, true)
})

test('hash and keys', () => {
  assert.equal(writeHash('web-0', true), '#graph?q=web-0&hop=1')
  assert.deepEqual(readHash('#graph?q=web-0&hop=1'), { view: 'graph', q: 'web-0', hop: true })
  assert.equal(writeHash('', false), '#graph')
  assert.equal(keyAction('/', 'BODY'), 'focus')
  assert.equal(keyAction('/', 'INPUT'), '')
  assert.equal(keyAction('Enter', 'INPUT'), 'open')
  assert.equal(keyAction('Escape', 'INPUT'), 'clear')
})

test('circle edges are curved and treemap keeps zero-event nodes', () => {
  const laid = circleLayout(nodes, 320, 210, 150)
  assert.equal(laid.length, 3)
  const path = curve(laid[0].x, laid[0].y, laid[1].x, laid[1].y)
  assert.match(path, /^M /)
  assert.match(path, / Q /)
  const boxes = treemapLayout(nodes.map((node) => ({ ...node, event_count: 0 })), 640, 420)
  assert.equal(boxes.length, 3)
  assert.ok(boxes.every((box) => box.w > 0 && box.h > 0))
  const groups = treemapGroups(nodes.map((node) => ({ ...node, event_count: 0 })), 640, 420)
  assert.deepEqual(groups.map((group) => group.name).sort(), ['alwayson-learn', 'other'])
})

test('graph hover uses svg attributes instead of inline style', () => {
  const text = readFileSync(new URL('./graph.js', import.meta.url), 'utf8')
  assert.equal(text.includes('style.left'), false)
  assert.equal(text.includes('style.top'), false)
  assert.equal(text.includes('.graph-hover'), false)
  assert.ok(text.includes('graph-svg-tip'))
})
