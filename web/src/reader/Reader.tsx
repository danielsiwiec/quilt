import { lazy, Suspense, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import {
    ArrowLeft,
    ChevronLeft,
    ChevronRight,
    CloudOff,
    Highlighter,
    List,
    Maximize2,
    Minimize2,
    Minus,
    NotebookPen,
    Plus,
    Search,
    Type,
    X,
    Scan,
} from 'lucide-react'
import type { Item, Note, Progress } from '../types'
import { clamp, now, type Navigation, type Position, type Selection, type ViewProps } from './view'
import Find from './Find'
import { Choices } from '../settings/shared'
import { fitOptions, fontOptions, spaceOptions, useAppearance, preference } from '../preferences'
import './reader.css'

const Epub = lazy(() => import('./Epub'))
const Pages = lazy(() => import('./Pages'))

interface Props {
    item: Item
    offline: boolean
    notes: Note[]
    start?: Position
    resume: (item: Item, signal: AbortSignal) => Promise<Progress>
    onProgress: (progress: Progress) => void
    onNote: (note: Note) => void
    onClose: () => void
}

type Panel = 'find' | 'contents' | 'notes' | 'style' | 'compose'

function Reader({ item, offline, notes, onProgress, onNote, onClose, start, resume }: Props) {
    const epub = item.format === 'epub'
    const View = epub ? Epub : Pages
    const [initial, setInitial] = useState(start)
    const [where, setWhere] = useState<Position>(
        () => start ?? { page: Math.max(1, item.state.progress.page) },
    )
    // Read once per opening. A later background sync must never jump an
    // active reader to another page. An explicit highlight always wins.
    useEffect(() => {
        if (start) return
        const abort = new AbortController()
        void resume(item, abort.signal).then((progress) => {
            if (abort.signal.aborted) return
            const position =
                progress.fraction >= 1 ? { page: 1 } : { ...progress, page: Math.max(1, progress.page) }
            setInitial(position)
            setWhere(position)
        })
        return () => abort.abort()
    }, [])
    const [detail, setDetail] = useState('')
    const [nav, setNav] = useState<Navigation>()
    const [error, setError] = useState('')
    const [attempt, setAttempt] = useState(0)
    const [immersive, setImmersive] = useState(() => preference('immersive') === 'true')
    const [term, setTerm] = useState('')
    const [panel, setPanel] = useState<Panel>()
    const [selection, setSelection] = useState<Selection>()
    const [draft, setDraft] = useState<Selection>()
    const [comment, setComment] = useState('')
    const [scrub, setScrub] = useState<number>()
    const [zoom, setZoom] = useState(1)
    const { fontSize, setFontSize, theme, setTheme, font, setFont, spacing, setSpacing, fit, setFit } =
        useAppearance()
    const dialog = useRef<HTMLDialogElement>(null)
    const pending = useRef<Progress | undefined>(undefined)
    const timer = useRef<number | undefined>(undefined)
    const report = useRef(onProgress)
    useLayoutEffect(() => {
        report.current = onProgress
    })
    const unit = epub ? 'Section' : 'Page'
    const here = scrub ?? clamp(where.page, 1, nav?.total ?? 100_000)
    const inBook = useMemo(
        () => notes.filter((note) => note.itemId === item.id).sort((a, b) => a.page - b.page),
        [notes, item.id],
    )
    const total = nav?.total ?? item.pages

    function flush() {
        clearTimeout(timer.current)
        if (pending.current) {
            const progress = pending.current
            pending.current = undefined
            report.current(progress)
        }
    }
    function position(progress: Progress, label = '', persist = true) {
        setWhere(progress)
        setDetail(label)
        if (!persist) return
        pending.current = progress
        clearTimeout(timer.current)
        timer.current = window.setTimeout(flush, 400)
    }
    function close() {
        flush()
        onClose()
    }
    function toggle() {
        if (panel) return setPanel(undefined)
        setImmersive(!immersive)
        setZoom(1)
    }
    function escape() {
        if (panel) setPanel(undefined)
        else if (selection) setSelection(undefined)
        else if (immersive) toggle()
        else close()
    }
    function jump(target: Position) {
        setPanel(undefined)
        setScrub(undefined)
        setSelection(undefined)
        nav?.go(target)
    }
    function save(at: Selection, comment: string) {
        // crypto.randomUUID is unavailable on plain-HTTP home networks.
        const id = Array.from(crypto.getRandomValues(new Uint8Array(16)), (v) =>
            v.toString(16).padStart(2, '0'),
        ).join('')
        onNote({
            id,
            itemId: item.id,
            page: at.page,
            location: at.location,
            text: at.text,
            comment: comment.trim(),
            updated: now(),
        })
        setSelection(undefined)
        setDraft(undefined)
        setPanel('notes')
    }
    function compose() {
        setDraft(selection ?? { ...where, text: '' })
        setComment('')
        setPanel('compose')
    }
    function scale(value: number) {
        if (epub) setFontSize(clamp(fontSize + value, 13, 34))
        else setZoom(clamp(Math.round((zoom + value * 0.1) * 10) / 10, 0.5, 4))
    }

    useLayoutEffect(() => {
        const el = dialog.current!
        el.showModal()
        const hide = () => {
            if (document.hidden) flush()
        }
        document.addEventListener('visibilitychange', hide)
        window.addEventListener('pagehide', flush)
        return () => {
            flush()
            document.removeEventListener('visibilitychange', hide)
            window.removeEventListener('pagehide', flush)
            el.close()
        }
    }, [])
    useEffect(() => {
        function key(event: KeyboardEvent) {
            if (
                event.ctrlKey ||
                event.metaKey ||
                event.altKey ||
                panel ||
                (event.target as Element).closest('input, textarea')
            )
                return
            if (event.key === 'ArrowLeft' || (epub && event.key === 'PageUp')) nav?.turn(-1)
            else if (event.key === 'ArrowRight' || (epub && event.key === 'PageDown')) nav?.turn(1)
            else if (event.key.toLowerCase() === 'f') toggle()
            else if (event.key === '+' || event.key === '=') scale(1)
            else if (event.key === '-') scale(-1)
            else return
            event.preventDefault()
        }
        window.addEventListener('keydown', key)
        return () => window.removeEventListener('keydown', key)
    })

    const view: ViewProps = {
        item,
        notes: inBook,
        start: attempt === 0 && initial ? initial : where,
        theme,
        fit,
        fontSize,
        font,
        spacing,
        zoom,
        immersive,
        onZoom: setZoom,
        onReady: setNav,
        onPosition: position,
        onError: setError,
        onSelection: setSelection,
        onToggle: toggle,
        onEscape: escape,
    }
    const showPanel = (name: Panel) => setPanel(panel === name ? undefined : name)
    return (
        <dialog
            ref={dialog}
            aria-label={item.title}
            onCancel={(event) => {
                event.preventDefault()
                escape()
            }}
            className={`kr ${immersive ? 'kr-immersive' : ''} ${epub ? 'kr-epub kr-' + theme : ''}`}
        >
            {!immersive && (
                <header className="kr-top">
                    <button aria-label="Close reader" onClick={close}>
                        <ArrowLeft />
                    </button>
                    <div className="kr-title">
                        <strong>{item.title}</strong>
                        {offline && (
                            <span role="status">
                                <CloudOff size={13} /> Offline
                            </span>
                        )}
                    </div>
                    {nav?.search && (
                        <button
                            aria-label="Find in book"
                            aria-pressed={panel === 'find'}
                            onClick={() => showPanel('find')}
                        >
                            <Search />
                        </button>
                    )}
                    {!!nav?.chapters.length && (
                        <button
                            aria-label="Table of contents"
                            aria-pressed={panel === 'contents'}
                            onClick={() => showPanel('contents')}
                        >
                            <List />
                        </button>
                    )}
                    <button
                        aria-label="Notes and highlights"
                        aria-pressed={panel === 'notes'}
                        onClick={() => showPanel('notes')}
                    >
                        <NotebookPen />
                    </button>
                    <button
                        aria-label={epub ? 'Reading appearance' : 'Zoom'}
                        aria-pressed={panel === 'style'}
                        onClick={() => showPanel('style')}
                    >
                        {epub ? <Type /> : <Scan />}
                    </button>
                    <button
                        aria-label="Immersive mode"
                        onClick={() => {
                            setPanel(undefined)
                            setZoom(1)
                            setImmersive(true)
                        }}
                    >
                        <Maximize2 />
                    </button>
                </header>
            )}
            <div className="kr-stage">
                {!error && initial && (
                    <Suspense fallback={null}>
                        <View {...view} key={attempt} />
                    </Suspense>
                )}
                {(!nav || error) && (
                    <div className="kr-status" role="status">
                        {error ? (
                            <>
                                <p>{error}</p>
                                <button
                                    onClick={() => {
                                        setNav(undefined)
                                        setError('')
                                        setAttempt(attempt + 1)
                                    }}
                                >
                                    Retry
                                </button>
                            </>
                        ) : (
                            <>
                                <span className="kr-spin" />
                                Opening {item.format.toUpperCase()}…
                            </>
                        )}
                    </div>
                )}
            </div>
            {immersive && (
                <button className="kr-exit" aria-label="Exit immersive mode" onClick={toggle}>
                    <Minimize2 />
                </button>
            )}
            {!immersive && (
                <footer className="kr-foot">
                    <button aria-label="Previous page" disabled={!nav} onClick={() => nav?.turn(-1)}>
                        <ChevronLeft />
                    </button>
                    <input
                        type="range"
                        aria-label={unit}
                        min="1"
                        max={Math.max(total, 1)}
                        value={here}
                        disabled={!nav}
                        onChange={(event) => setScrub(event.currentTarget.valueAsNumber)}
                        onPointerUp={(event) => jump({ page: event.currentTarget.valueAsNumber })}
                        onPointerCancel={() => setScrub(undefined)}
                        onKeyUp={(event) => jump({ page: event.currentTarget.valueAsNumber })}
                    />
                    <button
                        className="kr-counter"
                        onClick={() => showPanel('contents')}
                        aria-label={`Go to ${unit.toLowerCase()}`}
                    >
                        <span>
                            {epub ? '§ ' : ''}
                            {here} / {total || '…'}
                        </span>
                        {/* Keep the footer height stable before pagination and while scrubbing. */}
                        {epub && <small>{detail && !scrub ? 'Page ' + detail : '\u00a0'}</small>}
                    </button>
                    <button aria-label="Next page" disabled={!nav} onClick={() => nav?.turn(1)}>
                        <ChevronRight />
                    </button>
                </footer>
            )}
            {selection && !panel && (
                <div className="kr-selection">
                    <button onClick={() => save(selection, '')}>
                        <Highlighter /> Highlight
                    </button>
                    <button onClick={compose}>
                        <NotebookPen /> Note
                    </button>
                    <button aria-label="Dismiss selection" onClick={() => setSelection(undefined)}>
                        <X />
                    </button>
                </div>
            )}
            {panel && (
                <>
                    <div className="kr-scrim" onClick={() => setPanel(undefined)} />
                    <aside className="kr-panel">
                        <div className="kr-row">
                            <strong>
                                {
                                    {
                                        find: 'Find in book',
                                        contents: 'Contents',
                                        notes: 'Notes and highlights',
                                        style: epub ? 'Appearance' : 'Zoom',
                                        compose: 'New note',
                                    }[panel]
                                }
                            </strong>
                            <button aria-label="Close panel" onClick={() => setPanel(undefined)}>
                                <X />
                            </button>
                        </div>
                        {panel === 'find' && nav?.search && (
                            <Find term={term} change={setTerm} search={nav.search} jump={jump} />
                        )}
                        {panel === 'style' && (
                            <>
                                <div className="kr-row kr-scale">
                                    <button aria-label="Decrease" onClick={() => scale(-1)}>
                                        <Minus />
                                    </button>
                                    <button
                                        onClick={() => {
                                            if (epub) setFontSize(19)
                                            else setZoom(1)
                                        }}
                                    >
                                        {epub ? fontSize + ' px' : Math.round(zoom * 100) + '%'}
                                    </button>
                                    <button aria-label="Increase" onClick={() => scale(1)}>
                                        <Plus />
                                    </button>
                                </div>
                                {epub && (
                                    <>
                                        <div
                                            className="kr-row kr-themes"
                                            role="group"
                                            aria-label="Page color"
                                        >
                                            {(['paper', 'sepia', 'night'] as const).map((color) => (
                                                <button
                                                    key={color}
                                                    className={'kr-' + color}
                                                    aria-pressed={color === theme}
                                                    onClick={() => setTheme(color)}
                                                >
                                                    {color}
                                                </button>
                                            ))}
                                        </div>
                                        <small>Typeface</small>
                                        <Choices
                                            name="Typeface"
                                            value={font}
                                            change={setFont}
                                            choices={fontOptions}
                                        />
                                        <small>Line spacing</small>
                                        <Choices
                                            name="Line spacing"
                                            value={spacing}
                                            change={setSpacing}
                                            choices={spaceOptions}
                                        />
                                    </>
                                )}
                                {!epub && (
                                    <>
                                        <small>Page fit</small>
                                        <Choices
                                            name="Page fit"
                                            value={fit}
                                            change={(v) => {
                                                setFit(v)
                                                setZoom(1)
                                            }}
                                            choices={fitOptions}
                                        />
                                    </>
                                )}
                            </>
                        )}
                        {panel === 'contents' && (
                            <>
                                <form
                                    className="kr-row"
                                    onSubmit={(event) => {
                                        event.preventDefault()
                                        jump({
                                            page: Number(new FormData(event.currentTarget).get('page')),
                                        })
                                    }}
                                >
                                    <label htmlFor="kr-jump">{unit}</label>
                                    <input
                                        name="page"
                                        type="number"
                                        inputMode="numeric"
                                        id="kr-jump"
                                        min="1"
                                        max={total}
                                        required
                                        defaultValue={here}
                                    />
                                    <button className="kr-action">Go</button>
                                </form>
                                {nav?.chapters.map(({ label, position, depth }, i) => (
                                    <button
                                        key={i}
                                        className="kr-chapter"
                                        style={{ paddingLeft: 8 + Math.min(depth, 5) * 14 }}
                                        aria-current={where.page === position.page}
                                        onClick={() => jump(position)}
                                    >
                                        <span>{label}</span>
                                        {position.page}
                                    </button>
                                ))}
                            </>
                        )}
                        {panel === 'notes' && (
                            <>
                                <button className="kr-action" onClick={compose}>
                                    <Plus /> Add note
                                </button>
                                {!inBook.length && (
                                    <p>Add a note here or select a passage to highlight it.</p>
                                )}
                                {inBook.map((note) => (
                                    <button className="kr-note" key={note.id} onClick={() => jump(note)}>
                                        <small>
                                            {unit} {note.page}
                                        </small>
                                        {note.text && <q>{note.text}</q>}
                                        {note.comment && <span>{note.comment}</span>}
                                    </button>
                                ))}
                            </>
                        )}
                        {panel === 'compose' && draft && (
                            <>
                                {draft.text && <q>{draft.text}</q>}
                                <textarea
                                    autoFocus
                                    aria-label="Your note"
                                    maxLength={4000}
                                    placeholder="Your note…"
                                    rows={4}
                                    value={comment}
                                    onChange={(e) => setComment(e.target.value)}
                                />
                                <button
                                    className="kr-action"
                                    disabled={!comment.trim() && !draft.text}
                                    onClick={() => save(draft, comment)}
                                >
                                    Save note
                                </button>
                            </>
                        )}
                    </aside>
                </>
            )}
        </dialog>
    )
}

export default function ReaderHost(props: Props) {
    return <Reader key={props.item.id} {...props} />
}
