import assert from 'node:assert/strict'
import { readFileSync, readdirSync } from 'node:fs'
import test from 'node:test'
import { collectTags, markdownTree, safeHTTP } from './markdown.js'

const tags = (src) => collectTags(markdownTree(src))

test('renders headings lists tables code and links', () => {
  const flat = tags('# Title\n\n- one\n- two\n\n| a | b |\n| --- | --- |\n| 1 | 2 |\n\n```\nline\n```\n\nSee [docs](https://example.com/a) and `payments`.')
  assert.ok(flat.includes('h1'))
  assert.ok(flat.includes('ul'))
  assert.ok(flat.includes('table'))
  assert.ok(flat.includes('pre'))
  assert.ok(flat.includes('text:Copy'))
  assert.ok(flat.includes('href:https://example.com/a'))
  assert.ok(flat.includes('text:payments'))
})

test('blockquote, hr and fenced code bar', () => {
  const flat = tags('> keep the starting severity\n\n---\n\n```go\nfmt.Println(1)\n```')
  assert.ok(flat.includes('blockquote'))
  assert.ok(flat.includes('hr'))
  assert.ok(flat.includes('pre'))
  assert.ok(flat.includes('text:go'))
  assert.ok(flat.includes('text:Copy'))
  assert.ok(flat.includes('text:keep the starting severity'))
})

test('issue and service chips stay buttons', () => {
  const flat = tags('Issue iss-12 is on `web-0`.')
  assert.ok(flat.includes('text:iss-12'))
  assert.ok(flat.includes('text:web-0'))
  assert.equal(flat.filter((item) => item === 'button').length, 2)
})

test('malicious markup and unsafe urls stay text', () => {
  const samples = [
    '<script>alert(1)</script>',
    '<img src=x onerror="alert(1)">',
    '<a href="javascript:alert(1)">x</a>',
    '[click](javascript:alert(1))',
    '[x](data:text/html,hi)',
    '[x](https://user:pass@example.com/a)',
    'javascript:alert(1)',
  ]
  for (const sample of samples) {
    const flat = tags(sample)
    assert.equal(flat.includes('script'), false, sample)
    assert.equal(flat.includes('img'), false, sample)
    assert.equal(flat.some((item) => item.startsWith('href:javascript')), false, sample)
    assert.equal(flat.some((item) => item.startsWith('href:data')), false, sample)
    assert.equal(flat.some((item) => item.startsWith('href:') && item.includes('user:pass')), false, sample)
  }
  assert.equal(safeHTTP('javascript:alert(1)'), null)
  assert.equal(safeHTTP('data:text/html,hi'), null)
  assert.equal(safeHTTP('https://user:pass@example.com/a'), null)
  assert.equal(safeHTTP('https://example.com/ok'), 'https://example.com/ok')
  assert.equal(safeHTTP('http://127.0.0.1/local'), 'http://127.0.0.1/local')
})

test('static scripts do not assign innerHTML', () => {
  const banned = ['innerHTML', 'outerHTML', 'insertAdjacentHTML', 'document.write', 'eval(']
  for (const name of readdirSync(new URL('.', import.meta.url))) {
    if (!name.endsWith('.js')) continue
    const text = readFileSync(new URL(name, import.meta.url), 'utf8')
    for (const word of banned) assert.equal(text.includes(word), false, name + ' contains ' + word)
  }
})
