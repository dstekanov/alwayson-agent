import { api, postChat } from './api.js'
import { arrowIcon, el, micIcon } from './dom.js'
import { mount } from './markdown.js'
import { listening, onVoice, startVoice, stopVoice, voiceSupported } from './voice.js'

export function mountChat(root, config, hooks = {}) {
  const history = []
  const log = el('div', { class: 'log', 'aria-live': 'polite' })
  const status = el('span', { class: 'chat-status muted' })
  const input = el('textarea', {
    placeholder: config.chat ? 'Ask about services, events, issues…' : 'Chat is off (start the agent with --gemini)',
    'aria-label': 'Message',
  })
  if (!config.chat) input.disabled = true
  const idleVoiceTip = config.voice ? 'Start voice (' + (config.voice_model || 'live') + ')' : 'Voice is off'
  const send = el('button', { type: 'submit', class: 'icon-btn send', title: 'Send message', 'aria-label': 'Send message' }, arrowIcon())
  send.disabled = true
  const mic = el('button', { type: 'button', class: 'icon-btn mic', title: idleVoiceTip, 'aria-label': config.voice ? 'Start voice' : 'Voice is off', 'aria-pressed': 'false' }, micIcon())
  if (!config.voice) mic.disabled = true
  const hint = el('div', { class: 'chat-voice-hint hidden', 'aria-live': 'polite' })
  const form = el('form', { class: 'chat-input' }, input, el('div', { class: 'chat-side' }, el('div', { class: 'chat-actions' }, send, mic), hint))
  root.append(el('div', { class: 'bar' }, el('span', {}, 'chat · ' + (config.chat_model || 'off')), status), log, form)

  const services = new Set()
  api.services({ limit: 100 }).then((data) => {
    for (const s of data.services || []) {
      if (s.name) services.add(s.name)
    }
  }).catch(() => { /* catalog is optional for chips */ })

  const mdHooks = () => ({ onIssue: hooks.onIssue, onService: hooks.onService })

  function syncSend() {
    const empty = !input.value.trim()
    send.disabled = !config.chat || empty
    send.setAttribute('title', !config.chat ? 'Chat is off' : (empty ? 'Type a message to send' : 'Send message'))
    send.setAttribute('aria-label', send.getAttribute('title'))
  }
  syncSend()
  input.addEventListener('input', syncSend)
  input.addEventListener('keydown', (event) => {
    if (event.key === 'Enter' && !event.shiftKey) {
      event.preventDefault()
      form.requestSubmit()
    }
  })

  let controller
  form.addEventListener('submit', async (event) => {
    event.preventDefault()
    const text = input.value.trim()
    if (!text || !config.chat) return
    history.push({ role: 'user', text })
    log.append(el('div', { class: 'msg user' }, text))
    input.value = ''
    syncSend()
    status.textContent = 'Waiting…'
    if (controller) controller.abort()
    controller = new AbortController()
    const pending = el('div', { class: 'msg note' }, 'thinking…')
    log.append(pending)
    const model = el('div', { class: 'msg model' })
    let answer = ''
    try {
      await postChat(history, (ev) => {
        if (ev.type === 'tool') {
          pending.textContent = 'calling ' + (ev.tool || '') + '…'
          status.textContent = 'tool ' + (ev.tool || '')
        } else if (ev.type === 'text') {
          answer += ev.text
          if (!model.isConnected) {
            pending.remove()
            log.append(model)
          }
          mount(model, answer, mdHooks())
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
    if (pending.isConnected) pending.remove()
    log.scrollTop = log.scrollHeight
    input.focus()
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
    if (event.type === 'listening' || event.type === 'ready') {
      mic.classList.add('on')
      mic.setAttribute('aria-pressed', 'true')
      mic.setAttribute('aria-label', 'Stop voice')
      mic.setAttribute('title', 'Stop voice — listening, tap to stop')
      hint.textContent = 'Listening… tap to stop'
      hint.classList.remove('hidden')
      status.textContent = 'Listening… tap to stop'
    }
    if (event.type === 'stopped' || event.type === 'closed') {
      mic.classList.remove('on')
      mic.setAttribute('aria-pressed', 'false')
      mic.setAttribute('aria-label', config.voice ? 'Start voice' : 'Voice is off')
      mic.setAttribute('title', idleVoiceTip)
      hint.textContent = ''
      hint.classList.add('hidden')
      if (status.textContent.startsWith('Listening')) status.textContent = ''
    }
    if (event.type === 'transcript' && event.role === 'model' && event.text) {
      const node = el('div', { class: 'msg model' })
      mount(node, event.text, mdHooks())
      log.append(node)
      log.scrollTop = log.scrollHeight
    }
    if (event.type === 'text' && event.text) {
      const node = el('div', { class: 'msg model' })
      mount(node, event.text, mdHooks())
      log.append(node)
      log.scrollTop = log.scrollHeight
    }
    if (event.type === 'tool') status.textContent = 'tool ' + (event.name || '')
    if (event.type === 'error' && event.text) status.textContent = event.text
  })
}

export function renderChat(root, config) {
  return mountChat(root, config)
}
