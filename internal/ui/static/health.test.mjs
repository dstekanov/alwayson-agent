import assert from 'node:assert/strict'
import test from 'node:test'
import { describeBanner } from './health.js'

const now = Date.parse('2026-12-06T18:00:00Z')

test('issue fetch error is unknown, not zero', () => {
  const view = describeBanner({ status: 'reviewed', records: [{ summary: 'The workspace is healthy.', at: '2026-12-06T17:00:00Z' }] }, [], true, now)
  assert.equal(view.counts, 'open issues unknown')
  assert.equal(view.summary, '')
})

test('stale when a material change is newer than the summary', () => {
  const view = describeBanner(
    { status: 'reviewed', records: [{ summary: 'One warning was open.', at: '2026-12-06T17:00:00Z' }] },
    [{ status: 'open', severity: 'critical', changed: '2026-12-06T17:30:00Z' }],
    false,
    now,
  )
  assert.equal(view.counts, '1 critical open')
  assert.equal(view.stale, true)
  assert.match(view.age, /updated /)
})

test('an event append does not make the summary stale', () => {
  const view = describeBanner(
    { status: 'reviewed', records: [{ summary: 'One warning is open.', at: '2026-12-06T17:40:00Z' }] },
    [{ status: 'open', severity: 'warning', changed: '2026-12-06T17:00:00Z', last_seen: '2026-12-06T17:50:00Z' }],
    false,
    now,
  )
  assert.equal(view.stale, false)
  assert.equal(view.counts, '1 warning open')
})

test('no health claim without a summary', () => {
  const view = describeBanner({ status: 'unavailable', records: [] }, [], false, now)
  assert.equal(view.counts, '0 open')
  assert.equal(view.summary, '')
  assert.equal(view.age, 'no reflection summary')
})
