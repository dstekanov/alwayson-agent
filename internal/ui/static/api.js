async function getJSON(path, params = {}) {
  const q = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === null || value === '') continue
    if (Array.isArray(value)) value.forEach((item) => q.append(key, item))
    else q.set(key, String(value))
  }
  const url = q.toString() ? path + '?' + q : path
  const response = await fetch(url, { headers: { Accept: 'application/json' } })
  const body = await response.json().catch(() => ({}))
  if (!response.ok) throw new Error(body.error || 'request failed')
  return body
}

export { getJSON }

export const api = {
  config: () => getJSON('/api/config'),
  issues: (p) => getJSON('/api/issues', p),
  events: (p) => getJSON('/api/events', p),
  services: (p) => getJSON('/api/services', p),
  health: (p) => getJSON('/api/health', p),
  graph: (p) => getJSON('/api/graph', p),
  usage: (p) => getJSON('/api/usage', p),
}

export async function postChat(messages, onEvent, signal) {
  const response = await fetch('/api/chat', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Accept: 'text/event-stream' },
    body: JSON.stringify({ messages }),
    signal,
  })
  if (!response.ok || !response.body) {
    let message = 'chat failed'
    try {
      const body = await response.json()
      if (body.error) message = body.error
    } catch {
      /* the body was not JSON */
    }
    throw new Error(message)
  }
  const reader = response.body.getReader()
  const decoder = new TextDecoder()
  let buffer = ''
  while (true) {
    const chunk = await reader.read()
    if (chunk.done) break
    buffer += decoder.decode(chunk.value, { stream: true })
    const parts = buffer.split('\n\n')
    buffer = parts.pop() || ''
    for (const part of parts) {
      const data = part.split('\n').filter((line) => line.startsWith('data: ')).map((line) => line.slice(6)).join('\n')
      if (!data) continue
      onEvent(JSON.parse(data))
    }
  }
}
