let socket
let context
let stream
let worklet
let playTime = 0
const listeners = new Set()

export function onVoice(fn) {
  listeners.add(fn)
  return () => listeners.delete(fn)
}

function emit(event) {
  for (const fn of listeners) fn(event)
}

export function voiceSupported() {
  const host = location.hostname
  const local = host === 'localhost' || host === '127.0.0.1' || host === '::1' || host === '[::1]'
  return window.isSecureContext || local
}

export function listening() {
  return Boolean(socket && socket.readyState === WebSocket.OPEN && stream)
}

export async function startVoice() {
  if (!voiceSupported()) {
    emit({ type: 'error', text: 'Microphone needs localhost or HTTPS. This page is not a secure context.' })
    return
  }
  if (listening()) return
  const protocol = location.protocol === 'https:' ? 'wss:' : 'ws:'
  socket = new WebSocket(protocol + '//' + location.host + '/api/voice')
  socket.binaryType = 'arraybuffer'
  socket.addEventListener('message', (event) => {
    if (typeof event.data === 'string') {
      emit(JSON.parse(event.data))
      return
    }
    playPCM(event.data)
  })
  socket.addEventListener('close', () => {
    stopMic()
    emit({ type: 'closed' })
  })
  await new Promise((resolve, reject) => {
    socket.addEventListener('open', resolve, { once: true })
    socket.addEventListener('error', () => reject(new Error('voice socket failed')), { once: true })
  })
  stream = await navigator.mediaDevices.getUserMedia({ audio: { channelCount: 1, echoCancellation: true }, video: false })
  context = new AudioContext({ sampleRate: 16000 })
  await context.audioWorklet.addModule('/pcm-worklet.js')
  const source = context.createMediaStreamSource(stream)
  worklet = new AudioWorkletNode(context, 'pcm-worklet')
  worklet.port.onmessage = (event) => {
    if (socket && socket.readyState === WebSocket.OPEN) socket.send(event.data)
  }
  source.connect(worklet)
  emit({ type: 'listening' })
}

export function stopVoice() {
  if (socket && socket.readyState === WebSocket.OPEN) {
    socket.send(JSON.stringify({ type: 'stop' }))
    socket.close()
  }
  socket = null
  stopMic()
  emit({ type: 'stopped' })
}

function stopMic() {
  if (stream) stream.getTracks().forEach((track) => track.stop())
  stream = null
  if (context) context.close()
  context = null
  worklet = null
}

function playPCM(buffer) {
  if (!context) return
  const pcm = new Int16Array(buffer)
  const audio = context.createBuffer(1, pcm.length, 24000)
  const channel = audio.getChannelData(0)
  for (let i = 0; i < pcm.length; i += 1) channel[i] = pcm[i] / 32768
  const source = context.createBufferSource()
  source.buffer = audio
  source.connect(context.destination)
  const start = Math.max(context.currentTime, playTime)
  source.start(start)
  playTime = start + audio.duration
}
