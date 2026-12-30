import { useEffect, useRef, useState } from 'react'
import { ArrowRight, Check, Copy, Plus, Unplug } from 'lucide-react'

type ReaderLink = { id: string; name: string; created: number; imported?: boolean }
type Links = { enabled: boolean; readers?: ReaderLink[]; publicOrigin?: string }

function useReaderLinks(offline: boolean) {
    const [links, setLinks] = useState<Links>()
    const [error, setError] = useState('')
    const [version, refresh] = useState(0)
    useEffect(() => {
        if (offline) return
        const abort = new AbortController()
        const timer = setTimeout(() => abort.abort('timeout'), 10000)
        setError('')
        void fetch('/api/readers', {
            cache: 'no-store',
            signal: abort.signal,
        })
            .then(async (res) => {
                if (!res.ok) throw Error()
                const data: Links = await res.json()
                if (!abort.signal.aborted) setLinks(data)
            })
            .catch(() => {
                if (!abort.signal.aborted || abort.signal.reason === 'timeout')
                    setError('Could not load connected readers.')
            })
            .finally(() => clearTimeout(timer))
        return () => {
            clearTimeout(timer)
            abort.abort()
        }
    }, [version, offline])

    function retry() {
        setLinks(undefined)
        refresh((v) => v + 1)
    }
    return { links, setLinks, error, setError, retry }
}

export function ReaderSetup({ manage }: { manage: () => void }) {
    return (
        <>
            <section className="setting-card">
                <h3>Connect a reader</h3>
                <p>
                    One private address gives your device access to both the catalog and progress sync.
                    Previously paired readers can keep their existing address.
                </p>
                <p>
                    For a new device, open API keys, choose <strong>Connect reader</strong> and name your
                    device. Copy the address when it appears. You can only see it once.
                </p>
                <button className="primary" onClick={manage}>
                    Manage reader keys <ArrowRight size={16} />
                </button>
            </section>
            <section className="setting-card">
                <h3>Browse with OPDS</h3>
                <p>
                    Add the address as a new OPDS catalog in your reading app. Open the catalog to browse
                    your shelves and download books.
                </p>
            </section>
            <section className="setting-card">
                <h3>Sync progress with KOReader</h3>
                <ol>
                    <li>
                        Open <strong>Progress sync → Custom sync server</strong> and paste the same
                        address.
                    </li>
                    <li>
                        If prompted, enter any non-empty username and password. The address contains the
                        key.
                    </li>
                    <li>
                        Choose <strong>Binary</strong> document matching so the same file syncs across
                        devices.
                    </li>
                </ol>
            </section>
        </>
    )
}

export function ReaderKeys({ offline, setup }: { offline: boolean; setup: () => void }) {
    const { links, setLinks, error, setError, retry } = useReaderLinks(offline)
    const [adding, setAdding] = useState(false)
    const [name, setName] = useState('')
    const [active, setActive] = useState<{ reader: ReaderLink; url: string }>()
    const [reveal, show] = useState(false)
    const [copied, setCopied] = useState(false)
    const [selectedId, select] = useState<string>()
    const removing = links?.readers?.find((reader) => reader.id === selectedId)
    const [busy, setBusy] = useState(false)
    const pending = useRef(false)

    async function change(remove?: ReaderLink) {
        if (pending.current || offline) return
        pending.current = true
        setBusy(true)
        setError('')
        try {
            const res = await fetch('/api/readers' + (remove ? '/' + remove.id : ''), {
                method: remove ? 'DELETE' : 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: remove ? undefined : JSON.stringify({ name: name.trim() }),
                signal: AbortSignal.timeout(15000),
            })
            if (remove && (res.ok || res.status === 404)) {
                setLinks((prev) => ({
                    enabled: true,
                    publicOrigin: prev?.publicOrigin,
                    readers: prev?.readers?.filter((r) => r.id !== remove.id),
                }))
                select(undefined)
                return
            }
            if (!res.ok) throw Error()
            const { reader, path, publicOrigin } = await res.json()
            setLinks((prev) => ({
                enabled: true,
                publicOrigin,
                readers: [reader, ...(prev?.readers || [])],
            }))
            setActive({
                reader,
                url: publicOrigin ? publicOrigin + '/' + path.split('/').at(-1) : location.origin + path,
            })
            show(false)
            setCopied(false)
            setAdding(false)
            setName('')
        } catch {
            select(undefined)
            setError('Could not confirm the change. Refresh the reader list before trying again.')
        } finally {
            pending.current = false
            setBusy(false)
        }
    }

    async function copy() {
        if (!active) return
        try {
            await navigator.clipboard.writeText(active.url)
            setCopied(true)
            setError('')
        } catch {
            show(true)
            setError('Select the reader address to copy it manually.')
        }
    }

    if (offline && !active) return null
    return (
        <section className="setting-card" aria-labelledby="reader-keys-heading">
            <div className="section-title">
                <h3 id="reader-keys-heading">Reader keys</h3>
                {links?.enabled && !active && !adding && !removing && (
                    <button className="primary" onClick={() => setAdding(true)}>
                        <Plus size={16} /> Connect reader
                    </button>
                )}
            </div>
            {active ? (
                <>
                    <strong>{active.reader.name}</strong>
                    <p>
                        Use this address for the OPDS catalog and Progress sync → Custom sync server.
                        Choose Binary document matching in KOReader.
                    </p>
                    <p>
                        Keep this link private. It grants access to all books, progress and highlights.
                        You can only copy it now.
                    </p>
                    <div className="form-actions">
                        <button className="primary" onClick={copy}>
                            {copied ? <Check size={16} /> : <Copy size={16} />}
                            {copied ? 'Copied' : 'Copy address'}
                        </button>
                        <button
                            className="secondary"
                            aria-expanded={reveal}
                            onClick={() => show(!reveal)}
                        >
                            {reveal ? 'Hide address' : 'Show address'}
                        </button>
                    </div>
                    {reveal && (
                        <textarea
                            aria-label="Reader address"
                            readOnly
                            spellCheck={false}
                            rows={4}
                            value={active.url}
                            onFocus={(e) => e.currentTarget.select()}
                        />
                    )}
                    <button
                        className="secondary"
                        onClick={() => {
                            setActive(undefined)
                            setError('')
                        }}
                    >
                        Done
                    </button>
                </>
            ) : !links ? (
                !error && <p role="status">Loading reader keys…</p>
            ) : !links.enabled ? (
                <p>Device access is off on this server.</p>
            ) : (
                <>
                    <p>
                        Each address lets a reader download books over OPDS and sync progress and
                        highlights with KOReader.{' '}
                        <button className="text-link" onClick={setup}>
                            Setup guide <ArrowRight size={14} />
                        </button>
                    </p>
                    {adding && (
                        <form
                            className="inline-panel"
                            onSubmit={(e) => {
                                e.preventDefault()
                                void change()
                            }}
                        >
                            <label>
                                Reader name
                                <input
                                    type="text"
                                    autoComplete="off"
                                    autoFocus
                                    required
                                    maxLength={60}
                                    value={name}
                                    placeholder="Kindle"
                                    disabled={busy}
                                    onChange={(e) => setName(e.target.value)}
                                />
                            </label>
                            <div className="form-actions">
                                <button
                                    className="secondary"
                                    type="button"
                                    disabled={busy}
                                    onClick={() => {
                                        setAdding(false)
                                        setName('')
                                    }}
                                >
                                    Cancel
                                </button>
                                <button
                                    className="primary"
                                    type="submit"
                                    disabled={busy || !name.trim()}
                                >
                                    Create link
                                </button>
                            </div>
                        </form>
                    )}
                    {links.readers?.map((reader) => (
                        <div key={reader.id} className="managed-entry reader-key">
                            <div>
                                <div className="reader-key-name">
                                    <strong>{reader.name}</strong>
                                    <span className="status-dot">Active</span>
                                </div>
                                <small>
                                    {reader.imported ? 'Imported' : 'Added'}{' '}
                                    {new Date(reader.created * 1000).toLocaleDateString(undefined, {
                                        dateStyle: 'medium',
                                    })}
                                </small>
                            </div>
                            {removing?.id === reader.id ? (
                                <div className="inline-panel">
                                    <strong>Disconnect {reader.name}?</strong>
                                    <p>
                                        All devices using this key will lose access to Quilt immediately.
                                        Saved progress will stay in your library.
                                    </p>
                                    <div className="form-actions">
                                        <button
                                            className="secondary"
                                            disabled={busy}
                                            onClick={() => select(undefined)}
                                        >
                                            Cancel
                                        </button>
                                        <button
                                            className="primary danger"
                                            disabled={busy}
                                            onClick={() => change(reader)}
                                        >
                                            Disconnect
                                        </button>
                                    </div>
                                </div>
                            ) : (
                                <button
                                    className="secondary"
                                    aria-label={'Disconnect ' + reader.name}
                                    disabled={busy || adding || !!removing}
                                    onClick={() => select(reader.id)}
                                >
                                    <Unplug size={16} /> Disconnect
                                </button>
                            )}
                        </div>
                    ))}
                    {!adding && !links.readers?.length && (
                        <div className="key-empty">No readers connected yet</div>
                    )}
                    <small>
                        {links.publicOrigin ? (
                            <>
                                Anyone with a reader link can use it over the internet via{' '}
                                <strong>{new URL(links.publicOrigin).host}</strong>.
                            </>
                        ) : (
                            'Reader links use your private network.'
                        )}
                    </small>
                </>
            )}
            {error && (
                <div role="alert" className="form-error">
                    {error}{' '}
                    {!active && (
                        <button className="text-link" onClick={retry}>
                            {links ? 'Refresh readers' : 'Try again'}
                        </button>
                    )}
                </div>
            )}
        </section>
    )
}
