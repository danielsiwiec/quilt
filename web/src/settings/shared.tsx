import { Check, Copy, LoaderCircle } from 'lucide-react'
import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react'

export async function api<T>(
    path: string,
    method = 'GET',
    data?: unknown,
    signal?: AbortSignal,
): Promise<T> {
    const r = await fetch('/api/settings/' + path, {
        method,
        cache: 'no-store',
        headers: data !== undefined ? { 'Content-Type': 'application/json' } : {},
        body: data === undefined ? undefined : JSON.stringify(data),
        signal: signal || AbortSignal.timeout(50000),
    })
    if (!r.ok) {
        const msg = (await r.text()).trim()
        throw Error(
            r.status < 500 && msg && msg.length < 180
                ? msg
                : 'The server could not complete this request. Try again.',
        )
    }
    return r.status === 204 || r.status === 202 ? (undefined as T) : r.json()
}

export function useRequest<T>(path: string, offline: boolean) {
    const [state, set] = useState<T>()
    const [error, setError] = useState('')
    const current = useRef<AbortController | undefined>(undefined)
    const load = useCallback(async () => {
        current.current?.abort()
        if (offline) return
        const abort = (current.current = new AbortController())
        const timeout = setTimeout(() => abort.abort('timeout'), 12000)
        try {
            const value = await api<T>(path, 'GET', undefined, abort.signal)
            if (!abort.signal.aborted) {
                set(value)
                setError('')
            }
        } catch {
            if (!abort.signal.aborted || abort.signal.reason === 'timeout')
                setError('Could not load these settings.')
        } finally {
            clearTimeout(timeout)
        }
    }, [path, offline])
    useEffect(() => {
        void load()
        return () => current.current?.abort()
    }, [load])
    return { state, set, load, error, setError }
}
export function Loading({
    offline,
    error,
    retry,
}: {
    offline: boolean
    error: string
    retry: () => void
}) {
    return (
        <section className="setting-card load-card">
            {offline ? (
                <p>Reconnect to manage these settings.</p>
            ) : error ? (
                <>
                    <p role="alert">{error}</p>
                    <button className="secondary" onClick={retry}>
                        Try again
                    </button>
                </>
            ) : (
                <span role="status">
                    <LoaderCircle className="rotate" size={18} /> Loading…
                </span>
            )}
        </section>
    )
}
export function Row({
    title,
    description,
    children,
}: {
    title: string
    description?: ReactNode
    children: ReactNode
}) {
    return (
        <div className="control-row">
            <div>
                <strong>{title}</strong>
                {description && <p>{description}</p>}
            </div>
            {children}
        </div>
    )
}
export function Switch({
    title,
    description,
    checked,
    onChange,
    disabled,
}: {
    title: string
    description?: ReactNode
    checked: boolean
    onChange: (value: boolean) => void
    disabled?: boolean
}) {
    return (
        <Row title={title} description={description}>
            <button
                type="button"
                role="switch"
                aria-label={title}
                aria-checked={checked}
                className="setting-switch"
                disabled={disabled}
                onClick={() => onChange(!checked)}
            >
                <span />
            </button>
        </Row>
    )
}
export function Choices<T extends string>({
    name,
    value,
    choices,
    change,
}: {
    name: string
    value: T
    choices: readonly (readonly [T, string])[]
    change: (v: T) => void
}) {
    return (
        <div role="group" aria-label={name} className="segmented">
            {choices.map(([id, label]) => (
                <button type="button" key={id} aria-pressed={id === value} onClick={() => change(id)}>
                    {label}
                </button>
            ))}
        </div>
    )
}
export function CopyValue({ value, label }: { value: string; label: string }) {
    const [copied, setCopied] = useState(false)
    const [manual, setManual] = useState(false)
    const field = useRef<HTMLInputElement>(null)
    return (
        <>
            <div className="copy-value">
                <input
                    aria-label={label}
                    ref={field}
                    readOnly
                    spellCheck={false}
                    value={value}
                    onFocus={(e) => e.currentTarget.select()}
                />
                <button
                    className="secondary"
                    onClick={async () => {
                        try {
                            await navigator.clipboard.writeText(value)
                            setCopied(true)
                        } catch {
                            field.current?.select()
                            setManual(true)
                        }
                    }}
                >
                    {copied ? <Check size={16} /> : <Copy size={16} />}
                    {copied ? 'Copied' : 'Copy'}
                </button>
            </div>
            {manual && <p role="status">Select the value and choose Copy on your device.</p>}
        </>
    )
}
export const when = (stamp: number) =>
    new Date(stamp * 1000).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })
