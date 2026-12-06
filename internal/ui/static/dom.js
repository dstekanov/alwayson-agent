export function el(tag, attrs, text) {
  const node = document.createElement(tag)
  if (attrs) {
    for (const [key, value] of Object.entries(attrs)) {
      if (value == null || value === false) continue
      if (key === 'class') node.className = value
      else node.setAttribute(key, String(value))
    }
  }
  if (text != null) node.textContent = text
  return node
}

export function svg(tag, attrs) {
  const node = document.createElementNS('http://www.w3.org/2000/svg', tag)
  if (attrs) {
    for (const [key, value] of Object.entries(attrs)) node.setAttribute(key, String(value))
  }
  return node
}

export function clear(node) {
  node.replaceChildren()
}

export function arrowIcon() {
  const icon = svg('svg', { viewBox: '0 0 24 24', class: 'icon', 'aria-hidden': 'true' })
  icon.append(svg('path', { d: 'M12 19V6M12 6l-5 5M12 6l5 5', fill: 'none', 'stroke-width': '2', 'stroke-linecap': 'round', 'stroke-linejoin': 'round' }))
  return icon
}

export function micIcon() {
  const icon = svg('svg', { viewBox: '0 0 24 24', class: 'icon', 'aria-hidden': 'true' })
  icon.append(svg('path', { d: 'M12 3a3 3 0 0 1 3 3v6a3 3 0 0 1-6 0V6a3 3 0 0 1 3-3zM5 11a7 7 0 0 0 14 0M12 18v3', fill: 'none', 'stroke-width': '2', 'stroke-linecap': 'round' }))
  return icon
}
