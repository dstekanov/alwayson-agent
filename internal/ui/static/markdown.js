const issueID = /^(?:[0-9a-fA-F]{8,}\/)?iss-[A-Za-z0-9-]+$/
const serviceID = /^[A-Za-z][A-Za-z0-9_.-]{0,63}$/

export function safeHTTP(value) {
  try {
    const url = new URL(value)
    if (url.protocol !== 'http:' && url.protocol !== 'https:') return null
    if (url.username || url.password) return null
    return url.href
  } catch {
    return null
  }
}

export function markdownTree(src) {
  const lines = String(src ?? '').replace(/\r\n/g, '\n').split('\n')
  const blocks = []
  let i = 0
  while (i < lines.length) {
    const line = lines[i]
    if (line.startsWith('```')) {
      const lang = line.slice(3).trim()
      const buf = []
      i += 1
      while (i < lines.length && !lines[i].startsWith('```')) {
        buf.push(lines[i])
        i += 1
      }
      if (i < lines.length) i += 1
      const code = buf.join('\n')
      blocks.push({
        tag: 'div',
        attrs: { class: 'md-code' },
        children: [
          {
            tag: 'div',
            attrs: { class: 'md-code-bar' },
            children: [
              { tag: 'span', attrs: { class: 'md-code-lang' }, text: lang || 'code' },
              { tag: 'button', attrs: { type: 'button', class: 'copy' }, text: 'Copy', code },
            ],
          },
          { tag: 'pre', children: [{ tag: 'code', children: [{ tag: '#text', text: code }] }] },
        ],
      })
      continue
    }
    const heading = /^(#{1,3}) (.*)$/.exec(line)
    if (heading) {
      blocks.push({ tag: 'h' + heading[1].length, children: inline(heading[2]) })
      i += 1
      continue
    }
    if (/^\s*([-*_])\s*\1\s*\1[\s-*_]*$/.test(line)) {
      blocks.push({ tag: 'hr' })
      i += 1
      continue
    }
    if (/^>\s?/.test(line)) {
      const quoted = []
      while (i < lines.length && (/^>\s?/.test(lines[i]) || (lines[i].trim() === '' && i + 1 < lines.length && /^>\s?/.test(lines[i + 1])))) {
        quoted.push(lines[i].replace(/^>\s?/, ''))
        i += 1
      }
      blocks.push({ tag: 'blockquote', children: markdownTree(quoted.join('\n')) })
      continue
    }
    if (isTable(lines, i)) {
      const header = splitRow(lines[i])
      i += 2
      const rows = []
      while (i < lines.length && lines[i].includes('|')) {
        rows.push(splitRow(lines[i]))
        i += 1
      }
      blocks.push(table(header, rows))
      continue
    }
    const ordered = /^\d+\. /.test(line)
    if (ordered || /^[-*] /.test(line)) {
      const items = []
      const pattern = ordered ? /^\d+\. / : /^[-*] /
      while (i < lines.length && pattern.test(lines[i])) {
        items.push({ tag: 'li', children: inline(lines[i].replace(pattern, '')) })
        i += 1
      }
      blocks.push({ tag: ordered ? 'ol' : 'ul', children: items })
      continue
    }
    if (line.trim() === '') {
      i += 1
      continue
    }
    const para = [line]
    i += 1
    while (i < lines.length && lines[i].trim() !== '' && !blockStart(lines, i)) {
      para.push(lines[i])
      i += 1
    }
    blocks.push({ tag: 'p', children: inline(para.join('\n')) })
  }
  return blocks
}

function blockStart(lines, i) {
  const line = lines[i]
  return line.startsWith('```') || /^(#{1,3}) /.test(line) || /^\s*([-*_])\s*\1\s*\1[\s-*_]*$/.test(line) || /^>\s?/.test(line) || /^[-*] /.test(line) || /^\d+\. /.test(line) || isTable(lines, i)
}

function isTable(lines, i) {
  return i + 1 < lines.length && lines[i].includes('|') && /^\s*\|?\s*:?-{3,}/.test(lines[i + 1])
}

function splitRow(line) {
  return line.trim().replace(/^\|/, '').replace(/\|$/, '').split('|').map((cell) => cell.trim())
}

function table(header, rows) {
  return {
    tag: 'table',
    children: [
      { tag: 'thead', children: [{ tag: 'tr', children: header.map((cell) => ({ tag: 'th', children: inline(cell) })) }] },
      { tag: 'tbody', children: rows.map((row) => ({ tag: 'tr', children: row.map((cell) => ({ tag: 'td', children: inline(cell) })) })) },
    ],
  }
}

function inline(text) {
  const out = []
  const re = /(`[^`\n]+`)|(\[[^\]]+\]\([^)\s]+\))|(https?:\/\/[^\s<>]+)|\b((?:[0-9a-fA-F]{8,}\/)?iss-[A-Za-z0-9-]+)\b/g
  let last = 0
  for (const match of text.matchAll(re)) {
    if (match.index > last) out.push({ tag: '#text', text: text.slice(last, match.index) })
    if (match[1]) out.push(codeToken(match[1].slice(1, -1)))
    else if (match[2]) out.push(linkToken(match[2]))
    else if (match[3]) out.push(autoToken(match[3]))
    else if (match[4]) out.push(issueToken(match[4]))
    last = match.index + match[0].length
  }
  if (last < text.length) out.push({ tag: '#text', text: text.slice(last) })
  return out
}

function codeToken(code) {
  if (issueID.test(code)) return issueToken(code)
  if (serviceID.test(code)) return { tag: 'button', attrs: { type: 'button', class: 'chip service md-service' }, text: code, service: code }
  return { tag: 'code', children: [{ tag: '#text', text: code }] }
}

function issueToken(id) {
  return { tag: 'button', attrs: { type: 'button', class: 'chip issue md-issue' }, text: id, issue: id }
}

function linkToken(raw) {
  const match = /^\[([^\]]+)\]\(([^)\s]+)\)$/.exec(raw)
  const href = match && safeHTTP(match[2])
  if (!href) return { tag: '#text', text: raw }
  return { tag: 'a', attrs: { href, rel: 'noopener noreferrer', target: '_blank' }, children: [{ tag: '#text', text: match[1] }] }
}

function autoToken(raw) {
  const shown = raw.replace(/[),.;]+$/, '')
  const href = safeHTTP(shown)
  if (!href) return { tag: '#text', text: raw }
  return { tag: 'a', attrs: { href, rel: 'noopener noreferrer', target: '_blank' }, children: [{ tag: '#text', text: shown }] }
}

export function mount(parent, src, hooks) {
  parent.replaceChildren()
  const wrap = document.createElement('div')
  wrap.className = 'md'
  for (const node of markdownTree(src)) wrap.append(toDOM(node, hooks || {}))
  parent.append(wrap)
}

function toDOM(node, hooks) {
  if (!node || node.tag === '#text') return document.createTextNode(node ? node.text || '' : '')
  const el = document.createElement(node.tag)
  if (node.attrs) {
    for (const [key, value] of Object.entries(node.attrs)) el.setAttribute(key, value)
  }
  if (node.text != null && !(node.children && node.children.length)) el.textContent = node.text
  if (node.tag === 'button' && node.code != null) {
    el.addEventListener('click', () => navigator.clipboard?.writeText(node.code))
  }
  if (node.tag === 'button' && node.issue && hooks && typeof hooks.onIssue === 'function') {
    el.addEventListener('click', () => hooks.onIssue(node.issue))
  }
  if (node.tag === 'button' && node.service && hooks && typeof hooks.onService === 'function') {
    el.addEventListener('click', () => hooks.onService(node.service))
  }
  for (const child of node.children || []) el.append(toDOM(child, hooks))
  return el
}

export function collectTags(nodes, into = []) {
  for (const node of nodes || []) {
    if (node.tag && node.tag !== '#text') into.push(node.tag)
    if (node.attrs && node.attrs.href) into.push('href:' + node.attrs.href)
    if (node.text) into.push('text:' + node.text)
    collectTags(node.children, into)
  }
  return into
}
