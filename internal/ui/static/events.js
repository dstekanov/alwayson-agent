import { getJSON } from './api.js'
import { el } from './dom.js'

export async function renderEvents(root) {
  root.replaceChildren(el('p', null, 'Loading events…'))
  let body
  try {
    body = await getJSON('/api/events?limit=50')
  } catch (err) {
    root.replaceChildren(el('p', { class: 'note' }, err.message || 'events unavailable'))
    return
  }
  const events = body.events || []
  if (events.length === 0) {
    root.replaceChildren(el('p', { class: 'note' }, body.note || 'No events in this process.'))
    return
  }
  const list = el('ul', { class: 'rows' })
  for (const event of events) {
    const item = el('li')
    item.append(el('strong', null, event.reason || 'event'))
    item.append(document.createTextNode(' ' + (event.service || event.involved_name || '') + ' '))
    item.append(el('span', { class: 'muted' }, event.uid || ''))
    list.append(item)
  }
  root.replaceChildren(el('h2', null, 'Events'), list)
}
