export async function getJSON(path) {
  const response = await fetch(path, { headers: { Accept: 'application/json' } })
  const body = await response.json()
  if (!response.ok) throw new Error(body.error || 'request failed')
  return body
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
