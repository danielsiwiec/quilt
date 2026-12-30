import { getDocument, GlobalWorkerOptions, TextLayer, type PDFDocumentProxy } from 'pdfjs-dist'
import workerURL from 'pdfjs-dist/build/pdf.worker.min.mjs?url'
import { fileURL, type Item } from '../types'
import { excerpt, type Chapter } from './view'
import type { PageSource } from './Pages'
import { cachedResponse, rememberFile } from './cache'

GlobalWorkerOptions.workerSrc = workerURL
const base = new URL(import.meta.env.DEV ? '/node_modules/pdfjs-dist/' : '/pdfjs/', location.href).href

async function outline(pdf: PDFDocumentProxy): Promise<Chapter[]> {
  const sections = await pdf.getOutline()
  const chapters: Chapter[] = []
  async function visit(nodes: typeof sections, depth: number) {
    for (const section of nodes) {
      const dest =
        typeof section.dest === 'string' ? await pdf.getDestination(section.dest) : section.dest
      if (dest?.[0] != null) {
        const page = typeof dest[0] === 'number' ? dest[0] : await pdf.getPageIndex(dest[0])
        chapters.push({ label: section.title, position: { page: page + 1 }, depth })
      }
      if (section.items?.length) await visit(section.items, depth + 1)
    }
  }
  if (sections) await visit(sections, 0)
  return chapters
}

export async function openPDF(item: Item, signal: AbortSignal): Promise<PageSource> {
  const url = fileURL(item)
  // A controlling service worker streams the complete response into local
  // storage while PDF.js reads it. Avoid copying a large PDF out of its worker.
  const streaming =
    !!navigator.serviceWorker?.controller &&
    !!globalThis.caches &&
    typeof TransformStream !== 'undefined'
  const data = streaming ? undefined : await (await cachedResponse(url, true))?.arrayBuffer()
  signal.throwIfAborted()
  const task = getDocument({
    ...(data ? { data } : { url, httpHeaders: { 'X-Quilt-Reader': 'pdf' } }),
    cMapUrl: base + 'cmaps/',
    standardFontDataUrl: base + 'standard_fonts/',
    wasmUrl: base + 'wasm/',
    iccUrl: base + 'iccs/',
    rangeChunkSize: 256 * 1024,
    canvasMaxAreaInBytes: 32 * 1024 * 1024,
  })
  signal.addEventListener('abort', () => void task.destroy(), { once: true })
  const pdf = await task.promise
  // First visits and HTTP origins can have no service worker yet.
  if (!data && !streaming) {
    void pdf
      .getDownloadInfo()
      .then(async ({ length }) => {
        if (!signal.aborted && length === item.bytes) {
          const bytes = await pdf.getData()
          await rememberFile(url, bytes.buffer as ArrayBuffer, item.bytes, 'application/pdf')
        }
      })
      .catch(() => {}) // closing while still streaming is normal
  }

  return {
    count: pdf.numPages,
    chapters: outline(pdf).catch(() => []),
    async search(query, abort, add) {
      const lower = query.toLowerCase()
      for (let page = 1; page <= pdf.numPages; page++) {
        if (signal.aborted || abort.aborted) return
        const source = await pdf.getPage(page)
        const content = await source.getTextContent()
        const text = content.items
          .map((part) => ('str' in part ? part.str : ''))
          .join(' ')
          .replace(/\s+/g, ' ')
        const index = text.toLowerCase().indexOf(lower)
        if (index !== -1)
          add([{ label: excerpt(text, index, query.length), position: { page }, depth: 0 }])
      }
    },
    async render(page, root, width, reportRatio, abort) {
      const source = await pdf.getPage(page)
      abort.throwIfAborted()
      const { width: w, height: h } = source.getViewport({ scale: 1 })
      reportRatio(page, h / w)
      // Bound both the pixel area and maximum canvas dimensions on iOS.
      const scale = Math.min(
        (width * devicePixelRatio) / w,
        Math.sqrt(6_000_000 / (h * w)),
        6000 / Math.max(w, h),
      )
      const viewport = source.getViewport({ scale })
      const canvas = document.createElement('canvas')
      canvas.width = Math.floor(viewport.width)
      canvas.height = Math.floor(viewport.height)
      const paint = source.render({ canvas, viewport })
      const text = document.createElement('div')
      text.className = 'kr-text'
      const cssViewport = source.getViewport({ scale: width / w })
      text.style.setProperty('--total-scale-factor', String(cssViewport.scale * cssViewport.userUnit))
      const layer = new TextLayer({
        textContentSource: source.streamTextContent(),
        container: text,
        viewport: cssViewport,
      })
      abort.addEventListener(
        'abort',
        () => {
          paint.cancel()
          layer.cancel()
          canvas.width = canvas.height = 0
          source.cleanup()
        },
        { once: true },
      )
      await paint.promise
      abort.throwIfAborted()
      root.replaceChildren(canvas, text)
      // Some scanned PDFs have malformed font information but valid graphics.
      await layer.render().catch(() => text.remove())
    },
  }
}
