// Kavita and KOReader store structural paths, while the browser reader uses
// EPUB CFIs. Walk XHTML explicitly so namespace prefixes do not change matches.
export function pathFor(range?: Range): string | undefined {
  if (!range) return
  const parts = []
  let node: Node | null = range.startContainer
  while (node && node.nodeName.toLowerCase() !== 'body') {
    const text = node.nodeType === Node.TEXT_NODE
    let index = 1
    for (let prev = node.previousSibling; prev; prev = prev.previousSibling) {
      if (prev.nodeName === node.nodeName) index++
    }
    parts.unshift(
      (text ? 'text()' : node.nodeName.toLowerCase()) +
        '[' +
        index +
        ']' +
        (text ? '.' + range.startOffset : ''),
    )
    node = node.parentNode
  }
  return node ? '//body/' + parts.join('/') : undefined
}

export function pathRange(doc: Document, path: string): Range | undefined {
  if (!path.startsWith('//body/')) return
  let node: Node | null = doc.querySelector('body')
  let offset = 0
  for (const segment of path.slice(7).split('/')) {
    if (!node) return
    const match = /^([\w-]+|text\(\))(?:\[(\d+)\])?(?:\.(\d+))?$/.exec(segment)
    if (!match) return
    const name = match[1] === 'text()' ? '#text' : match[1]
    node = Array.from(node.childNodes).filter((n) => n.nodeName.toLowerCase() === name)[
      Number(match[2] ?? 1) - 1
    ]
    offset = Number(match[3] ?? 0)
  }
  if (!node) return
  const result = doc.createRange()
  result.setStart(
    node,
    Math.min(offset, node.nodeType === Node.TEXT_NODE ? node.nodeValue!.length : node.childNodes.length),
  )
  result.collapse(true)
  return result
}

// Reconstruct highlights that have quote text but no exact browser range.
// Ignore layout whitespace and soft hyphens, retaining offsets into the real
// text nodes so a single highlight can span paragraphs or PDF text runs.
export function quoteRange(root: Node, quote: string): Range | undefined {
  const doc = root.ownerDocument
  if (!doc) return
  const clean = (text: string) => text.replace(/[\s\u00ad\u200b]/g, '')
  const needle = clean(quote)
  if (!needle) return
  const walker = doc.createTreeWalker(root, NodeFilter.SHOW_TEXT)
  const runs: { start: number; end: number; node: Node }[] = []
  let text = ''
  let at = -1
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    const start = text.length
    text += clean(node.textContent ?? '')
    runs.push({ node, start, end: text.length })
    at = text.indexOf(needle, Math.max(0, start - needle.length))
    if (at >= 0) break
  }
  if (at < 0) return
  function point(index: number) {
    const { node, start } = runs.find((run) => index < run.end)!
    const raw = node.textContent!
    let offset = 0
    for (let n = start; offset < raw.length; offset++) {
      if (clean(raw[offset]) && n++ === index) break
    }
    return { node, offset }
  }
  const from = point(at),
    to = point(at + needle.length - 1)
  const range = doc.createRange()
  range.setStart(from.node, from.offset)
  range.setEnd(to.node, to.offset + 1)
  return range
}
