import { useEffect, useRef, useState } from 'react'
import { ChevronDown, MessageSquareQuote, Star } from 'lucide-react'
import type { useLibrary } from './library'

const services = { hardcover: 'Hardcover', goodreads: 'Goodreads' }
type Source = keyof typeof services
type Reviews = {
    source: Source
    count?: number
    unavailable?: boolean
    reviews?: { author: string; stars?: number; text: string }[]
}

export function Community({ id, store }: { id: string; store: ReturnType<typeof useLibrary> }) {
    const [sources, setSources] = useState<Reviews[]>([])
    const [source, select] = useState<Source>()
    const online = store.status === 'ready'
    const sync = useRef(store.sync)
    useEffect(() => {
        sync.current = store.sync
    })
    useEffect(() => {
        if (!online) return
        const stop = new AbortController()
        const timeout = setTimeout(() => stop.abort(), 17000)
        // Reviews are optional. Neither the dialog nor reading waits for them.
        void fetch('/api/items/' + id + '/community', { signal: stop.signal, cache: 'no-store' })
            .then(async (r) => {
                if (!r.ok) return
                const data: { sources: Reviews[]; updated: boolean } = await r.json()
                if (stop.signal.aborted || !Array.isArray(data.sources)) return
                setSources(data.sources)
                if (data.updated) void sync.current()
            })
            .catch(() => {})
            .finally(() => clearTimeout(timeout))
        return () => {
            clearTimeout(timeout)
            stop.abort()
        }
    }, [id, online])

    const current =
        sources.find((s) => s.source === source) || sources.find((s) => s.reviews?.length) || sources[0]
    if (!current) return null
    return (
        <details className="community">
            <summary>
                <MessageSquareQuote size={18} />
                Community reviews
                <ChevronDown size={18} />
            </summary>
            <div role="group" aria-label="Review source" className="review-sources">
                {sources.map((s) => (
                    <button key={s.source} aria-pressed={s === current} onClick={() => select(s.source)}>
                        {services[s.source]} {s.count ? <span>{s.count.toLocaleString()}</span> : null}
                    </button>
                ))}
            </div>
            {current.unavailable && (
                <p className="review-message" role="status">
                    {current.reviews?.length ? 'Showing saved reviews. ' : ''}
                    {services[current.source]} is temporarily unavailable.
                </p>
            )}
            {!current.unavailable && !current.reviews?.length && (
                <p className="review-message">No public excerpts available for this book.</p>
            )}
            {current.reviews?.map((review, i) => (
                <article key={i} className="community-review">
                    <header>
                        <strong>{review.author}</strong>
                        {!!review.stars && (
                            <span aria-label={review.stars + ' out of 5 stars'}>
                                <Star size={14} fill="currentColor" aria-hidden="true" /> {review.stars}
                            </span>
                        )}
                    </header>
                    <p>{review.text}</p>
                </article>
            ))}
        </details>
    )
}
