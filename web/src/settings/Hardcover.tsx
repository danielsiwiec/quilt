import { useEffect, useRef, useState } from 'react'
import { ArrowUpRight, KeyRound, RefreshCw } from 'lucide-react'
import type { DisplayControl } from '../display'
import type { useLibrary } from '../library'
import { Metadata } from './Metadata'
import { api, Loading, Switch, useRequest, when } from './shared'

type Status = {
    source: 'none' | 'quilt' | 'server'
    shelf: boolean
    shelfFailed: boolean
    lastShelf: number
    auto: boolean
    lastChecked: number
    running: boolean
    failed: boolean
    canExport: boolean
    managed: boolean
    progress: boolean
    highlights: boolean
    lastExport: number
    exporting: boolean
    exportFailed: boolean
}
type Patch = Partial<Pick<Status, 'auto' | 'shelf' | 'progress' | 'highlights'>> & {
    token?: string
    removeToken?: boolean
}

export function Hardcover({
    store,
    display,
    change,
}: DisplayControl & { store: ReturnType<typeof useLibrary> }) {
    const offline = store.status === 'offline'
    const { state, set, error, setError, load } = useRequest<Status>('hardcover', offline)
    const [busy, setBusy] = useState(false)
    const [edit, show] = useState(false)
    const [remove, ask] = useState(false)
    const [confirm, request] = useState<'highlights' | 'progress'>()
    const [token, enter] = useState('')
    const waiting = useRef(false)
    const pending = useRef(false)
    const [feedback, setFeedback] = useState('')
    const sync = useRef(store.sync)
    useEffect(() => {
        sync.current = store.sync
    })
    useEffect(() => {
        if (offline || !state || busy || error) return
        if (state.running) waiting.current = true
        else if (waiting.current) {
            waiting.current = false
            void sync.current()
            if (!state.failed && !state.shelfFailed) setFeedback('Book details are up to date.')
        }
        const retrying = state.progress && state.exportFailed
        if (!state.running && !state.exporting && !retrying) return
        const timer = setTimeout(() => void load(), retrying && !state.exporting ? 10000 : 3000)
        return () => clearTimeout(timer)
    }, [state, offline, load, busy, error])
    async function save(patch: Patch | 'refresh') {
        if (offline || pending.current || !state) return
        pending.current = true
        setBusy(true)
        setError('')
        setFeedback('')
        try {
            if (patch === 'refresh') {
                await api('hardcover/refresh', 'POST')
                waiting.current = true
                set({ ...state, running: true, failed: false })
            } else {
                const options = await api<Status>('hardcover', 'PUT', patch)
                set(options)
                if (patch.shelf || patch.auto || patch.token) {
                    waiting.current = true
                    set({ ...options, running: true })
                }
                if (patch.token || patch.removeToken) {
                    show(false)
                    enter('')
                    ask(false)
                    setFeedback(patch.removeToken ? 'Hardcover key removed.' : 'Key verified and saved.')
                }
                request(undefined)
            }
        } catch (e) {
            setError(
                e instanceof Error && e.message.startsWith('Could not verify')
                    ? e.message
                    : 'Could not confirm the change. Check your connection and refresh the settings.',
            )
        } finally {
            setBusy(false)
            pending.current = false
        }
    }
    const books = (store.data?.items || []).filter((b) => b.kind === 'book')
    const linkedCount = books.filter((b) => b.hardcover).length
    const linked = state && state.source !== 'none'
    return (
        <>
            <section className="setting-card">
                <div className="section-title">
                    <h3>Book metadata</h3>
                    {state && (
                        <span className={'status-dot' + (linked ? '' : ' inactive')}>
                            {state.source === 'none'
                                ? 'Disconnected'
                                : state.source === 'server'
                                  ? 'Server key'
                                  : 'Connected'}
                        </span>
                    )}
                </div>
                <p>
                    {linkedCount} of {books.length} books matched. Quilt checks Hardcover directly and
                    skips uncertain matches.
                </p>
                <Switch
                    title="Show Hardcover links"
                    description="On book detail pages on this device."
                    checked={display.hardcover}
                    onChange={(hardcover) => change({ hardcover })}
                />
                {state && !offline && (
                    <>
                        <Switch
                            title="Refresh automatically"
                            description="Look up new books after scans and refresh book details every seven days."
                            checked={state.auto}
                            disabled={!linked || busy}
                            onChange={(auto) => save({ auto })}
                        />
                        <Switch
                            title="Import Want to read"
                            description={
                                'Add new matches hourly. Keep existing bookmarks and respect removals in Quilt.' +
                                (state.shelf && state.lastShelf
                                    ? ' Last checked ' + when(state.lastShelf) + '.'
                                    : '')
                            }
                            checked={!!state.shelf}
                            disabled={!linked || busy}
                            onChange={(shelf) => save({ shelf })}
                        />
                        {state.shelf && state.shelfFailed && (
                            <p className="warning" role="status">
                                Your shelf could not be checked. Quilt will try again after the next
                                scan.
                            </p>
                        )}
                        <div className="refresh-line">
                            <button
                                className="secondary"
                                disabled={busy || state.running || !linked}
                                onClick={() => save('refresh')}
                            >
                                <RefreshCw size={15} className={state.running ? 'rotate' : ''} />{' '}
                                {state.running ? 'Refreshing…' : 'Refresh metadata'}
                            </button>
                            {state.lastChecked > 0 && (
                                <small>Last checked {when(state.lastChecked)}</small>
                            )}
                        </div>
                        {state.failed && !state.running && (
                            <p role="status" className="warning">
                                Some book details could not be refreshed. Your saved values are safe.
                            </p>
                        )}
                        {feedback && (
                            <p className="success" role="status">
                                {feedback}
                            </p>
                        )}
                    </>
                )}
            </section>
            {state && <Metadata source="hardcover" store={store} onSave={() => void load()} />}
            {!state || offline ? (
                <Loading error={error} offline={offline} retry={load} />
            ) : (
                <>
                    <section className="setting-card">
                        <h3>Connection</h3>
                        {state.source === 'server' && <p>This key is managed by the server.</p>}
                        {state.source === 'none' && (
                            <p>Connect your account to look up books and reviews.</p>
                        )}
                        {state.source === 'quilt' && (
                            <p>
                                Your key is stored privately in Quilt. Replacing or removing it turns off
                                sharing and leaves previously shared data on Hardcover.
                            </p>
                        )}
                        {!state.managed &&
                            (edit ? (
                                <form
                                    className="inline-panel"
                                    onSubmit={(e) => {
                                        e.preventDefault()
                                        void save({ token: token.trim() })
                                    }}
                                >
                                    <label>
                                        Hardcover API key
                                        <input
                                            type="password"
                                            required
                                            autoFocus
                                            autoComplete="new-password"
                                            placeholder="Paste your key"
                                            spellCheck="false"
                                            value={token}
                                            onChange={(e) => enter(e.target.value)}
                                            maxLength={8192}
                                        />
                                    </label>
                                    <p>
                                        Get your{' '}
                                        <a
                                            className="text-link"
                                            href="https://hardcover.app/account/api"
                                            target="_blank"
                                            rel="noreferrer"
                                        >
                                            personal API key
                                            <ArrowUpRight size={14} />
                                        </a>
                                        . Connecting starts automatic book updates. Sharing stays off.
                                    </p>
                                    <div className="form-actions">
                                        <button
                                            className="secondary"
                                            type="button"
                                            disabled={busy}
                                            onClick={() => {
                                                show(false)
                                                enter('')
                                                setError('')
                                            }}
                                        >
                                            Cancel
                                        </button>
                                        <button className="primary" disabled={busy || !token.trim()}>
                                            {busy ? 'Verifying…' : 'Verify & save'}
                                        </button>
                                    </div>
                                </form>
                            ) : remove ? (
                                <div className="inline-panel">
                                    <strong>Remove your personal key?</strong>
                                    <p>
                                        Quilt will keep saved book details and stop contacting Hardcover.
                                    </p>
                                    <div className="form-actions">
                                        <button
                                            className="secondary"
                                            disabled={busy}
                                            onClick={() => ask(false)}
                                        >
                                            Cancel
                                        </button>
                                        <button
                                            className="primary danger"
                                            disabled={busy}
                                            onClick={() => save({ removeToken: true })}
                                        >
                                            Remove key
                                        </button>
                                    </div>
                                </div>
                            ) : (
                                <div className="form-actions start">
                                    <button
                                        className="secondary"
                                        disabled={busy}
                                        onClick={() => {
                                            show(true)
                                            request(undefined)
                                        }}
                                    >
                                        <KeyRound size={16} />
                                        {state.source === 'quilt' ? 'Replace key' : 'Add personal key'}
                                    </button>
                                    {state.source === 'quilt' && (
                                        <button
                                            className="text-link"
                                            disabled={busy}
                                            onClick={() => {
                                                ask(true)
                                                request(undefined)
                                            }}
                                        >
                                            Remove key
                                        </button>
                                    )}
                                </div>
                            ))}
                        {error && (
                            <div className="form-error" role="alert">
                                {error}{' '}
                                <button className="text-link" onClick={load}>
                                    Refresh settings
                                </button>
                            </div>
                        )}
                    </section>
                    <section className="setting-card">
                        <h3>Share with Hardcover</h3>
                        <Switch
                            title="Reading progress"
                            description="Sync linked books as soon as Quilt saves your position, starting at 1%."
                            checked={state.progress}
                            disabled={busy || !state.canExport || edit || remove || !!confirm}
                            onChange={(v) =>
                                v ? request('progress') : save({ progress: false, highlights: false })
                            }
                        />
                        <Switch
                            title="Private highlights"
                            description="Send highlights to your private journal as you save them. Comments stay in Quilt."
                            checked={state.highlights}
                            disabled={
                                busy ||
                                !state.progress ||
                                !state.canExport ||
                                edit ||
                                remove ||
                                !!confirm
                            }
                            onChange={(v) => (v ? request('highlights') : save({ highlights: false }))}
                        />
                        {confirm && (
                            <div className="inline-panel">
                                <strong>
                                    Share {confirm === 'progress' ? 'progress' : 'highlights'} with
                                    Hardcover?
                                </strong>
                                <p>
                                    {confirm === 'progress'
                                        ? 'This can add books to your account and update reading activity, including progress already saved in Quilt. Activity may be public under your profile settings.'
                                        : 'Your existing and future highlights from Quilt will be copied to Hardcover. Deleting a highlight here won’t delete the journal entry.'}
                                </p>
                                <div className="form-actions">
                                    <button
                                        className="secondary"
                                        disabled={busy}
                                        onClick={() => request(undefined)}
                                    >
                                        Cancel
                                    </button>
                                    <button
                                        className="primary"
                                        disabled={busy}
                                        onClick={() => save({ [confirm]: true })}
                                    >
                                        Enable sharing
                                    </button>
                                </div>
                            </div>
                        )}
                        {state.progress && (
                            <p role="status">
                                {state.exporting
                                    ? 'Syncing…'
                                    : state.exportFailed
                                      ? 'Last sync failed. Quilt will try again.'
                                      : state.lastExport
                                        ? 'Last sync ' + when(state.lastExport)
                                        : 'Ready to sync when you read.'}
                            </p>
                        )}
                    </section>
                </>
            )}
        </>
    )
}
