import { useEffect, useRef, useState, type ReactNode } from 'react'
import {
    ArrowRight,
    BookOpen,
    Bookmark,
    Check,
    ChevronLeft,
    ChevronRight,
    CircleCheck,
    Clock3,
    Ellipsis,
    Layers,
    Star,
} from 'lucide-react'
import { coverURL } from './library'
import type { HomeShelf } from './home'
import { byline, finished, pct, reading, title } from './books'
import type { Item } from './types'
import { seriesCount, type Series } from './series'

// Native lazy loading alone eagerly requests several screens of images from
// every horizontal shelf. Use one observer for the grid and all shelf covers.
const pending = new WeakMap<Element, () => void>()
const covers = new IntersectionObserver(
    (entries) => {
        for (const entry of entries) {
            if (!entry.isIntersecting) continue
            pending.get(entry.target)?.()
            covers.unobserve(entry.target)
            pending.delete(entry.target)
        }
    },
    { rootMargin: '320px 140px', scrollMargin: '0px 160px' },
)

export function Cover({ book: b, priority }: { book: Item; priority?: boolean }) {
    const [failed, setFailed] = useState('')
    const [near, setNear] = useState(false)
    const ref = useRef<HTMLSpanElement>(null)
    const url = coverURL(b)
    useEffect(() => {
        const el = ref.current!
        pending.set(el, () => setNear(true))
        covers.observe(el)
        return () => {
            covers.unobserve(el)
            pending.delete(el)
        }
    }, [])
    return (
        <span className="cover" ref={ref}>
            {failed === url ? (
                <span className="placeholder" aria-hidden="true">
                    <BookOpen />
                    <strong>{title(b)}</strong>
                    <small>{byline(b)}</small>
                </span>
            ) : (
                <img
                    fetchPriority={priority ? 'high' : 'auto'}
                    decoding="async"
                    src={near || priority ? url : undefined}
                    onError={() => setFailed(url)}
                    alt=""
                />
            )}
        </span>
    )
}

export function Rating({ book: b }: { book: Item }) {
    return b.rating ? (
        <span className="rating" title={(b.displayedSource || 'Library') + ' rating out of 5'}>
            <Star size={13} fill="currentColor" strokeWidth={1.6} />
            {(b.stars ?? b.rating / 20).toFixed(2)}
            <span className="visually-hidden"> out of 5</span>
        </span>
    ) : null
}

const expiryDate = new Intl.DateTimeFormat(undefined, { month: 'short', day: 'numeric' })
export function OfflineUntil({ expires }: { expires: number }) {
    const date = new Date(expires)
    return (
        <time dateTime={date.toISOString()} title={date.toLocaleString()}>
            Offline until {expiryDate.format(date)}
        </time>
    )
}

export interface Actions {
    open: (b: Item) => void
    read: (b: Item) => void
    want: (b: Item) => void
    saved: (b: Item) => boolean
    cachedUntil: (b: Item) => number | undefined
}
export function Tile({
    book: b,
    actions: a,
    inSeries = false,
}: {
    book: Item
    actions: Actions
    inSeries?: boolean
}) {
    const expires = a.cachedUntil(b)
    return (
        <article className="tile">
            <button className="tile-body" onClick={() => a.open(b)}>
                <span className="art">
                    <Cover book={b} />
                    <span className="badges">
                        {finished(b) && (
                            <span className="done">
                                <Check size={14} strokeWidth={3} />
                                <span className="visually-hidden">Finished</span>
                            </span>
                        )}
                    </span>
                    {reading(b) && (
                        <span className="track">
                            <i style={{ width: pct(b) + '%' }} />
                        </span>
                    )}
                </span>
                <strong title={b.title}>
                    {inSeries && b.kind === 'book' && b.number ? (
                        <span className="volume-number">#{b.number} </span>
                    ) : null}
                    {inSeries && b.kind === 'magazine' ? byline(b) : title(b)}
                </strong>
                <span className="line">
                    {a.saved(b) && (
                        <>
                            <CircleCheck size={14} />
                            <span className="visually-hidden">Saved offline</span>
                        </>
                    )}
                    <span>
                        {inSeries && b.kind === 'magazine'
                            ? [b.format.toUpperCase(), b.pages ? b.pages + ' pages' : null]
                                  .filter(Boolean)
                                  .join(' · ')
                            : byline(b)}
                    </span>
                </span>
                {expires && (
                    <span className="line">
                        <Clock3 size={14} />
                        <OfflineUntil expires={expires} />
                    </span>
                )}
                <Rating book={b} />
            </button>
            <button
                className={'save-hover' + (b.state.wanted ? ' is-wanted' : '')}
                onClick={() => a.want(b)}
                aria-label={
                    b.state.wanted
                        ? 'Remove ' + b.title + ' from Want to read'
                        : 'Add ' + b.title + ' to Want to read'
                }
            >
                <Bookmark size={17} fill={b.state.wanted ? 'currentColor' : 'none'} />
            </button>
        </article>
    )
}

// The landscape stays behind the cover. The stitched edges follow the same paths as the hills.
function Landscape() {
    const hills = [
        ['--hills', 'M-5 160Q75 68 189 158T405 126'],
        ['--meadow', 'M-5 187Q60 215 142 165T405 186'],
        ['--grove', 'M-5 223Q75 186 159 237T405 189'],
    ]
    return (
        <svg
            className="landscape"
            aria-hidden="true"
            viewBox="0 0 400 300"
            preserveAspectRatio="none"
            fill="none"
        >
            {hills.map(([color, edge]) => (
                <g key={color}>
                    <path d={edge + 'V305H-5Z'} fill={`var(${color})`} />
                    <path
                        d={edge}
                        transform="translate(0 8)"
                        stroke="var(--stitch)"
                        strokeWidth="1.7"
                        strokeLinecap="round"
                        strokeDasharray="5 6"
                        opacity="0.85"
                    />
                </g>
            ))}
            <path
                d="M244 52q10 0 16 7 4-11 15-14M276 73q7 0 10 5 4-8 11-9"
                stroke="var(--bird)"
                strokeWidth="2.2"
                strokeLinecap="round"
            />
        </svg>
    )
}

export function ReadingDesk({
    label,
    priority,
    books,
    actions,
    viewAll,
}: {
    label: string
    priority: boolean
    books: Item[]
    actions: Actions
    viewAll: () => void
}) {
    const [b, ...rest] = books
    if (!b) return null
    const p = b.state.progress
    return (
        <section className="shelf reading-desk">
            <div className="shelf-heading">
                <h2>{label}</h2>
                <button
                    className="see-all"
                    aria-label={'View all ' + books.length + ' titles in progress'}
                    onClick={viewAll}
                >
                    View all {books.length} <ArrowRight size={16} />
                </button>
            </div>
            <div className={'desk' + (!rest.length ? ' reading-one' : '')}>
                <article className="progress-card featured">
                    <div className="jacket">
                        <div className="sun" />
                        <Landscape />
                        <button
                            aria-label={'Open details for ' + b.title}
                            onClick={() => actions.open(b)}
                        >
                            <Cover book={b} priority={priority} />
                        </button>
                    </div>
                    <div className="resume-copy">
                        <span className="format">
                            {b.format}
                            {p.page > 0
                                ? '  ·  ' +
                                  (b.format === 'epub' ? 'Section ' : 'Page ') +
                                  p.page +
                                  (b.pages ? ' of ' + b.pages : '')
                                : ''}
                        </span>
                        <button
                            className="featured-title"
                            onClick={() => actions.open(b)}
                            title={b.title}
                        >
                            {title(b)}
                        </button>
                        <span className="byline">{byline(b)}</span>
                        <div className="meter">
                            <div className="track">
                                <i style={{ width: pct(b) + '%' }} />
                            </div>
                            <span>{pct(b)}%</span>
                        </div>
                        <div className="reading-actions">
                            <button
                                className="primary resume-card"
                                onClick={() => actions.read(b)}
                                aria-label={'Resume ' + b.title}
                            >
                                <BookOpen size={17} /> Resume
                            </button>
                            <button
                                aria-label={'Details for ' + b.title}
                                onClick={() => actions.open(b)}
                                className="more"
                            >
                                <Ellipsis size={20} />
                            </button>
                        </div>
                    </div>
                </article>
                {rest.length > 0 && (
                    <div className="up-next">
                        {rest.slice(0, 3).map((book) => (
                            <article key={book.id} className="progress-card queue-row">
                                <button className="resume-card" onClick={() => actions.read(book)}>
                                    <span className="visually-hidden">Resume </span>
                                    <Cover book={book} />
                                    <span className="queue-copy">
                                        <strong title={book.title}>{title(book)}</strong>
                                        <span className="byline">{byline(book)}</span>
                                    </span>
                                    <span className="dial">
                                        <svg viewBox="0 0 44 44" fill="none" aria-hidden="true">
                                            <circle
                                                cx={22}
                                                cy={22}
                                                r={20}
                                                stroke="var(--stroke)"
                                                strokeWidth={2.75}
                                            />
                                            <circle
                                                cx={22}
                                                cy={22}
                                                r={20}
                                                stroke="var(--accent)"
                                                strokeWidth={2.75}
                                                strokeLinecap="round"
                                                pathLength={100}
                                                strokeDasharray={pct(book) + ' 100'}
                                                transform="rotate(-90 22 22)"
                                            />
                                        </svg>
                                        {pct(book)}%
                                    </span>
                                </button>
                                <button
                                    aria-label={'Details for ' + book.title}
                                    onClick={() => actions.open(book)}
                                    className="more"
                                >
                                    <Ellipsis size={19} />
                                </button>
                            </article>
                        ))}
                    </div>
                )}
            </div>
        </section>
    )
}

export function Shelf({
    shelf: { id, label },
    click,
    children,
}: {
    shelf: HomeShelf
    click: () => void
    children: ReactNode
}) {
    const row = useRef<HTMLDivElement>(null)
    const [start, setStart] = useState(true)
    const [end, setEnd] = useState(false)
    function check() {
        // A queued resize may arrive just after a live update removed this shelf.
        const el = row.current
        if (!el) return
        setStart(el.scrollLeft < 2)
        setEnd(el.scrollWidth - el.clientWidth - el.scrollLeft < 2)
    }
    useEffect(() => {
        const watcher = new ResizeObserver(check)
        watcher.observe(row.current!)
        check()
        return () => watcher.disconnect()
    }, [children])
    function slide(direction: number) {
        const el = row.current!
        el.scrollBy({ left: direction * el.clientWidth, behavior: 'smooth' })
    }
    return (
        <section className="shelf">
            <div className="shelf-heading">
                <h2>{label}</h2>
                <div className="shelf-buttons">
                    <button className="see-all" aria-label={'View all ' + label} onClick={click}>
                        View all
                        <ArrowRight size={15} />
                    </button>
                    {!(start && end) && (
                        <div className="arrows">
                            <button
                                disabled={start}
                                onClick={() => slide(-1)}
                                aria-label={'Previous ' + label}
                            >
                                <ChevronLeft size={18} />
                            </button>
                            <button disabled={end} onClick={() => slide(1)} aria-label={'Next ' + label}>
                                <ChevronRight size={18} />
                            </button>
                        </div>
                    )}
                </div>
            </div>
            <div ref={row} onScroll={check} className="strip" data-shelf={id}>
                {children}
            </div>
        </section>
    )
}

export function SeriesTile({
    group,
    open,
    showKind = false,
}: {
    group: Series
    open: (group: Series) => void
    showKind?: boolean
}) {
    const { name, kind, members } = group
    const first = members[0]
    const stack = kind === 'book'
    const covers = stack ? members.slice(0, 3).reverse() : [first]
    const info =
        showKind && kind !== 'book'
            ? kind === 'magazine'
                ? 'Magazine'
                : 'Comic'
            : stack
              ? first.author
              : kind === 'magazine'
                ? byline(first)
                : first.number
                  ? '#' + first.number
                  : first.year
    return (
        <article className="tile series-tile">
            <button className="tile-body" onClick={() => open(group)}>
                <strong title={name}>{name}</strong>
                <span className={'art' + (stack ? ' stack stack-' + covers.length : '')}>
                    {covers.map((b) => (
                        <Cover key={b.id} book={b} />
                    ))}
                    <span className="badges">
                        <span className="group-count">
                            <Layers size={14} />
                            {seriesCount(group)}
                        </span>
                        {members.every(finished) && (
                            <span className="done">
                                <Check size={14} strokeWidth={3} />
                                <span className="visually-hidden">Finished</span>
                            </span>
                        )}
                    </span>
                </span>
                <span className="line">
                    <span>{info || (stack ? 'Book series' : 'Comic')}</span>
                </span>
            </button>
        </article>
    )
}
