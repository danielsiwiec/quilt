import { useEffect, useLayoutEffect, useRef } from 'react'
import epub, { type Book, type Contents, type Location, type NavItem, type Rendition } from 'epubjs'
import { fonts, lineSpacing } from '../preferences'
import { fileURL } from '../types'
import { cachedResponse, rememberFile } from './cache'
import { pathFor, pathRange, quoteRange } from './locations'
import { clamp, excerpt, now, type Chapter, type Position, type Search, type ViewProps } from './view'

function table(book: Book, entries: NavItem[], depth = 0): Chapter[] {
    return entries.flatMap((entry) => {
        const section = book.spine.get(entry.href)
        const node = section
            ? [
                  {
                      depth,
                      label: entry.label.trim(),
                      position: { page: section.index + 1, location: 'href:' + entry.href },
                  },
              ]
            : []
        return [...node, ...table(book, entry.subitems ?? [], depth + 1)]
    })
}

// Count the text of each spine entry after first paint. Short title pages
// should not advance progress as much as entire chapters. The fallback for
// very large or malformed books still supports exact CFI resume.
async function textOffsets(book: Book, signal: AbortSignal) {
    const offsets = [0]
    for (let i = 0; i < book.packaging.spine.length; i++) {
        signal.throwIfAborted()
        const doc = (await book.archive.request(book.spine.get(i).url, 'xhtml')) as Document
        offsets.push(
            offsets[i] + Math.max(1, doc.querySelector('body')?.textContent?.trim().length ?? 0),
        )
        if (i % 10 === 9) await new Promise((resolve) => setTimeout(resolve, 0))
    }
    return offsets.map((x) => x / offsets[offsets.length - 1])
}

function searchBook(book: Book, signal: AbortSignal): Search {
    return async (query, stopped, add) => {
        const needle = query.toLowerCase()
        for (let page = 1; page <= book.packaging.spine.length; page++) {
            if (signal.aborted || stopped.aborted) return
            const section = book.spine.get(page - 1)
            // Search an independent document so a cancelled search never unloads or
            // changes the visible section. Results target exact CFIs, not headings.
            const doc = (await book.archive.request(section.url, 'xhtml')) as Document
            if (signal.aborted || stopped.aborted) return
            const body = doc.querySelector('body')
            if (!body) continue
            const hits: Chapter[] = []
            const walker = doc.createTreeWalker(body, NodeFilter.SHOW_TEXT)
            for (let node = walker.nextNode(); node && hits.length < 120; node = walker.nextNode()) {
                const text = node.textContent ?? ''
                const at = text.toLowerCase().indexOf(needle)
                if (at < 0) continue
                const range = doc.createRange()
                range.setStart(node, at)
                range.collapse(true)
                const location = section.cfiFromRange(range)
                hits.push({
                    label: excerpt(text, at, needle.length),
                    position: { page, location },
                    depth: 0,
                })
            }
            if (hits.length) add(hits)
        }
    }
}

function restrictContent(doc: Document) {
    // In addition to the script-free iframe sandbox, disallow remote resources,
    // scripted redirects and nested frames from untrusted books.
    doc.querySelectorAll('script,object,embed,iframe,meta[http-equiv]').forEach((node) => node.remove())
    const csp = doc.createElementNS('http://www.w3.org/1999/xhtml', 'meta')
    csp.setAttribute('http-equiv', 'Content-Security-Policy')
    csp.setAttribute(
        'content',
        "default-src 'none'; style-src 'unsafe-inline' blob: data:; img-src blob: data:; font-src blob: data:; media-src blob: data:",
    )
    doc.querySelector('head')?.prepend(csp)
}

function format(contents: Contents, props: ViewProps) {
    const doc = contents.document
    const night = props.theme === 'night'
    // WebKit paints a white canvas for a transparent light iframe in a dark page.
    // Paint the actual EPUB document, including its margins, in the reader's colors.
    const theme = getComputedStyle(contents.window.frameElement!)
    const ink = theme.getPropertyValue('--kr-text')
    const paper = theme.getPropertyValue('--kr-bg')
    doc.documentElement.style.setProperty('color-scheme', night ? 'dark' : 'light', 'important')
    doc.documentElement.style.setProperty('background-color', paper, 'important')
    const style = doc.getElementById('kr-type') ?? doc.createElement('style')
    style.id = 'kr-type'
    style.textContent = `
    html, body { font-size: ${props.fontSize}px !important; color: ${ink} !important; }
    body,p,li { ${fonts[props.font] ? 'font-family: ' + fonts[props.font] + ' !important;' : ''} line-height: ${lineSpacing[props.spacing]} !important; }
    body, body * { background-color: transparent !important; }
    p, li { text-align: start !important; overflow-wrap: anywhere; }
    body * { color: inherit !important; -webkit-text-fill-color: currentColor !important; }
    a, a * { color: ${night ? '#92bdff' : '#146359'} !important; }
    ::selection { background: #56b9ac66; }
    ::highlight(kavita) { background: ${night ? '#225349' : '#a0e6c5'}; }
  `
    if (!style.parentNode) doc.head.append(style)
    // The initial iframe width was measured before our type styles ran.
    // Remeasure in the same task, before epub.js locates the saved phrase
    // and counts pages. WebKit sometimes delivers ResizeObserver a frame later.
    contents.emit('expand')
}

function highlights(contents: Contents, { notes }: ViewProps) {
    const win = contents.window as Window & typeof globalThis
    if (!win.CSS?.highlights || !win.Highlight) return
    const marks = new win.Highlight()
    for (const note of notes) {
        if (note.page !== contents.sectionIndex + 1 || !note.text) continue
        try {
            if (note.location?.startsWith('epubcfi(')) {
                marks.add(contents.range(note.location))
            } else {
                const anchor = pathRange(contents.document, note.location ?? '')?.startContainer
                const match =
                    (anchor && quoteRange(anchor, note.text)) ??
                    quoteRange(contents.document.body, note.text)
                if (match) marks.add(match)
            }
        } catch {
            /* A changed edition may no longer have this range. */
        }
    }
    win.CSS.highlights.set('kavita', marks)
}

function bind(
    contents: Contents,
    latest: () => ViewProps,
    turn: (by: -1 | 1) => void,
    follow: () => void,
) {
    const doc = contents.document
    let swipe: { x: number; y: number } | undefined
    let lastSwipe = 0
    doc.addEventListener(
        'touchstart',
        (event) => {
            const finger = event.touches[0]
            swipe = event.touches.length === 1 ? { x: finger.clientX, y: finger.clientY } : undefined
        },
        { passive: true },
    )
    doc.addEventListener(
        'touchend',
        (event) => {
            if (!swipe || !doc.getSelection()?.isCollapsed) return
            const finger = event.changedTouches[0]
            const x = swipe.x - finger.clientX
            const y = swipe.y - finger.clientY
            if (Math.abs(x) > 42 && Math.abs(x) > 1.5 * Math.abs(y)) {
                lastSwipe = Date.now()
                turn(x > 0 ? 1 : -1)
            }
            swipe = undefined
        },
        { passive: true },
    )
    doc.addEventListener('click', (event) => {
        if ((event.target as Element).closest('a')) return follow()
        if (Date.now() - lastSwipe < 350 || !doc.getSelection()?.isCollapsed) return
        const rect = doc.defaultView!.frameElement!.parentElement!.parentElement!.getBoundingClientRect()
        const x =
            (event.clientX + doc.defaultView!.frameElement!.getBoundingClientRect().left - rect.left) /
            rect.width
        if (x < 0.24) turn(-1)
        else if (x > 0.76) turn(1)
        else latest().onToggle()
    })
    doc.addEventListener('keydown', (event) => {
        if (event.ctrlKey || event.metaKey || event.altKey) return
        if (event.key === 'Escape') latest().onEscape()
        else if (['ArrowLeft', 'PageUp'].includes(event.key)) turn(-1)
        else if (['ArrowRight', 'PageDown', ' '].includes(event.key)) turn(1)
        else return
        event.preventDefault()
    })
    doc.addEventListener('selectionchange', () => {
        const selection = doc.getSelection()
        const text = selection?.toString().trim()
        latest().onSelection(
            text && selection
                ? {
                      text,
                      page: contents.sectionIndex + 1,
                      location: contents.cfiFromRange(selection.getRangeAt(0)),
                  }
                : undefined,
        )
    })
}

// epub.js returns an array here, despite its public type declaration.
const displayed = (rendition: Rendition) => rendition.getContents() as unknown as Contents[]

export default function Epub(props: ViewProps) {
    const container = useRef<HTMLDivElement>(null)
    const active = useRef<Rendition | undefined>(undefined)
    const fit = useRef<(() => void) | undefined>(undefined)
    const current = useRef(props)
    // A reflow can place the original phrase halfway down a new screen. Keep
    // its CFI until an explicit turn so repeated toolbar toggles do not drift.
    const anchor = useRef<string | undefined>(undefined)
    useLayoutEffect(() => {
        current.current = props
    })
    // Resize before the next paint when the toolbar changes. Waiting for a
    // ResizeObserver left the previous iframe briefly interactive.
    useLayoutEffect(() => {
        fit.current?.()
    }, [props.immersive])
    useEffect(() => {
        const reader = active.current
        if (!reader) return
        for (const content of displayed(reader)) format(content, current.current)
    }, [props.fontSize, props.theme, props.font, props.spacing])
    useEffect(() => {
        const reader = active.current
        if (!reader) return
        const cfi = anchor.current
        const timer = setTimeout(() => {
            if (cfi && cfi === anchor.current && reader === active.current) void reader.display(cfi)
        }, 120)
        return () => clearTimeout(timer)
    }, [props.fontSize, props.font, props.spacing])
    useEffect(() => {
        if (active.current) {
            for (const content of displayed(active.current)) highlights(content, current.current)
        }
    }, [props.notes])

    useEffect(() => {
        const abort = new AbortController()
        const { signal } = abort
        const host = container.current!
        host.setAttribute('aria-busy', 'true')
        const { item, start } = current.current
        let book: Book | undefined
        let resize: ResizeObserver | undefined
        function failed() {
            if (!signal.aborted)
                current.current.onError(
                    'Could not open this EPUB. Check that it is available and DRM-free.',
                )
        }
        const timeout = setTimeout(failed, 45_000)
        async function open() {
            const url = fileURL(item)
            const local = await cachedResponse(url, true)
            const response = local ?? (await fetch(url, { signal }))
            if (response.status !== 200) throw new Error('EPUB unavailable')
            const bytes = await response.arrayBuffer()
            if (bytes.byteLength !== item.bytes) throw new Error('Incomplete EPUB')
            signal.throwIfAborted()
            const source = epub({ replacements: 'blobUrl' })
            await source.open(bytes, 'binary')
            await source.ready
            if (signal.aborted) return source.destroy()
            book = source
            source.spine.hooks.content.register(restrictContent)
            const total = source.packaging.spine.length
            if (!total) throw new Error('EPUB has no content')
            if (!local) void rememberFile(url, bytes, item.bytes, 'application/epub+zip')
            let width = host.clientWidth,
                height = host.clientHeight
            let reflowing = false
            const reader = source.renderTo(host, {
                width,
                height,
                flow: 'paginated',
                spread: 'none',
                allowScriptedContent: false,
                resizeOnOrientationChange: false,
            })
            let offsets: number[] | undefined
            let moved = false
            function navigating() {
                moved = true
                anchor.current = undefined
            }
            const turn = (by: -1 | 1) => {
                navigating()
                current.current.onSelection()
                void (by === 1 ? reader.next() : reader.prev()).catch(failed)
            }
            async function go(target: Position) {
                const { location } = target
                const index = clamp(target.page - 1, 0, total - 1)
                if (location?.startsWith('//body/')) {
                    const section = source.spine.get(index)
                    await section.load(source.load.bind(source))
                    const range = pathRange(section.document, location)
                    if (range) return reader.display(section.cfiFromRange(range))
                }
                if (location?.startsWith('epubcfi(') && source.spine.get(location))
                    return reader.display(location)
                if (location?.startsWith('href:') && source.spine.get(location.slice(5)))
                    return reader.display(location.slice(5))
                return reader.display(index)
            }
            reader.hooks.content.register((contents: Contents) => {
                if (signal.aborted) return
                format(contents, current.current)
                highlights(contents, current.current)
                bind(contents, () => current.current, turn, navigating)
            })
            reader.on('displayError', failed)
            reader.on('relocated', (loc: Location) => {
                if (signal.aborted) return
                const { index, cfi, displayed: chapter } = loc.start
                const persist = moved && !anchor.current
                anchor.current ??= cfi
                let xpath
                try {
                    xpath = pathFor(reader.getRange(cfi))
                } catch {
                    /* image-only section */
                }
                const step = (chapter.page - 1) / Math.max(1, chapter.total)
                const fraction = offsets
                    ? offsets[index] + (offsets[index + 1] - offsets[index]) * step
                    : (index + step) / total
                current.current.onPosition(
                    {
                        page: index + 1,
                        location: cfi,
                        updated: now(),
                        xpath,
                        fraction: loc.atEnd ? 1 : clamp(fraction, 0.0001, 0.9999),
                    },
                    `${chapter.page} of ${chapter.total}`,
                    persist,
                )
                // epub.js replaces the iframe on resize. Serialize reflows and
                // coalesce any intermediate sizes into the latest dimensions.
                reflowing = false
                fit.current?.()
                if (!reflowing) host.setAttribute('aria-busy', 'false')
            })
            await go(start)
            if (signal.aborted) return
            clearTimeout(timeout)
            active.current = reader
            if (total < 300 && bytes.byteLength < 16 * 1024 * 1024) {
                void textOffsets(source, signal)
                    .then((x) => {
                        offsets = x
                    })
                    .catch(() => {})
            }
            current.current.onReady({
                total,
                chapters: table(source, source.navigation.toc),
                turn,
                search: searchBook(source, signal),
                go: (target) => {
                    navigating()
                    void go(target).catch(failed)
                },
            })
            fit.current = () => {
                if (
                    !reflowing &&
                    reader.location?.start &&
                    host.clientWidth &&
                    host.clientHeight &&
                    (width !== host.clientWidth || height !== host.clientHeight)
                ) {
                    reflowing = true
                    host.setAttribute('aria-busy', 'true')
                    width = host.clientWidth
                    height = host.clientHeight
                    // epub.js accepts an optional target CFI but omits it from the .d.ts.
                    const resizeTo = reader.resize.bind(reader) as (
                        width: number,
                        height: number,
                        cfi?: string,
                    ) => void
                    resizeTo(width, height, anchor.current)
                }
            }
            resize = new ResizeObserver(fit.current)
            resize.observe(host)
        }
        void open().catch(failed)
        return () => {
            clearTimeout(timeout)
            abort.abort()
            resize?.disconnect()
            fit.current = undefined
            active.current = undefined
            book?.destroy()
        }
    }, [])

    return <div className="kr-book" ref={container} />
}
