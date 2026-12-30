import { useEffect, useState } from 'react'
import { Search as SearchIcon } from 'lucide-react'
import type { Chapter, Position, Search } from './view'

interface Props {
    search: Search
    jump: (target: Position) => void
    term: string
    change: (term: string) => void
}

export default function Find({ search, jump, term, change }: Props) {
    const [results, setResults] = useState<Chapter[]>([])
    const [status, setStatus] = useState('')
    const query = term.trim()

    useEffect(() => {
        setResults([])
        setStatus('')
        if (!query) return
        const stop = new AbortController()
        const timer = setTimeout(async () => {
            let count = 0
            setStatus('Searching…')
            try {
                await search(query, stop.signal, (hits) => {
                    if (stop.signal.aborted) return
                    const more = hits.slice(0, 120 - count)
                    count += more.length
                    setResults((previous) => [...previous, ...more])
                    if (count >= 120) {
                        stop.abort()
                        setStatus('First 120 matches')
                    }
                })
                if (!stop.signal.aborted)
                    setStatus(count ? count + (count === 1 ? ' match' : ' matches') : 'No matches')
            } catch {
                if (!stop.signal.aborted) setStatus('Unable to search the entire file.')
            }
        }, 250)
        return () => {
            clearTimeout(timer)
            stop.abort()
        }
    }, [query, search])

    return (
        <>
            <label className="kr-row">
                <SearchIcon size={18} />
                <input
                    type="search"
                    aria-label="Find text"
                    placeholder="Find text…"
                    value={term}
                    autoFocus
                    onChange={(e) => change(e.target.value)}
                />
            </label>
            <small role="status">{status}</small>
            {results.map(({ label, position }, i) => {
                const index = label.toLowerCase().indexOf(query.toLowerCase())
                return (
                    <button className="kr-chapter" key={i} onClick={() => jump(position)}>
                        <span>
                            {index < 0 ? (
                                label
                            ) : (
                                <>
                                    {label.slice(0, index)}
                                    <mark>{label.slice(index, index + query.length)}</mark>
                                    {label.slice(index + query.length)}
                                </>
                            )}
                        </span>
                        {position.page}
                    </button>
                )
            })}
        </>
    )
}
