import { useEffect, useMemo, useRef, useState } from 'react'
import { ArrowUpRight, Download, FileUp, LoaderCircle } from 'lucide-react'
import type { useLibrary } from '../library'
import type { DisplayControl } from '../display'
import { remember, preference } from '../preferences'
import { Metadata } from './Metadata'
import { api, Choices, Switch } from './shared'
import {
    csvImport,
    exportRows,
    labels,
    matchBooks,
    profileNumber,
    saveCSV,
    type Preview,
} from './shelves'

export function Goodreads({
    store,
    display,
    change,
}: DisplayControl & { store: ReturnType<typeof useLibrary> }) {
    const items = store.data?.items || []
    const count = items.filter((b) => b.goodreads).length
    const offline = store.status === 'offline'
    const [mode, setMode] = useState<'file' | 'public'>('file')
    const [profile, setProfile] = useState(() => preference('goodreadsProfile') || '')
    const [preview, setPreview] = useState<Preview>()
    const [checked, check] = useState<Set<string>>(new Set())
    const [error, setError] = useState('')
    const [success, notify] = useState('')
    const [busy, setBusy] = useState(false)
    const pending = useRef<AbortController | undefined>(undefined)
    const input = useRef<HTMLInputElement>(null)
    const { rows, skipped } = useMemo(() => exportRows(items), [items])
    const review = useMemo(
        () => (preview ? matchBooks(items, preview.books) : undefined),
        [items, preview],
    )
    const selected = review?.changes.filter((m) => checked.has(m.book.id)) || []
    useEffect(() => () => pending.current?.abort(), [])

    function clear() {
        setPreview(undefined)
        check(new Set())
        setError('')
        notify('')
    }
    async function prepare(file?: File) {
        if (pending.current) return
        const request = (pending.current = new AbortController())
        const timer = setTimeout(() => request.abort('timeout'), 50000)
        clear()
        setBusy(true)
        try {
            const id = profileNumber(profile)
            const result = file
                ? await csvImport(file)
                : await api<Preview>('goodreads/preview', 'POST', { profile: id }, request.signal)
            if (request.signal.aborted) return
            if (!file) {
                remember('goodreadsProfile', String(id))
                setProfile(String(id))
            }
            setPreview(result)
            check(
                new Set(
                    matchBooks(items, result.books)
                        .changes.slice(0, 2500)
                        .map((c) => c.book.id),
                ),
            )
        } catch (e) {
            if (!request.signal.aborted || request.signal.reason === 'timeout')
                setError(
                    file && e instanceof Error
                        ? e.message
                        : 'Could not read the public shelves. Check the profile or use a Goodreads CSV export.',
                )
        } finally {
            clearTimeout(timer)
            pending.current = undefined
            setBusy(false)
        }
    }
    async function apply() {
        if (!selected.length || pending.current || offline) return
        const request = (pending.current = new AbortController())
        setBusy(true)
        setError('')
        try {
            const result = await api<{ applied: number }>('goodreads/import', 'POST', {
                changes: selected.map((m) => ({ id: m.book.id, shelf: m.shelf })),
            })
            await store.sync()
            if (request.signal.aborted) return
            clear()
            notify(
                result.applied
                    ? 'Imported ' + result.applied + (result.applied === 1 ? ' book.' : ' books.')
                    : 'Your shelves are already up to date.',
            )
        } catch {
            setError('Could not confirm this import. Refresh your library and preview the file again.')
        } finally {
            pending.current = undefined
            setBusy(false)
        }
    }

    return (
        <>
            <section className="setting-card">
                <h3>
                    {count.toLocaleString()} matched {count === 1 ? 'book' : 'books'}
                </h3>
                <p>
                    Quilt checks public Goodreads pages by book ID or ISBN when you open a book. Results
                    are saved for seven days.
                </p>
                <Switch
                    title="Show Goodreads links"
                    description="On book detail pages on this device."
                    checked={display.goodreads}
                    onChange={(goodreads) => change({ goodreads })}
                />
            </section>
            <Metadata source="goodreads" store={store} />
            <section className="setting-card">
                <h3>Import shelves</h3>
                <p>
                    Bring over Want to read, Reading and Finished. Review the matches first. Quilt keeps
                    your existing reading progress and never removes books.
                </p>
                {success && (
                    <p className="success" role="status">
                        {success}
                    </p>
                )}
                {!preview ? (
                    <>
                        <Choices
                            name="Import from"
                            value={mode}
                            change={(m) => {
                                if (!busy) {
                                    clear()
                                    setMode(m)
                                }
                            }}
                            choices={[
                                ['file', 'CSV file'],
                                ['public', 'Public profile'],
                            ]}
                        />
                        {mode === 'file' ? (
                            <>
                                <p>
                                    Choose your{' '}
                                    <a
                                        className="text-link"
                                        href="https://www.goodreads.com/review/import"
                                        target="_blank"
                                        rel="noreferrer"
                                    >
                                        Goodreads export <ArrowUpRight size={14} />
                                    </a>
                                    . The file stays on this device. Only confirmed shelf changes go to
                                    Quilt.
                                </p>
                                <input
                                    ref={input}
                                    hidden
                                    type="file"
                                    accept=".csv,text/csv"
                                    aria-label="Goodreads CSV"
                                    onChange={(e) => {
                                        const file = e.target.files?.[0]
                                        if (file) void prepare(file)
                                        e.target.value = ''
                                    }}
                                />
                                <button
                                    disabled={busy}
                                    className="secondary"
                                    onClick={() => input.current?.click()}
                                >
                                    {busy ? (
                                        <LoaderCircle className="rotate" size={16} />
                                    ) : (
                                        <FileUp size={16} />
                                    )}{' '}
                                    Choose CSV
                                </button>
                            </>
                        ) : (
                            <form
                                onSubmit={(e) => {
                                    e.preventDefault()
                                    void prepare()
                                }}
                            >
                                <label>
                                    Goodreads profile URL or ID
                                    <input
                                        spellCheck={false}
                                        autoComplete="off"
                                        autoCapitalize="none"
                                        value={profile}
                                        disabled={busy}
                                        placeholder="goodreads.com/user/show/…"
                                        onChange={(e) => setProfile(e.target.value)}
                                    />
                                </label>
                                <p>
                                    Reads up to 200 books per public shelf. The profile number stays on
                                    this device between imports.
                                </p>
                                <button
                                    disabled={busy || offline || !profileNumber(profile)}
                                    className="secondary"
                                >
                                    {busy ? (
                                        <>
                                            <LoaderCircle className="rotate" size={16} /> Checking
                                            shelves…
                                        </>
                                    ) : (
                                        'Preview shelves'
                                    )}
                                </button>
                            </form>
                        )}
                    </>
                ) : (
                    review && (
                        <div className="import-preview">
                            <strong>{review.changes.length} available to import</strong>
                            <p>
                                {review.unchanged} already on your shelves · {review.skipped} unmatched
                                or duplicate
                            </p>
                            {preview.incomplete.length > 0 && (
                                <p className="warning">
                                    Partial results for{' '}
                                    {preview.incomplete.map((s) => labels[s]).join(', ')}. Use a CSV for
                                    the full list.
                                </p>
                            )}
                            {review.changes.length > 2500 && <p>Import up to 2,500 books at a time.</p>}
                            {review.changes.length > 0 && (
                                <>
                                    <button
                                        className="text-link"
                                        disabled={busy}
                                        onClick={() =>
                                            check(
                                                new Set(
                                                    selected.length
                                                        ? []
                                                        : review.changes
                                                              .slice(0, 2500)
                                                              .map((c) => c.book.id),
                                                ),
                                            )
                                        }
                                    >
                                        {selected.length ? 'Clear selection' : 'Select all'}
                                    </button>
                                    <div className="match-list">
                                        {review.changes.map(({ book, shelf }) => (
                                            <label key={book.id}>
                                                <input
                                                    type="checkbox"
                                                    checked={checked.has(book.id)}
                                                    disabled={
                                                        busy ||
                                                        (!checked.has(book.id) &&
                                                            selected.length >= 2500)
                                                    }
                                                    onChange={(e) => {
                                                        const next = new Set(checked)
                                                        if (e.target.checked) next.add(book.id)
                                                        else next.delete(book.id)
                                                        check(next)
                                                    }}
                                                />
                                                <span>
                                                    {book.title}
                                                    <small>{book.author}</small>
                                                </span>
                                                <small>{labels[shelf]}</small>
                                            </label>
                                        ))}
                                    </div>
                                </>
                            )}
                            <div className="form-actions">
                                <button className="secondary" disabled={busy} onClick={clear}>
                                    {review.changes.length ? 'Cancel' : 'Done'}
                                </button>
                                {!!review.changes.length && (
                                    <button
                                        className="primary"
                                        disabled={offline || busy || !selected.length}
                                        onClick={apply}
                                    >
                                        Import {selected.length}{' '}
                                        {selected.length === 1 ? 'book' : 'books'}
                                    </button>
                                )}
                            </div>
                        </div>
                    )
                )}
                {offline && <p>Reconnect before importing shelves.</p>}
                {error && (
                    <p className="form-error" role="alert">
                        {error}
                    </p>
                )}
            </section>
            <section className="setting-card">
                <h3>Export shelves</h3>
                <p>
                    Download your reading shelves as a Goodreads CSV.{' '}
                    {skipped
                        ? skipped +
                          (skipped === 1 ? ' book has' : ' books have') +
                          ' no ISBN and will be skipped.'
                        : ''}{' '}
                    Notes and highlights stay private.
                </p>
                <button className="secondary" disabled={!rows.length} onClick={() => saveCSV(rows)}>
                    <Download size={16} />
                    Download CSV · {rows.length} {rows.length === 1 ? 'book' : 'books'}
                </button>
            </section>
        </>
    )
}
