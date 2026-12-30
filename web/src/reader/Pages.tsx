import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { clamp, now, type Chapter, type Position, type Search, type ViewProps } from './view'
import { layout } from './layout'
import { quoteRange } from './locations'
import { comicURL, type Item } from '../types'
import { cachedResponse, rememberPage } from './cache'

type Measure = (page: number, ratio: number) => void

export interface PageSource {
    count: number
    chapters: Promise<Chapter[]>
    search?: Search
    render: (
        page: number,
        root: HTMLElement,
        width: number,
        measure: Measure,
        signal: AbortSignal,
    ) => Promise<void>
}

async function openComic(item: Item, signal: AbortSignal): Promise<PageSource> {
    const base = comicURL(item)
    const response = (await cachedResponse(base, true)) ?? (await fetch(base, { signal }))
    if (!response.ok) throw new Error('Could not open comic archive.')
    const { pages } = await response.json()
    return {
        count: pages,
        chapters: Promise.resolve([]),
        async render(page, root, _width, measure, abort) {
            const url = comicURL(item, page)
            const local = await cachedResponse(url)
            const response = local ?? (await fetch(url, { signal: abort }))
            if (response.status !== 200) throw new Error('Comic page unavailable')
            const blob = await response.blob()
            abort.throwIfAborted()
            const image = new Image()
            image.alt = 'Page ' + page
            const src = URL.createObjectURL(blob)
            image.src = src
            abort.addEventListener(
                'abort',
                () => {
                    image.removeAttribute('src')
                    URL.revokeObjectURL(src)
                },
                { once: true },
            )
            await image.decode()
            abort.throwIfAborted()
            measure(page, image.naturalHeight / image.naturalWidth)
            root.replaceChildren(image)
            if (!local) void rememberPage(item, pages, page, blob)
        },
    }
}

function Page({
    page,
    source,
    width,
    measure,
}: {
    page: number
    source: PageSource
    width: number
    measure: Measure
}) {
    const el = useRef<HTMLDivElement>(null)
    const [error, setError] = useState(false)
    const [retry, setRetry] = useState(0)
    // Keep the previous canvas visible during a pinch. High-resolution rendering
    // resumes only when width settles, and only for pages close to the viewport.
    const [paintWidth, setPaintWidth] = useState(width)
    useEffect(() => {
        const timer = setTimeout(() => setPaintWidth(width), 160)
        return () => clearTimeout(timer)
    }, [width])
    useEffect(() => {
        const abort = new AbortController()
        source.render(page, el.current!, paintWidth, measure, abort.signal).catch(() => {
            if (!abort.signal.aborted) setError(true)
        })
        return () => abort.abort()
    }, [page, paintWidth, source, measure, retry])
    return (
        <>
            <div ref={el} className="kr-sheet-content" />
            {error && (
                <button
                    className="kr-retry"
                    onClick={() => {
                        setError(false)
                        setRetry((value) => value + 1)
                    }}
                >
                    Retry page {page}
                </button>
            )}
        </>
    )
}

function getOffset(at: Position) {
    return at.location?.startsWith('offset:') ? clamp(Number(at.location.slice(7)) || 0, 0, 1) : 0
}

function ScrollView({ source, view }: { source: PageSource; view: ViewProps }) {
    const frame = useRef<HTMLDivElement>(null)
    const current = useRef(view)
    const [size, setSize] = useState({ width: 0, height: 0 })
    const [ratios, setRatios] = useState(new Map<number, number>())
    const measure: Measure = useMemo(
        () => (page, ratio) => {
            if (ratio > 0 && Number.isFinite(ratio)) {
                setRatios((prev) => (prev.get(page) === ratio ? prev : new Map(prev).set(page, ratio)))
            }
        },
        [],
    )
    const [top, setTop] = useState(0)
    const restored = useRef<number | null>(null)
    const gap = view.immersive ? 0 : 6
    const width = Math.max(
        1,
        Math.round(
            (view.immersive || view.fit === 'width'
                ? size.width
                : Math.min(size.width, size.height / (ratios.values().next().value ?? 1.42))) *
                view.zoom,
        ),
    )
    const pages = useMemo(() => layout(source.count, width, ratios, gap), [source, width, ratios, gap])
    const before = useRef<typeof pages | null>(null)
    const position = useRef({ page: view.start.page, offset: getOffset(view.start) })
    const center = useRef({ x: 0.5, y: 0, pivotX: 0.5, pivotY: 0 })
    const [chapters, setChapters] = useState<Chapter[]>([])
    useLayoutEffect(() => {
        current.current = view
    })

    useLayoutEffect(() => {
        const el = frame.current!
        const observer = new ResizeObserver(() =>
            setSize({ width: el.clientWidth, height: el.clientHeight }),
        )
        observer.observe(el)
        return () => observer.disconnect()
    }, [])
    useEffect(() => {
        void source.chapters.then(setChapters)
    }, [source])

    useLayoutEffect(() => {
        if (!size.width) return
        const el = frame.current!
        const { page, offset } = position.current
        const { x, y, pivotX, pivotY } = center.current
        el.scrollTop = pages.top(page, offset) + y - pivotY
        el.scrollLeft = pages.width * x - el.clientWidth * pivotX
        center.current = { x: 0.5, y: 0, pivotX: 0.5, pivotY: 0 }
        before.current = pages
        setTop(el.scrollTop)
        position.current = pages.locate(el.scrollTop)
        restored.current = el.scrollTop
    }, [pages, size])

    const scrolled = useCallback(() => {
        const el = frame.current!
        if (!before.current) return
        const y = Math.max(0, el.scrollTop)
        setTop(y)
        const at = before.current.locate(y)
        position.current = at
        if (restored.current === y) return
        restored.current = y
        const bottom = y + el.clientHeight >= before.current.height - 2
        const page = bottom ? source.count : at.page
        const offset = bottom && at.page !== page ? 0 : at.offset
        current.current.onPosition({
            page,
            location: 'offset:' + offset.toFixed(4),
            fraction: bottom ? 1 : Math.min(0.999, page / source.count),
            updated: now(),
        })
    }, [source.count])

    useEffect(() => {
        const el = frame.current!
        const go = (target: Position) => {
            if (!before.current) return
            restored.current = null
            el.scrollTop = before.current.top(target.page, getOffset(target))
            el.scrollLeft = (el.scrollWidth - el.clientWidth) / 2
            // Record jumps synchronously. An image decoding before the browser
            // dispatches scroll can otherwise restore the previous page.
            scrolled()
        }
        current.current.onReady({
            total: source.count,
            search: source.search,
            chapters,
            go,
            turn: (by) => go({ page: position.current.page + by }),
        })
    }, [source, chapters, scrolled])

    useEffect(() => {
        const el = frame.current!
        function selected() {
            const selection = document.getSelection()
            if (!selection || selection.isCollapsed) return current.current.onSelection()
            const page = selection.anchorNode?.parentElement?.closest<HTMLElement>('[data-kr-page]')
            const text = selection.toString().trim()
            if (page && el.contains(page) && text)
                current.current.onSelection({ page: Number(page.dataset.krPage), text })
        }
        let pinch: { distance: number; zoom: number } | undefined
        const distance = (a: Touch, b: Touch) => Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY)
        function touch(event: TouchEvent) {
            const [a, b] = event.touches
            if (!a || !b || !before.current) {
                pinch = undefined
                return
            }
            event.preventDefault()
            if (!pinch) pinch = { distance: distance(a, b), zoom: current.current.zoom }
            const rect = el.getBoundingClientRect()
            const x = (a.clientX + b.clientX) / 2 - rect.left
            const y = (a.clientY + b.clientY) / 2 - rect.top
            const zoom = clamp((pinch.zoom * distance(a, b)) / pinch.distance, 0.5, 4)
            const contentWidth = before.current.width
            const margin = Math.max(0, (el.clientWidth - contentWidth) / 2)
            center.current = {
                x: (el.scrollLeft + x - margin) / contentWidth,
                pivotX: x / rect.width,
                y: (y * zoom) / current.current.zoom,
                pivotY: y,
            }
            current.current.onZoom(zoom)
        }
        const prevent = (event: Event) => event.preventDefault()
        el.addEventListener('scroll', scrolled, { passive: true })
        el.addEventListener('gesturestart', prevent)
        el.addEventListener('gesturechange', prevent)
        el.addEventListener('touchstart', touch, { passive: false })
        el.addEventListener('touchmove', touch, { passive: false })
        el.addEventListener('touchend', touch, { passive: false })
        document.addEventListener('selectionchange', selected)
        return () => {
            el.removeEventListener('scroll', scrolled)
            el.removeEventListener('gesturestart', prevent)
            el.removeEventListener('gesturechange', prevent)
            el.removeEventListener('touchstart', touch)
            el.removeEventListener('touchmove', touch)
            el.removeEventListener('touchend', touch)
            document.removeEventListener('selectionchange', selected)
        }
    }, [source, scrolled])

    useEffect(() => {
        if (view.item.format !== 'pdf' || !view.notes.length || !CSS.highlights || !window.Highlight)
            return
        const root = frame.current!
        function highlight() {
            const marks = new Highlight()
            for (const note of view.notes) {
                if (!note.text) continue
                const layer = root.querySelector(`[data-kr-page="${note.page}"] .kr-text`)
                const match = layer && quoteRange(layer, note.text)
                if (match) marks.add(match)
            }
            CSS.highlights.set('kavita-pdf', marks)
        }
        const observer = new MutationObserver(highlight)
        observer.observe(root, { childList: true, subtree: true })
        highlight()
        return () => {
            observer.disconnect()
            CSS.highlights.delete('kavita-pdf')
        }
    }, [view.notes, view.item.format])

    const first = pages.locate(top - 0.75 * size.height).page
    const last = pages.locate(top + 1.75 * size.height).page
    return (
        <div
            ref={frame}
            className="kr-scroll"
            tabIndex={0}
            aria-label="Scrollable pages"
            onClick={(event) => {
                if (
                    (event.target as HTMLElement).closest('button') ||
                    !document.getSelection()?.isCollapsed
                )
                    return
                view.onToggle()
            }}
        >
            {size.width > 0 && (
                <div className="kr-pages" style={{ width, height: pages.height }}>
                    {Array.from({ length: last - first + 1 }, (_, index) => {
                        const page = first + index
                        return (
                            <div
                                className="kr-sheet"
                                data-kr-page={page}
                                key={page}
                                style={{
                                    top: pages.top(page),
                                    height: pages.top(page, 1) - pages.top(page) - gap,
                                }}
                            >
                                <Page page={page} source={source} width={width} measure={measure} />
                            </div>
                        )
                    })}
                </div>
            )}
        </div>
    )
}

export default function Pages(props: ViewProps) {
    const [source, setSource] = useState<PageSource>()
    const [item] = useState(props.item)
    const { onError } = props
    useEffect(() => {
        const abort = new AbortController()
        const loading =
            item.format === 'pdf'
                ? import('./pdf').then((module) => module.openPDF(item, abort.signal))
                : openComic(item, abort.signal)
        loading
            .then((doc) => {
                if (!Number.isSafeInteger(doc.count) || doc.count < 1 || doc.count > 100_000)
                    throw new Error('Invalid page count.')
                if (!abort.signal.aborted) setSource(doc)
            })
            .catch(() => {
                if (!abort.signal.aborted)
                    onError('Could not open this file. Check that it is available and try again.')
            })
        return () => abort.abort()
    }, [item, onError])
    return source && <ScrollView source={source} view={props} />
}
