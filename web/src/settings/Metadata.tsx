import { useRef, useState } from 'react'
import type { useLibrary } from '../library'
import { api, Loading, Switch, useRequest } from './shared'

type Source = 'hardcover' | 'goodreads'
type Field = 'ratings' | 'descriptions' | 'reviews' | 'genres' | 'series'
type Values = Partial<Record<Field, boolean>>

const fields: [Field, string, string][] = [
    ['genres', 'Genres', 'The first three tags in Hardcover’s order.'],
    ['ratings', 'Ratings', 'Average star ratings for matched books.'],
    ['descriptions', 'Book descriptions', 'Use the synopsis on the book page.'],
    ['series', 'Series and reading order', 'Fill gaps in local series names and volume numbers.'],
    ['reviews', 'Community reviews', 'Show short public review excerpts when you open a book.'],
]

export function Metadata({
    source,
    store,
    onSave,
}: {
    source: Source
    store: ReturnType<typeof useLibrary>
    onSave?: () => void
}) {
    const offline = store.status === 'offline'
    const path = 'metadata/' + source
    const { state, set, load, error, setError } = useRequest<Values>(path, offline)
    const [busy, setBusy] = useState(false)
    const sending = useRef(false)
    if (offline) return null
    if (!state) return <Loading offline={false} error={error} retry={load} />
    async function update(field: Field, value: boolean) {
        if (sending.current) return
        sending.current = true
        setBusy(true)
        setError('')
        try {
            set(await api<Values>(path, 'PUT', { [field]: value }))
            onSave?.()
            await store.sync()
        } catch {
            setError('Could not confirm this change. Refresh the settings to check it.')
        } finally {
            sending.current = false
            setBusy(false)
        }
    }
    const name = source === 'hardcover' ? 'Hardcover' : 'Goodreads'
    return (
        <section className="setting-card" aria-label={'Import from ' + name}>
            <h3>Import from {name}</h3>
            <p>Applies to every device. Turning a field off hides its saved values and stops updates.</p>
            {fields.map(
                ([key, title, hint]) =>
                    typeof state[key] === 'boolean' && (
                        <Switch
                            key={key}
                            title={title}
                            description={
                                key === 'descriptions' && source === 'goodreads'
                                    ? 'Use the synopsis when Hardcover has none.'
                                    : hint
                            }
                            checked={!!state[key]}
                            disabled={busy}
                            onChange={(value) => void update(key, value)}
                        />
                    ),
            )}
            {error && (
                <div role="alert" className="form-error">
                    {error}{' '}
                    <button className="text-link" onClick={load}>
                        Refresh settings
                    </button>
                </div>
            )}
        </section>
    )
}
