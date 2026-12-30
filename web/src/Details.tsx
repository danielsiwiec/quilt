import { useEffect, useRef, useState, type ReactNode } from 'react'
import {
    ArrowUpRight,
    Bookmark,
    BookOpen,
    CheckCircle2,
    CircleArrowDown,
    CircleCheck,
    CloudOff,
    Download,
    Highlighter,
    CircleStop,
    Pencil,
    RotateCcw,
    Send,
    Trash2,
    X,
} from 'lucide-react'
import { Cover, OfflineUntil, Rating, Tile, type Actions } from './Shelves'
import type { Item, Note } from './types'
import { byTitle, finished, pct, reading } from './books'
import { coverURL, type useLibrary } from './library'
import { Community } from './Community'
import { memberOrder } from './series'

type Store = ReturnType<typeof useLibrary>
export function Dialog({
    close,
    children,
    className,
    label,
}: {
    close: () => void
    children: ReactNode
    className: string
    label?: string
}) {
    const ref = useRef<HTMLDialogElement>(null)
    useEffect(() => {
        const el = ref.current!
        el.showModal()
        return () => el.close()
    }, [])
    return (
        <dialog
            ref={ref}
            className={className}
            aria-label={label}
            onClick={(e) => {
                if (e.target === ref.current) close()
            }}
            onCancel={(e) => {
                e.preventDefault()
                close()
            }}
        >
            <div className="dialog-content">
                <button className="icon close" aria-label="Close" onClick={close}>
                    <X size={20} />
                </button>
                {children}
            </div>
        </dialog>
    )
}

export function Highlight({
    note: n,
    b,
    store,
    at,
}: {
    note: Note
    b: Item
    store: Store
    at: (n: Note) => void
}) {
    const [edit, setEdit] = useState(false)
    const [comment, setComment] = useState(n.comment)
    const [remove, setRemove] = useState(false)
    return (
        <article className="highlight">
            <button onClick={() => at(n)} className="note-jump">
                <Cover book={b} />
                <span>
                    <strong>{b.title}</strong>
                    <small>
                        {b.format === 'epub' ? 'Section' : 'Page'} {n.page} ·{' '}
                        {new Date(n.updated * 1000).toLocaleDateString()}
                    </small>
                </span>
                <ArrowUpRight size={18} />
            </button>
            {n.text && <blockquote>{n.text}</blockquote>}
            {edit ? (
                <form
                    onSubmit={(e) => {
                        e.preventDefault()
                        void store.update({
                            type: 'notes',
                            id: n.id,
                            body: {
                                ...n,
                                comment: comment.trim(),
                                updated: Math.floor(Date.now() / 1000),
                            },
                        })
                        setEdit(false)
                    }}
                >
                    <textarea
                        aria-label="Note"
                        value={comment}
                        onChange={(e) => setComment(e.target.value)}
                        autoFocus
                        maxLength={16000}
                    />
                    <div className="tools">
                        <button className="primary" disabled={!n.text && !comment.trim()}>
                            Save note
                        </button>
                        <button
                            type="button"
                            onClick={() => {
                                setEdit(false)
                                setComment(n.comment)
                            }}
                        >
                            Cancel
                        </button>
                    </div>
                </form>
            ) : (
                <>
                    {n.comment && <p>{n.comment}</p>}
                    <div className="tools">
                        {remove ? (
                            <>
                                <button
                                    className="danger"
                                    onClick={() => void store.update({ type: 'notes', id: n.id })}
                                >
                                    Delete highlight
                                </button>
                                <button onClick={() => setRemove(false)}>Cancel</button>
                            </>
                        ) : (
                            <>
                                <button onClick={() => setEdit(true)}>
                                    <Pencil size={14} />
                                    {n.comment ? 'Edit note' : 'Add note'}
                                </button>
                                <button onClick={() => setRemove(true)} aria-label="Delete">
                                    <Trash2 size={15} />
                                </button>
                            </>
                        )}
                    </div>
                </>
            )}
        </article>
    )
}

interface Props {
    book: Item
    items: Item[]
    store: Store
    actions: Actions
    close: () => void
    send: () => void
    go: (view: string, filter?: string, kind?: string) => void
    at: (note: Note) => void
}
export function Details({ book: b, items, store, actions: a, go, close, at, send }: Props) {
    const [expanded, setExpanded] = useState(false)
    const { notes } = store.data!
    const marked = notes.filter((n) => n.itemId === b.id).sort((a, b) => a.page - b.page)
    const series = b.series
        ? items
              .filter((i) => i.kind === b.kind && i.series === b.series && i.id !== b.id)
              .sort(memberOrder(b.kind))
        : []
    const author = b.author.split(', ')[0]
    const related = series.length
        ? series
        : author
          ? items.filter((i) => i.id !== b.id && i.author.split(', ').includes(author)).sort(byTitle)
          : []
    const busy = store.saving[b.id]
    const saved = store.isSaved(b)
    const expires = store.cachedUntil(b)
    const offline = store.status === 'offline'
    const unavailable = offline && !store.onDevice(b)
    function mark(done: boolean) {
        void store.update({
            type: 'progress',
            id: b.id,
            body: {
                page: done ? b.pages : 0,
                fraction: done ? 1 : 0,
                updated: Math.floor(Date.now() / 1000),
            },
        })
        store.message(done ? 'Marked as finished' : 'Marked as unread', b.id)
    }
    return (
        <Dialog close={close} className="details" label={b.title}>
            <div className="detail-halo" style={{ backgroundImage: 'url("' + coverURL(b) + '")' }} />
            <div className="detail-top">
                <Cover book={b} />
                <div className="detail-info">
                    {b.series && (
                        <button className="series-link" onClick={() => go('series', b.series, b.kind)}>
                            {b.series}
                            {b.number ? ' · #' + b.number : ''} <ArrowUpRight size={14} />
                        </button>
                    )}
                    <h1>{b.title}</h1>
                    {b.author && (
                        <button className="author-link" onClick={() => go('author', author)}>
                            {b.author}
                        </button>
                    )}
                    <div className="facts">
                        <Rating book={b} />
                        {b.rating && b.displayedSource && b.displayedSource !== 'Library' ? (
                            <small className="rating-source">{b.displayedSource}</small>
                        ) : null}
                        {b.year && <span>{b.year}</span>}
                        <span>{b.format.toUpperCase()}</span>
                        {b.pages > 0 && b.format !== 'epub' && <span>{b.pages} pages</span>}
                        <span>{(b.bytes / 1048576).toFixed(1)} MB</span>
                        {offline ? (
                            <span className="device-status" role="status">
                                <CloudOff size={14} />
                                {expires ? (
                                    <OfflineUntil expires={expires} />
                                ) : unavailable ? (
                                    'Offline · Reconnect to read'
                                ) : (
                                    'Saved offline'
                                )}
                            </span>
                        ) : (
                            expires && <OfflineUntil expires={expires} />
                        )}
                    </div>
                </div>
                <div className="detail-buttons">
                    <button className="primary" disabled={unavailable} onClick={() => a.read(b)}>
                        <BookOpen size={18} />
                        {reading(b)
                            ? 'Continue · ' + pct(b) + '%'
                            : finished(b)
                              ? 'Read again'
                              : 'Read now'}
                    </button>
                    <button
                        className={'secondary ' + (b.state.wanted ? 'active' : '')}
                        onClick={() => a.want(b)}
                        aria-pressed={b.state.wanted}
                    >
                        <Bookmark size={17} fill={b.state.wanted ? 'currentColor' : 'none'} />
                        Want to read
                    </button>
                </div>
            </div>
            <div className="options">
                {!offline && (
                    <button onClick={send}>
                        <Send />
                        Send to device
                    </button>
                )}
                <button
                    disabled={unavailable && !busy}
                    onClick={() => void store.pin(b)}
                    aria-label={busy ? 'Cancel download · ' + busy : undefined}
                    title={busy ? 'Cancel download' : undefined}
                    className={saved ? 'active' : ''}
                >
                    {busy ? <CircleStop /> : saved ? <CircleCheck /> : <CircleArrowDown />}
                    {busy || (saved ? 'Remove offline copy' : 'Save offline')}
                </button>
                {!offline && (
                    <a href={'/api/items/' + b.id + '/file'} download>
                        <Download />
                        Download
                    </a>
                )}
                {!finished(b) && (
                    <button onClick={() => mark(true)}>
                        <CheckCircle2 />
                        Mark finished
                    </button>
                )}
                {(reading(b) || finished(b)) && (
                    <button onClick={() => mark(false)}>
                        <RotateCcw />
                        Mark unread
                    </button>
                )}
            </div>
            {store.notice && (!store.noticeItem || store.noticeItem === b.id) && (
                <div className="action-status" role="status">
                    {store.notice}
                </div>
            )}
            {b.genres.length > 0 && (
                <div className="tags">
                    {b.genres.map((g) => (
                        <button key={g} onClick={() => go('genre', g)}>
                            {g}
                        </button>
                    ))}
                </div>
            )}
            {b.summary && (
                <p className="summary">
                    {expanded || b.summary.length < 420 ? b.summary : b.summary.slice(0, 420) + '… '}
                    {b.summary.length >= 420 && (
                        <button onClick={() => setExpanded(!expanded)}>
                            {expanded ? ' Less' : 'More'}
                        </button>
                    )}
                </p>
            )}
            {!offline && (b.hardcover || b.goodreads) && (
                <div className="book-links">
                    {b.hardcover && (
                        <a
                            className="external"
                            href={'https://hardcover.app/books/' + encodeURIComponent(b.hardcover)}
                            target="_blank"
                            rel="noreferrer"
                        >
                            View on Hardcover <ArrowUpRight size={16} />
                        </a>
                    )}
                    {b.goodreads && (
                        <a
                            className="external"
                            href={'https://www.goodreads.com/book/show/' + b.goodreads}
                            target="_blank"
                            rel="noreferrer"
                        >
                            View on Goodreads <ArrowUpRight size={16} />
                        </a>
                    )}
                </div>
            )}
            {b.kind === 'book' && <Community key={b.id} id={b.id} store={store} />}
            {related.length > 0 && (
                <section className="related">
                    <button
                        className="series-link"
                        onClick={() =>
                            series.length ? go('series', b.series, b.kind) : go('author', author)
                        }
                    >
                        {series.length
                            ? b.kind !== 'book'
                                ? 'Other issues'
                                : 'More in ' + b.series
                            : 'More by ' + author}{' '}
                        <ArrowUpRight size={16} />
                    </button>
                    <div className="strip">
                        {related.slice(0, 12).map((i) => (
                            <Tile book={i} actions={a} key={i.id} />
                        ))}
                    </div>
                </section>
            )}
            {marked.length > 0 && (
                <div className="note-list">
                    <h2>
                        <Highlighter size={18} /> Highlights · {marked.length}
                    </h2>
                    {marked.map((n) => (
                        <Highlight key={n.id} note={n} b={b} store={store} at={at} />
                    ))}
                </div>
            )}
        </Dialog>
    )
}
