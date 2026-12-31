import {
    lazy,
    Suspense,
    useDeferredValue,
    useEffect,
    useLayoutEffect,
    useMemo,
    useRef,
    useState,
} from 'react'
import { createRoot } from 'react-dom/client'
import {
    ArrowDownUp,
    ArrowLeft,
    Layers,
    BookOpen,
    BookOpenCheck,
    Bookmark,
    ChevronDown,
    ChevronRight,
    CircleArrowDown,
    Clock3,
    CloudOff,
    Dices,
    Highlighter,
    House,
    LibraryBig,
    LoaderCircle,
    Menu,
    Newspaper,
    PanelsTopLeft,
    RefreshCw,
    Settings as Gear,
    Send,
    Search,
    Star,
    Tags,
    X,
    type LucideIcon,
} from 'lucide-react'
import '@fontsource-variable/fraunces/standard.css'
import '@fontsource-variable/public-sans'
import './style.css'
import { useLibrary } from './library'
import { defaultOrder, finished, match, names, normalize, orders, reading, type Order } from './books'
import { Details, Dialog, Highlight } from './Details'
import { settingName } from './settings/pages'
import { useDisplay } from './display'
import { useHomeShelves, type HomeShelf } from './home'
import { Updates } from './Updates'
import { SendDialog } from './Email'
import { ReadingDesk, Shelf, SeriesTile, Tile, type Actions } from './Shelves'
import { grouped, indexSeries, seriesKey, type Series } from './series'
import type { Item, Note } from './types'

const Settings = lazy(() => import('./Settings'))
const Reader = lazy(() => import('./reader/Reader'))
const links: [string, LucideIcon][][] = [
    [
        ['home', House],
        ['reading', BookOpen],
        ['wanted', Bookmark],
        ['finished', BookOpenCheck],
        ['notes', Highlighter],
        ['offline', CircleArrowDown],
    ],
    [
        ['book', LibraryBig],
        ['series', Layers],
        ['magazine', Newspaper],
        ['comic', PanelsTopLeft],
    ],
    [
        ['best', Star],
        ['recent', Clock3],
        ['genres', Tags],
    ],
]
const mobile: [string, LucideIcon, string][] = [
    ['home', House, 'Home'],
    ['all', LibraryBig, 'Library'],
    ['series', Layers, 'Series'],
    ['notes', Highlighter, 'Highlights'],
    ['menu', Menu, 'More'],
]
function params(hash: string) {
    const [path, opts] = hash.slice(1).split('?')
    const [view, subpage] = path.split('/')
    const section = view === 'settings' && settingName(subpage) ? subpage : ''
    const known = Object.hasOwn(names, view) || ['genre', 'author'].includes(view)
    return { section, view: known ? view : 'home', url: new URLSearchParams(opts) }
}
interface ShelfPosition {
    query: string
    state: string
    format: string
    order?: Order
    limit: number
    top: number
    strips: Record<string, number>
}
function shelfRows() {
    return Array.from(document.querySelectorAll<HTMLElement>('main .shelf .strip'))
}

function OfflineBar({ showShelf, retry }: { showShelf?: () => void; retry: () => Promise<void> }) {
    const [checking, setChecking] = useState(false)
    async function reconnect() {
        setChecking(true)
        try {
            await retry()
        } finally {
            setChecking(false)
        }
    }
    return (
        <div className="offline">
            <div className="offline-row">
                <strong role="status">
                    <CloudOff size={16} /> Offline
                </strong>
                {showShelf ? (
                    <button onClick={showShelf}>
                        On this device <ChevronRight size={14} />
                    </button>
                ) : (
                    <span>Changes sync when online</span>
                )}
                <button
                    onClick={() => void reconnect()}
                    disabled={checking}
                    aria-label="Try to reconnect"
                >
                    <RefreshCw size={14} className={checking ? 'rotate' : ''} />
                    {checking ? 'Checking' : 'Retry'}
                </button>
            </div>
        </div>
    )
}

function App() {
    const store = useLibrary()
    const { data, status } = store
    const [hash, route] = useState(() => location.hash)
    const { view, url, section } = useMemo(() => params(hash), [hash])
    const path = section ? view + '/' + section : view
    const controls = useDisplay()
    const { display } = controls
    const filter = url.get('filter') || ''
    const kind = url.get('kind') || ''
    const [query, setQuery] = useState('')
    const deferred = useDeferredValue(query.trim())
    const [order, sort] = useState<Order>()
    const [format, setFormat] = useState('')
    const [state, setState] = useState('')
    const [menu, setMenu] = useState(false)
    const [limit, show] = useState(60)
    const restoring = useRef<ShelfPosition | undefined>(undefined)
    const search = useRef<HTMLInputElement>(null)
    const more = useRef<HTMLDivElement>(null)
    const items = useMemo(
        () =>
            (data?.items || []).map((b) => {
                const stars =
                    display.source === 'goodreads'
                        ? b.goodreadsStars
                        : display.source === 'hardcover'
                          ? b.hardcoverStars
                          : undefined
                if (!stars && display.goodreads && display.hardcover) return b
                return {
                    ...b,
                    hardcover: display.hardcover ? b.hardcover : undefined,
                    goodreads: display.goodreads ? b.goodreads : undefined,
                    displayedSource: stars
                        ? display.source === 'goodreads'
                            ? 'Goodreads'
                            : 'Hardcover'
                        : 'Library',
                    stars: stars || b.stars,
                    rating: stars ? Math.round(stars * 20) : b.rating,
                } as Item
            }),
        [data?.items, display.source, display.goodreads, display.hardcover],
    )
    const notes = data?.notes || []
    const selected = items.find((b) => b.id === url.get('item'))
    const reader = items.find((b) => b.id === url.get('read'))
    const note = notes.find((n) => n.id === url.get('note') && n.itemId === reader?.id)
    const words = normalize(deferred).split(/\s+/)
    const searching = !!deferred && view !== 'notes'
    const offline = status === 'offline'
    // The offline landing page is temporary. Preserve the route, open reader,
    // and complete catalog so reconnecting never strands the app on a subset.
    const localHome = offline && view === 'home' && !searching
    const page = searching
        ? 'search'
        : localHome
          ? 'offline'
          : view === 'series' && filter
            ? 'volumes'
            : view
    const activePage = localHome ? 'home' : page
    const series = useMemo(() => indexSeries(items), [items])
    const current =
        view === 'series' && filter
            ? kind
                ? series.get(kind + ':' + filter)
                : [...series.values()].find((s) => s.name === filter)
            : undefined
    const sending = url.get('send')
    const delivery =
        sending === 'series'
            ? current?.members
            : sending && selected && selected.id === sending
              ? series.get(seriesKey(selected))?.members || [selected]
              : undefined
    const { shelves, genres } = useMemo(() => {
        const recent = [...items].sort(orders['Recently added'])
        const best = items.filter((b) => b.rating).sort(orders['Best rated'])
        const magazines = recent.filter((b) => b.kind === 'magazine')
        const shelves: Record<string, Item[]> = {
            reading: items.filter(reading).sort(orders['Last read']),
            wanted: items.filter((b) => b.state.wanted).sort(orders['Best rated']),
            finished: items.filter(finished),
            magazine: magazines,
            book: items.filter((b) => b.kind === 'book'),
            comic: recent.filter((b) => b.kind === 'comic'),
            best,
            recent,
            genre: items.filter((b) => b.genres.includes(filter)),
            series: items.filter((b) => b.series && (!kind || b.kind === kind)),
            volumes: current?.members || [],
            author: items.filter((b) => b.author.split(', ').includes(filter)),
        }
        const genres = new Map<string, number>()
        for (const item of items) for (const g of item.genres) genres.set(g, (genres.get(g) || 0) + 1)
        return { shelves, genres }
    }, [items, filter, kind, current])
    const popular = useMemo(
        () => [...new Set(data?.genres)].filter((g) => genres.has(g)),
        [data?.genres, genres],
    )
    const home = useHomeShelves(shelves, popular)
    const issues = page === 'volumes' && current?.kind !== 'book'
    const selectedOrder =
        order ||
        (issues
            ? 'Newest issue'
            : page === 'volumes'
              ? 'Series order'
              : localHome
                ? 'Last read'
                : defaultOrder(page))
    const isGrouped = ['book', 'magazine', 'comic', 'all', 'series'].includes(page)
    const matches = ['home', 'notes', 'genres', 'settings'].includes(page)
        ? []
        : (shelves[page] || items)
              .filter(
                  (b) =>
                      (page !== 'offline' || store.onDevice(b)) &&
                      (!format || format === b.format) &&
                      (!searching || match(b, words)) &&
                      (!state ||
                          (state === 'unread'
                              ? !finished(b) && !reading(b)
                              : state === 'reading'
                                ? reading(b)
                                : finished(b))),
              )
              .sort(orders[selectedOrder])
    const results = isGrouped ? grouped(matches, series, selectedOrder) : matches
    const matchingSeries =
        searching && deferred.length > 1
            ? [...series.values()].filter(
                  (s) =>
                      words.every((word) => normalize(s.name).includes(word)) &&
                      s.members.some((b) => matches.includes(b)),
              )
            : []

    useLayoutEffect(() => {
        history.scrollRestoration = 'manual'
        const changed = () => route(location.hash)
        const key = (e: KeyboardEvent) => {
            if (!document.querySelector('dialog[open]') && (e.metaKey || e.ctrlKey) && e.key === 'k') {
                e.preventDefault()
                search.current?.focus()
                search.current?.select()
            }
        }
        window.addEventListener('hashchange', changed)
        // The installed app can receive a shortcut between its first render
        // and subscription, especially on a cold offline WebKit launch.
        changed()
        window.addEventListener('keydown', key)
        return () => {
            window.removeEventListener('hashchange', changed)
            window.removeEventListener('keydown', key)
        }
    }, [])
    // Preserve the loaded portion of a long shelf, sort, filters and scroll
    // offsets on the history entry we return to after exploring a series.
    useLayoutEffect(() => {
        const saved: ShelfPosition | undefined = history.state?.shelf
        restoring.current = saved
        setQuery(saved?.query || '')
        sort(saved?.order)
        setState(saved?.state || '')
        setFormat(saved?.format || '')
        show(saved?.limit || 60)
        if (!saved) window.scrollTo(0, 0)
    }, [path, filter, kind])
    useLayoutEffect(() => {
        const saved = restoring.current
        if (saved) {
            if (
                !items.length ||
                saved.query.trim() !== deferred ||
                saved.order !== order ||
                saved.format !== format ||
                saved.state !== state ||
                saved.limit !== limit
            )
                return
            shelfRows().forEach((row) => {
                row.scrollLeft = saved.strips[row.dataset.shelf || ''] || 0
            })
            window.scrollTo(0, saved.top)
            restoring.current = undefined
        }
    }, [path, filter, kind, deferred, order, state, format, limit, items.length])
    function resetPage() {
        show(60)
        window.scrollTo(0, 0)
    }
    function searchFor(text: string) {
        if (Boolean(query.trim()) !== Boolean(text.trim())) {
            sort(undefined)
            setState('')
            setFormat('')
        }
        setQuery(text)
        resetPage()
    }
    useEffect(() => {
        if (!more.current) return
        const observer = new IntersectionObserver(
            (entries) => {
                if (entries[0].isIntersecting) show((n) => n + 60)
            },
            { rootMargin: '600px' },
        )
        observer.observe(more.current)
        return () => observer.disconnect()
    }, [limit, results.length, page])
    useEffect(() => {
        document.title =
            (reader?.title ||
                selected?.title ||
                filter ||
                settingName(section) ||
                names[view] ||
                'Library') + ' · Quilt'
    }, [view, section, filter, reader, selected])

    function go(next: string, filter?: string, kind?: string, parent?: string) {
        setMenu(false)
        search.current?.blur()
        const p = new URLSearchParams()
        if (filter) p.set('filter', filter)
        if (kind) p.set('kind', kind)
        const hash = '#' + next + (p.size ? '?' + p : '')
        if (hash === location.hash) {
            searchFor('')
            return
        }
        const shelf: ShelfPosition = {
            query,
            order,
            state,
            format,
            limit,
            top: window.scrollY,
            strips: Object.fromEntries(shelfRows().map((row) => [row.dataset.shelf, row.scrollLeft])),
        }
        history.replaceState({ ...history.state, shelf }, '')
        if (view === 'settings' && !section && next.startsWith('settings/')) parent = 'settings'
        history.pushState({ parent }, '', hash)
        setQuery('')
        route(location.hash)
        window.scrollTo(0, 0)
    }
    function openSeries(group: Series) {
        const parent = searching
            ? 'Search results'
            : page === 'series'
              ? kind
                  ? (
                        {
                            book: 'Book series',
                            magazine: 'Magazine series',
                            comic: 'Comic series',
                        } as Record<string, string>
                    )[kind]
                  : 'All series'
              : names[view]
        go('series', group.name, group.kind, parent)
    }
    function overlay(key: 'item' | 'read' | 'send', id: string, note?: Note) {
        const p = new URLSearchParams(url)
        p.set(key, id)
        if (note) p.set('note', note.id)
        history.pushState({ overlay: true }, '', '#' + path + '?' + p)
        route(location.hash)
    }
    function close() {
        if (history.state?.overlay) history.back()
        else {
            const p = new URLSearchParams(url)
            p.delete(sending ? 'send' : reader ? 'read' : 'item')
            p.delete('note')
            history.replaceState(null, '', '#' + path + (p.size ? '?' + p : ''))
            route(location.hash)
        }
    }
    const actions: Actions = {
        open: (b) => overlay('item', b.id),
        read: (b) => overlay(offline && !store.onDevice(b) ? 'item' : 'read', b.id),
        want: async (b) => {
            await store.update({ type: 'wanted', id: b.id, body: { wanted: !b.state.wanted } })
            store.message(b.state.wanted ? 'Removed from Want to read' : 'Added to Want to read', b.id)
        },
        saved: store.isSaved,
        cachedUntil: store.cachedUntil,
    }
    function at(n: Note) {
        if (offline && !items.some((b) => b.id === n.itemId && store.onDevice(b))) {
            store.message('Reconnect to open this highlight in the book.')
            return
        }
        overlay('read', n.itemId, n)
    }
    function random() {
        const pool = offline ? items.filter(store.onDevice) : items
        const unread = pool.filter((b) => b.kind === 'book' && !finished(b) && !reading(b))
        const choices = unread.length ? unread : pool
        if (choices.length) actions.open(choices[Math.floor(Math.random() * choices.length)])
    }
    function homeShelf(shelf: HomeShelf, index: number) {
        const { id, label, view } = shelf
        if (view === 'reading')
            return (
                <ReadingDesk
                    key={id}
                    label={label}
                    priority={index === 0}
                    books={shelves.reading}
                    actions={actions}
                    viewAll={() => go('reading')}
                />
            )
        if (view === 'book' || view === 'magazine' || view === 'comic') {
            const order = view === 'book' ? 'Last read' : 'Recently added'
            const entries = grouped(
                shelves[view].filter((b) => b.series).sort(orders[order]),
                series,
                order,
            )
            return (
                <Shelf
                    key={id}
                    shelf={shelf}
                    click={() => (view === 'book' ? go('series', undefined, view) : go(view))}
                >
                    {entries
                        .slice(0, 18)
                        .map(
                            (s) =>
                                'members' in s && <SeriesTile key={s.key} group={s} open={openSeries} />,
                        )}
                </Shelf>
            )
        }
        const genre = view === 'genre' ? label : undefined
        const books = genre
            ? items.filter((b) => b.genres.includes(genre)).sort(orders['Best rated'])
            : shelves[view]
        return (
            <Shelf key={id} shelf={shelf} click={() => go(view, genre)}>
                {books.slice(0, 18).map((b) => (
                    <Tile key={b.id} book={b} actions={actions} />
                ))}
            </Shelf>
        )
    }
    const counts: Record<string, number> = { book: 0, magazine: 0, comic: 0, series: series.size }
    for (const group of series.values()) counts[group.kind]++
    for (const b of items) if (!b.series) counts[b.kind]++
    const menuLinks = (
        <div className="side-inner">
            <button className="brand" onClick={() => go('home')}>
                <img src="/quilt.svg" alt="" />
                Quilt
            </button>
            <nav className="side-nav" aria-label="Library shortcuts">
                {links.map((group, i) => (
                    <div key={i}>
                        <div className="group-label">
                            {i === 0 ? 'My shelves' : i === 1 ? 'Library' : 'Discover'}
                        </div>
                        {group.map(([key, Icon]) => (
                            <button
                                key={key}
                                onClick={() => go(key)}
                                aria-current={
                                    activePage === key || (page === 'volumes' && key === 'series')
                                        ? 'page'
                                        : undefined
                                }
                            >
                                <Icon size={19} />
                                {names[key]}
                                {key in counts && <small>{counts[key]}</small>}
                            </button>
                        ))}
                    </div>
                ))}
            </nav>
            <div className="side-end">
                <button
                    onClick={() => go('settings')}
                    aria-current={page === 'settings' ? 'page' : undefined}
                >
                    <Gear size={18} />
                    Settings
                </button>
            </div>
        </div>
    )

    function list() {
        const resume =
            page === 'volumes' && current && !state && !format
                ? current.members.filter(reading).sort(orders['Last read'])[0]
                : undefined
        const shortcut =
            resume ||
            (page === 'volumes' && current && !state && !format
                ? current.kind === 'book'
                    ? current.members.find((b) => !finished(b))
                    : current.members[0]
                : undefined)
        return (
            <>
                {page === 'volumes' && (
                    <div className="series-actions">
                        <button
                            className="all-series"
                            onClick={() => (history.state?.parent ? history.back() : go('series'))}
                        >
                            <ArrowLeft size={16} /> {history.state?.parent || 'All series'}
                        </button>
                        {current && !offline && (
                            <button className="all-series" onClick={() => overlay('send', 'series')}>
                                <Send size={16} /> Send to device
                            </button>
                        )}
                    </div>
                )}
                <div className="heading">
                    <h1>
                        {searching
                            ? 'Search results'
                            : localHome
                              ? names.offline
                              : filter || names[view]}{' '}
                        <small>{results.length}</small>
                    </h1>
                    <div className="controls">
                        {!['reading', 'finished'].includes(page) && (
                            <label>
                                {state
                                    ? state === 'unread'
                                        ? 'Unread'
                                        : state === 'reading'
                                          ? 'Reading'
                                          : 'Finished'
                                    : 'Status'}
                                <ChevronDown size={15} />
                                <select
                                    aria-label="Filter by status"
                                    value={state}
                                    onChange={(e) => {
                                        setState(e.target.value)
                                        resetPage()
                                    }}
                                >
                                    <option value="">All statuses</option>
                                    <option value="unread">Unread</option>
                                    <option value="reading">Currently reading</option>
                                    <option value="finished">Finished</option>
                                </select>
                            </label>
                        )}
                        <label>
                            {format.toUpperCase() || 'Format'}
                            <ChevronDown size={15} />
                            <select
                                aria-label="Filter by format"
                                value={format}
                                onChange={(e) => {
                                    setFormat(e.target.value)
                                    resetPage()
                                }}
                            >
                                <option value="">All formats</option>
                                {['epub', 'pdf', 'cbz', 'cbr'].map((f) => (
                                    <option value={f} key={f}>
                                        {f.toUpperCase()}
                                    </option>
                                ))}
                            </select>
                        </label>
                        <label>
                            <ArrowDownUp size={15} />
                            {selectedOrder}
                            <select
                                aria-label="Sort by"
                                value={selectedOrder}
                                onChange={(e) => {
                                    sort(e.target.value as Order)
                                    resetPage()
                                }}
                            >
                                {Object.keys(orders)
                                    .filter(
                                        (key) =>
                                            (key !== 'Newest issue' || issues) &&
                                            (key !== 'Series order' || (!isGrouped && !issues)),
                                    )
                                    .map((key) => (
                                        <option key={key}>{key}</option>
                                    ))}
                            </select>
                        </label>
                    </div>
                </div>
                {shortcut && current && (!offline || store.onDevice(shortcut)) && (
                    <button className="series-read" onClick={() => actions.read(shortcut)}>
                        <BookOpen size={19} />
                        <span>
                            {resume
                                ? 'Continue reading'
                                : issues
                                  ? 'Read latest issue'
                                  : shortcut.number
                                    ? 'Read #' + shortcut.number
                                    : 'Read next'}
                        </span>
                        <strong>{shortcut.title}</strong>
                        {resume && <span>{Math.round(100 * resume.state.progress.fraction)}%</span>}
                    </button>
                )}
                {['all', 'book', 'magazine', 'comic'].includes(page) && (
                    <div className="tags library-jumps">
                        {['all', 'book', 'series', 'magazine', 'comic', 'genres'].map((k) => (
                            <button key={k} aria-pressed={k === page} onClick={() => go(k)}>
                                {k === 'all' ? 'All' : names[k]}
                            </button>
                        ))}
                    </div>
                )}
                {page === 'series' && (
                    <nav className="tags library-jumps" aria-label="Series type">
                        {['', 'book', 'magazine', 'comic'].map((k) => (
                            <button
                                key={k}
                                aria-pressed={k === kind}
                                onClick={() => go('series', undefined, k)}
                            >
                                {k ? names[k] : 'All'}
                            </button>
                        ))}
                    </nav>
                )}
                {page === 'book' && (
                    <button className="all-series" onClick={() => go('series', undefined, 'book')}>
                        <Layers size={16} /> Browse book series
                    </button>
                )}
                {matchingSeries.length > 0 && (
                    <div className="tags library-jumps search-series">
                        {matchingSeries.map((s) => (
                            <button key={s.key} onClick={() => openSeries(s)}>
                                <Layers size={15} />
                                {s.name} · {s.members.length}
                            </button>
                        ))}
                    </div>
                )}
                {results.length ? (
                    <div className="grid">
                        {results
                            .slice(0, limit)
                            .map((b) =>
                                'members' in b ? (
                                    <SeriesTile
                                        key={b.key}
                                        group={b}
                                        open={openSeries}
                                        showKind={page === 'series' && !kind}
                                    />
                                ) : (
                                    <Tile
                                        key={b.id}
                                        actions={actions}
                                        book={b}
                                        inSeries={page === 'volumes'}
                                    />
                                ),
                            )}
                    </div>
                ) : (
                    <div className="empty">
                        <LibraryBig size={36} />
                        <h2>
                            {format || state || searching
                                ? 'No matches'
                                : offline && page === 'offline'
                                  ? 'No titles on this device'
                                  : 'Nothing here yet'}
                        </h2>
                        <p>
                            {format || state || searching
                                ? 'Try a different search or filter.'
                                : page === 'offline' && offline
                                  ? 'Reconnect and choose Save offline on a title to read it here without a connection.'
                                  : page === 'offline'
                                    ? 'Open a title to keep it here for seven days, or choose Save offline to keep it longer.'
                                    : page === 'wanted'
                                      ? 'Bookmark a title to add it to this shelf.'
                                      : 'Open a title from your library to get started.'}
                        </p>
                        <button
                            className="secondary"
                            onClick={() => {
                                setFormat('')
                                setState('')
                                searchFor('')
                                if (!format && !state && !searching) go('all')
                            }}
                        >
                            {format || state || searching ? 'Clear filters' : 'Browse library'}
                        </button>
                    </div>
                )}
                {results.length > limit && (
                    <div ref={more}>
                        <button className="secondary" onClick={() => show((n) => n + 60)}>
                            Show more
                        </button>
                    </div>
                )}
            </>
        )
    }
    function highlights() {
        const index = new Map(items.map((b) => [b.id, b]))
        const filtered = notes
            .filter((n) => {
                const b = index.get(n.itemId)
                return (
                    b &&
                    words.every((word) =>
                        normalize([n.text, n.comment, b.title, b.author].join(' ')).includes(word),
                    )
                )
            })
            .sort((a, b) => b.updated - a.updated)
        return (
            <>
                <h1>
                    Highlights <small>{filtered.length}</small>
                </h1>
                <div className="note-list">
                    {filtered.map((n) => (
                        <Highlight key={n.id} b={index.get(n.itemId)!} note={n} store={store} at={at} />
                    ))}
                </div>
                {!filtered.length && (
                    <p>
                        {query
                            ? 'No matching highlights.'
                            : 'Select text in a book to save your first highlight.'}
                    </p>
                )}
            </>
        )
    }
    function content() {
        if (!data)
            return (
                <div className="empty">
                    {status === 'loading' ? (
                        <LoaderCircle className="rotate" />
                    ) : (
                        <>
                            <CloudOff />
                            <h2>Library unavailable</h2>
                            <button className="primary" onClick={() => void store.sync()}>
                                Try again
                            </button>
                        </>
                    )}
                </div>
            )
        if (page === 'settings')
            return (
                <Suspense
                    fallback={
                        <div className="empty">
                            <LoaderCircle className="rotate" />
                        </div>
                    }
                >
                    <Settings section={section} store={store} go={go} home={home} {...controls} />
                </Suspense>
            )
        if (!items.length)
            return (
                <div className="empty">
                    <LibraryBig />
                    <h2>Your library is empty</h2>
                    <p>Connect a folder of books, magazines or comics on the server.</p>
                </div>
            )
        if (page === 'home')
            return (
                <>
                    <h1 className="visually-hidden">Home</h1>
                    {home.rows.filter((row) => !row.empty).map(homeShelf)}
                </>
            )
        if (page === 'notes') return highlights()
        if (page === 'genres')
            return (
                <>
                    <h1>Genres</h1>
                    <div className="genre-grid">
                        {[
                            ...popular,
                            ...[...genres.keys()].filter((g) => !popular.includes(g)).sort(),
                        ].map((g) => (
                            <button key={g} onClick={() => go('genre', g)}>
                                {g}
                                <span>{genres.get(g)}</span>
                            </button>
                        ))}
                    </div>
                </>
            )
        return list()
    }

    return (
        <>
            {menu && (
                <Dialog close={() => setMenu(false)} className="menu" label="Navigation">
                    {menuLinks}
                </Dialog>
            )}
            <header className="masthead">
                <div className="top">
                    <button className="brand" onClick={() => go('home')} aria-label="Quilt home">
                        <img src="/quilt.svg" alt="" />
                        <span>Quilt</span>
                    </button>
                    <nav className="primary-nav" aria-label="Main">
                        <button
                            aria-current={activePage === 'home' ? 'page' : undefined}
                            onClick={() => go('home')}
                        >
                            Home
                        </button>
                        <div className="browse-nav">
                            <button
                                aria-current={
                                    [
                                        'all',
                                        'book',
                                        'magazine',
                                        'comic',
                                        'genre',
                                        'genres',
                                        'author',
                                    ].includes(page)
                                        ? 'page'
                                        : undefined
                                }
                                onClick={() => go('all')}
                            >
                                Library
                            </button>
                            <button
                                className="browse-more"
                                aria-label="Library shortcuts"
                                aria-haspopup="dialog"
                                aria-expanded={menu}
                                onClick={() => setMenu(true)}
                            >
                                <ChevronDown size={16} />
                            </button>
                        </div>
                        {['series', 'wanted', 'notes'].map((k) => (
                            <button
                                key={k}
                                aria-current={
                                    page === k || (page === 'volumes' && k === 'series')
                                        ? 'page'
                                        : undefined
                                }
                                onClick={() => go(k)}
                            >
                                {names[k]}
                            </button>
                        ))}
                    </nav>
                    <div className="search-input">
                        <Search size={19} />
                        <input
                            ref={search}
                            type="search"
                            value={query}
                            onChange={(e) => searchFor(e.target.value)}
                            onKeyDown={(e) => {
                                if (e.key === 'Escape') {
                                    searchFor('')
                                    search.current?.blur()
                                }
                            }}
                            aria-label="Search"
                            placeholder={
                                view === 'notes' ? 'Highlights and notes…' : 'Titles, authors, series…'
                            }
                        />
                        {query ? (
                            <button
                                aria-label="Clear search"
                                onClick={() => {
                                    searchFor('')
                                    search.current?.focus()
                                }}
                            >
                                <X size={17} />
                            </button>
                        ) : (
                            <kbd>⌘ K</kbd>
                        )}
                    </div>
                    <button
                        title="Surprise me"
                        className="random icon"
                        aria-label="Surprise me"
                        onClick={random}
                        disabled={offline ? !items.some(store.onDevice) : !items.length}
                    >
                        <Dices size={21} />
                    </button>
                    <button
                        className="settings-button icon"
                        aria-label="Settings"
                        title="Settings"
                        aria-current={page === 'settings' ? 'page' : undefined}
                        onClick={() => go('settings')}
                    >
                        <Gear size={21} />
                    </button>
                </div>
                {offline && (
                    <OfflineBar
                        showShelf={page === 'offline' || !data ? undefined : () => go('offline')}
                        retry={store.sync}
                    />
                )}
            </header>
            <main className="library">
                <div className="content">{content()}</div>
            </main>
            <nav className="bottom" aria-label="Main">
                {mobile.map(([key, Icon, label]) => (
                    <button
                        key={key}
                        onClick={() => (key === 'menu' ? setMenu(true) : go(key))}
                        aria-current={
                            activePage === key ||
                            (key === 'series' && page === 'volumes') ||
                            (key === 'menu' &&
                                [
                                    'settings',
                                    'reading',
                                    'wanted',
                                    'finished',
                                    'offline',
                                    'best',
                                    'recent',
                                ].includes(activePage)) ||
                            (key === 'all' &&
                                ['book', 'magazine', 'comic', 'genre', 'genres', 'author'].includes(
                                    page,
                                ))
                                ? 'page'
                                : undefined
                        }
                    >
                        <Icon size={21} />
                        {label}
                    </button>
                ))}
            </nav>
            {selected && !reader && (
                <Details
                    send={() => overlay('send', selected.id)}
                    key={selected.id}
                    book={selected}
                    items={items}
                    store={store}
                    actions={actions}
                    close={close}
                    go={go}
                    at={at}
                />
            )}
            {delivery && !reader && (
                <SendDialog
                    key={'send-' + sending}
                    books={delivery}
                    single={sending === 'series' ? undefined : selected}
                    offline={status === 'offline'}
                    close={close}
                />
            )}
            {reader && (
                <Suspense
                    fallback={
                        <div className="loading">
                            <LoaderCircle className="rotate" />
                        </div>
                    }
                >
                    <Reader
                        key={reader.id}
                        item={reader}
                        offline={offline}
                        notes={notes}
                        onClose={close}
                        start={note}
                        resume={store.resume}
                        onProgress={(p) =>
                            void store.update({ type: 'progress', id: reader.id, body: p })
                        }
                        onNote={(n) => void store.update({ type: 'notes', id: n.id, body: n })}
                    />
                </Suspense>
            )}
            <Updates
                idle={
                    status === 'ready' &&
                    !reader &&
                    !selected &&
                    !sending &&
                    !menu &&
                    !store.notice &&
                    !Object.keys(store.saving).length
                }
                settings={view === 'settings'}
            />
            {store.notice && !selected && (
                <div className="toast" role="status">
                    {store.notice}
                </div>
            )}
        </>
    )
}

createRoot(document.getElementById('root')!).render(<App />)
