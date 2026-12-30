import { KeyRound, Plus, Trash2 } from 'lucide-react'
import { useRef, useState } from 'react'
import { api, CopyValue, Loading, Switch, useRequest, when } from './shared'

type Key = {
    id: string
    name: string
    progress: boolean
    download: boolean
    created: number
    lastUsed: number
}

export function AccessKeys({ offline }: { offline: boolean }) {
    const { state: keys, load, set, error, setError } = useRequest<Key[]>('keys', offline)
    const [name, setName] = useState('')
    const [downloads, allowDownloads] = useState(false)
    const [progress, allowProgress] = useState(false)
    const [form, showForm] = useState(false)
    const [secret, setSecret] = useState('')
    const [removing, revoke] = useState<Key>()
    const [busy, setBusy] = useState(false)
    const pending = useRef(false)

    async function change(remove?: Key) {
        if (offline || pending.current || !keys) return
        pending.current = true
        setBusy(true)
        setError('')
        try {
            if (remove) {
                await api('keys/' + remove.id, 'DELETE')
                set(keys.filter((k) => k.id !== remove.id))
                revoke(undefined)
            } else {
                const r = await api<{ key: Key; token: string }>('keys', 'POST', {
                    name: name.trim(),
                    download: downloads,
                    progress,
                })
                set([r.key, ...keys])
                showForm(false)
                setName('')
                allowDownloads(false)
                allowProgress(false)
                setSecret(r.token)
            }
        } catch {
            setError('Could not confirm the change. Refresh the list before trying again.')
        } finally {
            setBusy(false)
            pending.current = false
        }
    }

    if (!keys || (offline && !secret)) return <Loading retry={load} offline={offline} error={error} />
    return (
        <>
            <section className="setting-card">
                <div className="section-title">
                    <h3>Personal access keys</h3>
                    {!form && !secret && !removing && (
                        <button
                            className="primary"
                            onClick={() => {
                                setError('')
                                showForm(true)
                            }}
                        >
                            <Plus size={16} />
                            New key
                        </button>
                    )}
                </div>
                <p>
                    Use a separate key for each app that connects to Quilt’s API. Personal keys can read
                    your catalog, covers and progress.
                </p>
                {error && (
                    <div className="form-error" role="alert">
                        {error}
                        <button className="text-link" onClick={load}>
                            Refresh
                        </button>
                    </div>
                )}
                {secret && (
                    <div className="inline-panel">
                        <strong>Save your key now</strong>
                        <p>
                            It will only appear once. Anyone with this key can use the permissions you
                            selected.
                        </p>
                        <CopyValue label="New API key" value={secret} />
                        <button className="primary" onClick={() => setSecret('')}>
                            Done
                        </button>
                    </div>
                )}
                {form && (
                    <form
                        className="inline-panel"
                        onSubmit={(e) => {
                            e.preventDefault()
                            void change()
                        }}
                    >
                        <label>
                            Key name
                            <input
                                autoFocus
                                autoComplete="off"
                                placeholder="Reading tracker"
                                required
                                maxLength={60}
                                value={name}
                                onChange={(e) => setName(e.target.value)}
                            />
                        </label>
                        <Switch title="Download files" checked={downloads} onChange={allowDownloads} />
                        <Switch title="Update progress" checked={progress} onChange={allowProgress} />
                        <div className="form-actions">
                            <button
                                className="secondary"
                                type="button"
                                disabled={busy}
                                onClick={() => {
                                    showForm(false)
                                    setName('')
                                    allowDownloads(false)
                                    allowProgress(false)
                                }}
                            >
                                Cancel
                            </button>
                            <button className="primary" disabled={busy || !name.trim()}>
                                Create key
                            </button>
                        </div>
                    </form>
                )}
                {!keys.length && !form && (
                    <div className="key-empty">
                        <KeyRound size={17} /> No personal access keys yet
                    </div>
                )}
                {keys.map((key) => (
                    <div key={key.id} className="managed-entry">
                        <div>
                            <strong>{key.name}</strong>
                            <p>
                                Catalog{key.download ? ' · Downloads' : ''}
                                {key.progress ? ' · Update progress' : ''}
                            </p>
                            <small>
                                {key.lastUsed
                                    ? 'Last used ' + when(key.lastUsed)
                                    : 'Created ' + when(key.created) + ' · Never used'}
                            </small>
                        </div>
                        {removing?.id === key.id ? (
                            <div className="inline-panel">
                                <strong>Revoke {key.name}?</strong>
                                <p>Apps using this key will lose access immediately.</p>
                                <div className="form-actions">
                                    <button
                                        className="secondary"
                                        disabled={busy}
                                        onClick={() => revoke(undefined)}
                                    >
                                        Cancel
                                    </button>
                                    <button
                                        className="primary danger"
                                        disabled={busy}
                                        onClick={() => change(key)}
                                    >
                                        Revoke key
                                    </button>
                                </div>
                            </div>
                        ) : (
                            <button
                                aria-label={'Revoke ' + key.name}
                                className="secondary"
                                disabled={busy || !!removing || form || !!secret}
                                onClick={() => revoke(key)}
                            >
                                <Trash2 size={15} /> Revoke
                            </button>
                        )}
                    </div>
                ))}
            </section>
            <section className="setting-card">
                <h3>Using the API</h3>
                <p>
                    Send your key in the Authorization header on your private network. Keep it out of
                    URLs. These permissions cover the versioned API. The main Quilt site still requires a
                    trusted private network.
                </p>
                <CopyValue label="API base URL" value={location.origin + '/api/v1'} />
                <code className="block-code">Authorization: Bearer YOUR_KEY</code>
                <details>
                    <summary>Available endpoints</summary>
                    <div className="endpoint-list">
                        <code>GET /library</code>
                        <code>GET /items/&#123;id&#125;</code>
                        <code>GET /items/&#123;id&#125;/cover</code>
                        <code>GET /items/&#123;id&#125;/file</code>
                        <code>GET /items/&#123;id&#125;/progress</code>
                        <code>PUT /items/&#123;id&#125;/progress</code>
                    </div>
                    <p>
                        For updates, send JSON with a one-based page and a fraction between 0 and 1. EPUB
                        pages refer to sections.
                    </p>
                    <code className="block-code">{'{"page": 12, "fraction": 0.25}'}</code>
                </details>
            </section>
        </>
    )
}
