import { getJSON } from './api.js'
import { el } from './dom.js'

export async function renderIssues(root) {
  root.replaceChildren(el('p', null, 'Loading issues…'))
  let body
  try {
    body = await getJSON('/api/issues?limit=50')
  } catch (err) {
    root.replaceChildren(el('p', { class: 'note' }, err.message || 'issues unavailable'))
    return
  }
  const issues = body.issues || []
  if (issues.length === 0) {
    root.replaceChildren(el('p', { class: 'note' }, body.note || 'No issues in this process.'))
    return
  }
  const list = el('ul', { class: 'rows' })
  for (const issue of issues) {
    const item = el('li')
    item.append(el('span', { class: 'chip issue' }, issue.issue_id || ''))
    item.append(document.createTextNode(' ' + (issue.service || '') + ' '))
    item.append(el('span', { class: 'sev ' + (issue.severity || '') }, issue.severity || 'unknown'))
    if (issue.starting_severity) item.append(document.createTextNode(' starting ' + issue.starting_severity))
    list.append(item)
  }
  root.replaceChildren(el('h2', null, 'Issues'), list)
}
