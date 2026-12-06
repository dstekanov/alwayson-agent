import { getJSON } from './api.js'
import { el } from './dom.js'

export function describeBanner(health, issues, issuesError, now) {
  const at = summaryTime(health)
  if (issuesError) {
    return {
      counts: 'open issues unknown',
      age: at ? 'updated ' + age(at, now) : 'no reflection summary',
      stale: false,
      status: health && health.status ? health.status : 'unknown',
      summary: '',
    }
  }
  const open = (issues || []).filter((item) => !item.status || item.status === 'open')
  const counts = countOpen(open)
  const changed = latestChange(open)
  const stale = Boolean(at && changed && Date.parse(changed) > Date.parse(at))
  let summary = ''
  const record = health && health.records && health.records[0]
  if (record && record.summary && health.status && health.status !== 'unavailable') summary = record.summary
  return {
    counts: counts,
    age: at ? 'updated ' + age(at, now) : 'no reflection summary',
    stale: stale,
    status: health && health.status ? health.status : 'unknown',
    summary: summary,
  }
}

export async function renderBanner(node) {
  let health
  let issues
  let issuesError = false
  try {
    health = await getJSON('/api/health')
  } catch {
    health = null
  }
  try {
    const body = await getJSON('/api/issues?limit=100')
    issues = body.issues || []
  } catch {
    issuesError = true
  }
  const view = describeBanner(health, issues, issuesError, Date.now())
  const countClass = view.counts.indexOf('critical') >= 0 ? 'counts critical' : view.counts.indexOf('warning') >= 0 ? 'counts warning' : 'counts'
  const ageClass = view.stale ? 'stale-flag' : 'muted'
  node.replaceChildren()
  node.append(el('span', { class: countClass }, view.counts))
  node.append(el('span', { class: ageClass }, ' · ' + view.status + ' · ' + view.age + (view.stale ? ' · stale' : '')))
  if (view.summary) node.append(document.createTextNode(' — ' + view.summary))
}

export async function renderHealth(root) {
  return renderBanner(root)
}

function countOpen(issues) {
  const counts = { critical: 0, warning: 0, info: 0 }
  for (const item of issues) {
    const severity = String(item.severity || '')
    if (severity in counts) counts[severity] += 1
  }
  const parts = []
  if (counts.critical) parts.push(counts.critical + ' critical')
  if (counts.warning) parts.push(counts.warning + ' warning')
  if (counts.info) parts.push(counts.info + ' info')
  if (!parts.length) return '0 open'
  return parts.join(', ') + ' open'
}

function latestChange(issues) {
  let best = ''
  let bestMs = 0
  for (const item of issues) {
    const raw = item.changed || ''
    const ms = Date.parse(raw)
    if (!Number.isNaN(ms) && ms > bestMs) {
      best = raw
      bestMs = ms
    }
  }
  return best
}

function summaryTime(health) {
  const record = health && health.records && health.records[0]
  if (!record) return ''
  return record.at || ''
}

function age(raw, now) {
  const ms = Date.parse(raw)
  if (Number.isNaN(ms)) return raw
  const seconds = Math.max(0, Math.round((now - ms) / 1000))
  if (seconds < 60) return seconds + 's ago'
  return Math.round(seconds / 60) + 'm ago'
}
