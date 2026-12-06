import { postChat } from './api.js'
import { arrowIcon, el, micIcon } from './dom.js'
import { mount } from './markdown.js'
import { listening, onVoice, startVoice, stopVoice, voiceSupported } from './voice.js'

export function renderChat(root, config) {
  const log = el('div', { class: 'log', 'aria-live': 'polite' })
  const status = el('p', { class: 'hint', id: 'chat-status' })
  const input = el('textarea', { rows: '3', 'aria-label': 'Message' })
  const send = el('button', { type: 'submit', class: 'send', 'aria-label': 'Send', title: 'Send', disabled: 'disabled' })
  send.append(arrowIcon())
  const mic = el('button', { type: 'button', class: 'mic', 'aria-label': 'Start microphone', title: 'Start microphone' })
  mic.append(micIcon())
  const form = el('form', { class: 'composer' })
  form.append(input, send, mic)
  const card = el('section', { class: 'card chat-card' })
  card.append(el('h2', null, 'Chat'), status, log, form)
  root.replaceChildren(card)
  if (!config.chat) status.textContent = 'Chat is disabled.'
  const history = []
  let controller
  input.addEventListener('input', () => {
    if (input.value.trim()) send.removeAttribute('disabled')
    else send.setAttribute('disabled', 'disabled')
  })
  form.addEventListener('submit', async (event) => {
    event.preventDefault()
    const text = input.value.trim()
    if (!text || !config.chat) return
    history.push({ role: 'user', text })
    log.append(bubble('user', text))
    input.value = ''
    send.setAttribute('disabled', 'disabled')
    status.textContent = 'Waiting…'
    if (controller) controller.abort()
    controller = new AbortController()
    const model = el('div', { class: 'bubble model' })
    log.append(model)
    let answer = ''
    try {
      await postChat(history, (ev) => {
        if (ev.type === 'tool') {
          const line = el('p', { class: 'tool' }, 'tool ' + (ev.tool || ''))
          log.append(line)
          status.textContent = 'tool ' + (ev.tool || '')
        } else if (ev.type === 'text') {
          answer += ev.text
          mount(model, answer)
        } else if (ev.type === 'error') {
          status.textContent = ev.text || 'chat failed'
        } else if (ev.type === 'done') {
          status.textContent = ''
          if (answer) history.push({ role: 'model', text: answer })
        }
      }, controller.signal)
    } catch (err) {
      if (err.name !== 'AbortError') status.textContent = err.message || 'chat failed'
    }
  })
  mic.addEventListener('click', async () => {
    if (!voiceSupported()) {
      status.textContent = 'Microphone needs localhost or HTTPS. This page is not a secure context.'
      return
    }
    if (listening()) {
      stopVoice()
      return
    }
    status.textContent = 'Starting microphone…'
    try {
      await startVoice()
    } catch (err) {
      status.textContent = err.message || 'microphone failed'
    }
  })
  onVoice((event) => {
    if (event.type === 'listening') {
      mic.classList.add('listening')
      mic.setAttribute('aria-label', 'Stop microphone')
      status.textContent = 'Listening… tap to stop'
    }
    if (event.type === 'stopped' || event.type === 'closed') {
      mic.classList.remove('listening')
      mic.setAttribute('aria-label', 'Start microphone')
      if (status.textContent.startsWith('Listening')) status.textContent = ''
    }
    if (event.type === 'transcript' && event.role === 'model' && event.text) {
      const node = el('div', { class: 'bubble model' })
      mount(node, event.text)
      log.append(node)
    }
    if (event.type === 'text' && event.text) {
      const node = el('div', { class: 'bubble model' })
      mount(node, event.text)
      log.append(node)
    }
    if (event.type === 'tool') status.textContent = 'tool ' + (event.name || '')
    if (event.type === 'error' && event.text) status.textContent = event.text
    if (event.type === 'ready') status.textContent = 'Listening… tap to stop'
  })
}

function bubble(role, text) {
  const node = el('div', { class: 'bubble ' + role })
  if (role === 'model') mount(node, text)
  else node.textContent = text
  return node
}
