import { useEffect, useRef, useState } from 'react'
import { CheckCircle2, ChevronDown, LoaderCircle, Mail, Send, Tablet, Plus, Trash2 } from 'lucide-react'
import { Dialog } from './Details'
import { api } from './settings/shared'
import { Cover } from './Shelves'
import { preference, remember } from './preferences'
import type { Item } from './types'

interface Device {
    id: string
    name: string
    platform: string
    addressHint: string
    editable?: boolean
}
interface Delivery {
    deviceId: string
    itemIds: string[]
    status: string
    created: number
}
interface Targets {
    configured: boolean
    sizeLimit: number
    devices: Device[]
    hidden?: Device[]
    history: Delivery[]
}

const errors: Record<string, string> = {
    offline: 'Connect to the server to send email. Nothing will be queued.',
    unavailable: 'Mail is unavailable. Check the server’s email settings.',
    invalid: 'Check your selection and try again.',
    unsupported: 'Kindle accepts EPUB and PDF files only.',
    too_large: 'The attachments exceed the email limit. Choose fewer files.',
    changed: 'The file or device has changed. Refresh the library and reopen this preview.',
    connection: 'Could not connect or sign in to the mail server. Check the server settings.',
    failed: 'The mail server could not send these files. Check the address and attachment size.',
    busy: 'Another email is being sent. Wait for it to finish.',
    recent: 'These files were just submitted. Check recent sends in Settings before trying again.',
    sending: 'This email is already being sent. Check Settings for its status.',
    unknown:
        'Delivery was not confirmed. Check recent sends in Settings and your device before retrying.',
}

export function sizeLabel(bytes: number) {
    if (bytes < 1024) return bytes + ' B'
    if (bytes < 1048576) return Math.ceil(bytes / 1024) + ' KiB'
    return +(bytes / 1048576).toFixed(1) + ' MiB'
}

function useDevices(offline: boolean) {
    const [data, setData] = useState<Targets>()
    const [error, setError] = useState('')
    const [version, refresh] = useState(0)
    const [chosen, choose] = useState(() => preference('device'))
    useEffect(() => {
        if (offline) return
        const abort = new AbortController()
        const timer = setTimeout(() => abort.abort('timeout'), 10000)
        let active = true
        setError('')
        void fetch('/api/email/devices', { cache: 'no-store', signal: abort.signal })
            .then(async (r) => {
                if (!r.ok) throw Error()
                const data: Targets = await r.json()
                if (active) setData(data)
            })
            .catch(() => {
                if (active) setError('Could not load devices. Check your connection.')
            })
            .finally(() => clearTimeout(timer))
        return () => {
            active = false
            clearTimeout(timer)
            abort.abort()
        }
    }, [offline, version])
    useEffect(() => {
        if (offline || error || !data?.history?.some((h) => h.status === 'sending')) return
        const timer = setTimeout(() => refresh((n) => n + 1), 3000)
        return () => clearTimeout(timer)
    }, [data, error, offline])
    const device = data?.devices.find((d) => d.id === chosen) || data?.devices[0]
    const message = offline
        ? errors.offline
        : error ||
          (data && !data.configured
              ? errors.unavailable
              : data && !device
                ? 'No email devices are configured. Open Settings → Recipients to add one.'
                : '')
    return { data, device, choose, message, reload: () => refresh((n) => n + 1) }
}

function Destination({
    targets,
    defaults = false,
    disabled = false,
}: {
    targets: ReturnType<typeof useDevices>
    defaults?: boolean
    disabled?: boolean
}) {
    const { data, device, choose, message, reload } = targets
    if (message)
        return (
            <p className="mail-note">
                {message} {message !== errors.offline && <button onClick={reload}>Retry</button>}
            </p>
        )
    if (!device || !data)
        return (
            <p role="status" className="mail-loading">
                <LoaderCircle className="rotate" size={17} /> Loading devices…
            </p>
        )
    return (
        <div className="destination">
            <Tablet size={22} />
            <div>
                <strong>{device.name}</strong>
                <small>
                    {device.name.toLowerCase() === device.platform.toLowerCase()
                        ? ''
                        : device.platform + ' · '}
                    {device.addressHint}
                </small>
            </div>
            {data.devices.length > 1 && (
                <>
                    <ChevronDown size={19} />
                    <select
                        value={device.id}
                        disabled={disabled}
                        aria-label={defaults ? 'Default device' : 'Send to'}
                        onChange={(e) => {
                            choose(e.target.value)
                            if (defaults) remember('device', e.target.value)
                        }}
                    >
                        {data.devices.map((d) => (
                            <option key={d.id} value={d.id}>
                                {d.name} · {d.addressHint}
                            </option>
                        ))}
                    </select>
                </>
            )}
        </div>
    )
}

export function DeviceSettings({ offline, items }: { offline: boolean; items: Item[] }) {
    const targets = useDevices(offline)
    const data = targets.data
    const [form, edit] = useState<Device>()
    const [remove, ask] = useState<Device>()
    const [error, setError] = useState('')
    const [busy, setBusy] = useState(false)
    const pending = useRef(false)
    const [address, setAddress] = useState('')
    const [feedback, notify] = useState('')
    const hidden = data?.hidden || []
    const all = [...(data?.devices || []), ...hidden]
    function start(d?: Device) {
        edit(d)
        setAddress('')
        ask(undefined)
        setError('')
        notify('')
    }
    async function change(d: Device, action: 'hide' | 'show' | 'save' | 'remove') {
        if (pending.current || offline) return
        pending.current = true
        setBusy(true)
        setError('')
        notify('')
        try {
            const path = 'recipients' + (d.id ? '/' + d.id : '')
            let selection = preference('device')
            if (action === 'save') {
                const next = await api<Device>(path, d.id ? 'PUT' : 'POST', {
                    name: d.name.trim(),
                    address: address.trim(),
                    platform: d.platform,
                })
                if (next.id !== d.id && (!data?.devices.length || targets.device?.id === d.id))
                    selection = next.id
            } else if (action === 'remove') {
                await api(path, 'DELETE')
            } else {
                await api(path + '/visibility', 'PUT', { visible: action === 'show' })
            }
            if ((action === 'hide' || action === 'remove') && selection === d.id) selection = ''
            if (selection !== preference('device')) {
                targets.choose(selection)
                remember('device', selection || '')
            }
            start()
            notify(
                action === 'save'
                    ? 'Recipient saved.'
                    : action === 'remove'
                      ? 'Recipient removed.'
                      : action === 'show'
                        ? 'Recipient restored.'
                        : 'Recipient hidden in Quilt.',
            )
            targets.reload()
        } catch (err) {
            setError(
                err instanceof Error && err.message.startsWith('This address')
                    ? err.message
                    : action === 'save'
                      ? 'Could not save the recipient. Check the name and email address.'
                      : 'Could not confirm this change. Reload the page to check your recipients.',
            )
        } finally {
            pending.current = false
            setBusy(false)
        }
    }
    return (
        <>
            <section className="setting-card">
                <h3>Send to device</h3>
                {data && data.devices.length > 1 && (
                    <p>Choose the default destination on this browser.</p>
                )}
                {data?.configured && !data.devices.length && !offline ? (
                    <p>Add a recipient or restore one below to start sending books.</p>
                ) : (
                    <Destination targets={targets} defaults />
                )}
                {data?.configured && !targets.message && (
                    <p>
                        Attachments must total less than {sizeLabel(data.sizeLimit)}.{' '}
                        {targets.device?.platform === 'Kindle' ? 'Kindle accepts EPUB and PDF.' : ''}
                    </p>
                )}
            </section>
            {!offline && data?.configured && (
                <section className="setting-card">
                    <div className="section-title">
                        <h3>Recipients</h3>
                        {!form && !remove && (
                            <button
                                className="primary"
                                disabled={busy}
                                onClick={() =>
                                    start({ id: '', name: '', platform: 'Kindle', addressHint: '' })
                                }
                            >
                                <Plus size={16} />
                                Add recipient
                            </button>
                        )}
                    </div>
                    <p>Addresses are masked after saving. Choose a recipient when you send a book.</p>
                    {feedback && (
                        <p className="success" role="status">
                            {feedback}
                        </p>
                    )}
                    {form && (
                        <form
                            className="inline-panel"
                            onSubmit={(e) => {
                                e.preventDefault()
                                void change(form, 'save')
                            }}
                        >
                            <strong>{form.id ? 'Edit recipient' : 'New recipient'}</strong>
                            <div className="field-pair">
                                <label>
                                    Name
                                    <input
                                        autoFocus
                                        required
                                        maxLength={60}
                                        placeholder="My Kindle"
                                        value={form.name}
                                        onChange={(e) => edit({ ...form, name: e.target.value })}
                                    />
                                </label>
                                <label>
                                    Device
                                    <select
                                        value={form.platform}
                                        onChange={(e) => edit({ ...form, platform: e.target.value })}
                                    >
                                        {['Kindle', 'PocketBook', 'Kobo', 'Custom'].map((p) => (
                                            <option key={p}>{p}</option>
                                        ))}
                                    </select>
                                </label>
                            </div>
                            <label>
                                Email address
                                <input
                                    type="email"
                                    autoComplete="off"
                                    autoCapitalize="none"
                                    spellCheck={false}
                                    required={!form.id}
                                    value={address}
                                    onChange={(e) => setAddress(e.target.value)}
                                    maxLength={254}
                                    placeholder={
                                        form.addressHint ||
                                        (form.platform === 'Kindle'
                                            ? 'name@kindle.com'
                                            : 'name@example.com')
                                    }
                                />
                            </label>
                            {form.id && <p>Leave the address blank to keep the current one.</p>}
                            <div className="form-actions">
                                <button
                                    className="secondary"
                                    type="button"
                                    disabled={busy}
                                    onClick={() => start()}
                                >
                                    Cancel
                                </button>
                                <button
                                    className="primary"
                                    disabled={busy || !form.name.trim() || form.name.includes('@')}
                                >
                                    Save recipient
                                </button>
                            </div>
                        </form>
                    )}
                    {error && (
                        <p role="alert" className="form-error">
                            {error}
                        </p>
                    )}
                    {all.map((d) => {
                        const hide = hidden.includes(d)
                        const disabled = !!form || !!remove || busy
                        return (
                            <div className="managed-entry" key={d.id}>
                                <div>
                                    <strong>{d.name}</strong>
                                    <p>
                                        {d.platform} · {d.addressHint}
                                    </p>
                                    <small>
                                        {hide ? 'Hidden' : d.editable ? 'Saved in Quilt' : 'Imported'}
                                        {d.id === targets.device?.id ? ' · Default' : ''}
                                    </small>
                                </div>
                                {remove?.id === d.id ? (
                                    <div className="inline-panel">
                                        <strong>Remove {d.name}?</strong>
                                        <p>Previous deliveries will stay in your history.</p>
                                        <div className="form-actions">
                                            <button
                                                disabled={busy}
                                                className="secondary"
                                                onClick={() => start()}
                                            >
                                                Cancel
                                            </button>
                                            <button
                                                disabled={busy}
                                                className="primary danger"
                                                onClick={() => change(d, 'remove')}
                                            >
                                                Remove recipient
                                            </button>
                                        </div>
                                    </div>
                                ) : d.editable ? (
                                    <div className="form-actions">
                                        <button
                                            className="secondary"
                                            disabled={disabled}
                                            aria-label={'Edit ' + d.name}
                                            onClick={() => start(d)}
                                        >
                                            Edit
                                        </button>
                                        <button
                                            className="secondary"
                                            disabled={disabled}
                                            aria-label={'Remove ' + d.name}
                                            onClick={() => {
                                                start()
                                                ask(d)
                                            }}
                                        >
                                            <Trash2 size={16} />
                                        </button>
                                    </div>
                                ) : (
                                    <button
                                        className="secondary"
                                        aria-label={(hide ? 'Restore ' : 'Hide ') + d.name}
                                        disabled={disabled}
                                        onClick={() => change(d, hide ? 'show' : 'hide')}
                                    >
                                        {hide ? 'Restore' : 'Hide'}
                                    </button>
                                )}
                            </div>
                        )
                    })}
                </section>
            )}

            {!!data?.history?.length && (
                <div className="mail-history setting-card">
                    <h3>Recent sends</h3>
                    {data.history.map((entry, i) => {
                        const d = all.find((d) => d.id === entry.deviceId)
                        const title =
                            items.find((b) => b.id === entry.itemIds[0])?.title || 'Removed title'
                        return (
                            <div key={i}>
                                <div>
                                    <strong>
                                        {entry.itemIds.length === 1
                                            ? title
                                            : entry.itemIds.length + ' files'}
                                    </strong>
                                    <small>
                                        {d?.name || 'Previous device'} ·{' '}
                                        {new Date(entry.created * 1000).toLocaleString(undefined, {
                                            dateStyle: 'short',
                                            timeStyle: 'short',
                                        })}
                                    </small>
                                </div>
                                <span>
                                    {entry.status === 'accepted'
                                        ? 'Accepted'
                                        : entry.status === 'sending'
                                          ? 'Sending…'
                                          : entry.status === 'unknown'
                                            ? 'Unconfirmed'
                                            : 'Failed'}
                                </span>
                            </div>
                        )
                    })}
                </div>
            )}
        </>
    )
}

interface SendProps {
    books: Item[]
    single?: Item
    offline: boolean
    close: () => void
}
export function SendDialog({ books, single, offline, close }: SendProps) {
    const targets = useDevices(offline)
    const { data, device, message } = targets
    const [selected, setSelected] = useState(() => new Set((single ? [single] : books).map((b) => b.id)))
    const [editing, edit] = useState(!single && books.length > 1)
    const [status, setStatus] = useState('')
    const lock = useRef(false)
    const chosen = books.filter((b) => selected.has(b.id))
    const total = chosen.reduce((size, b) => size + b.bytes, 0)
    const sending = status === 'sending'
    const invalid = !chosen.length
        ? 'Choose at least one file.'
        : chosen.length > 100
          ? 'Select up to 100 files.'
          : device?.platform === 'Kindle' &&
              chosen.some((b) => b.format !== 'pdf' && b.format !== 'epub')
            ? errors.unsupported
            : data?.sizeLimit && total >= data.sizeLimit
              ? 'Choose files totaling less than ' + sizeLabel(data.sizeLimit) + '.'
              : ''
    const blocked =
        !!invalid || !!message || !device || sending || status === 'accepted' || status === 'unknown'
    async function confirm() {
        if (blocked || lock.current || !device) return
        lock.current = true
        setStatus('sending')
        const requestId = Array.from(crypto.getRandomValues(new Uint8Array(16)), (x) =>
            x.toString(16).padStart(2, '0'),
        ).join('')
        // Deliberately bypass the offline reading-state queue. A retry must
        // always be an explicit choice after checking the previous outcome.
        try {
            const response = await fetch('/api/email/send', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({
                    requestId,
                    deviceId: device.id,
                    itemIds: chosen.map((b) => b.id),
                }),
            })
            const reply = await response.json()
            if (response.ok && reply.status === 'accepted') setStatus('accepted')
            else setStatus(Object.hasOwn(errors, reply.status) ? reply.status : 'unknown')
        } catch {
            setStatus('unknown')
        } finally {
            lock.current = false
        }
    }
    return (
        <Dialog className="details send-dialog" label="Send to device" close={close}>
            {status === 'accepted' ? (
                <div className="mail-success" role="status">
                    <CheckCircle2 size={39} />
                    <h2>Email accepted</h2>
                    <p>
                        The mail server accepted{' '}
                        {chosen.length === 1 ? 'one file' : chosen.length + ' files'} for {device?.name}.
                        Your device may take a few minutes to show it.
                    </p>
                    <button className="primary" onClick={close}>
                        Done
                    </button>
                </div>
            ) : (
                <>
                    <h2>Send to device</h2>
                    <Destination targets={targets} disabled={sending} />
                    {editing ? (
                        <>
                            <div className="mail-choices">
                                <strong>{books[0]?.series}</strong>
                                <button
                                    disabled={sending}
                                    onClick={() => {
                                        setStatus('')
                                        setSelected(
                                            selected.size === books.length
                                                ? new Set()
                                                : new Set(books.map((b) => b.id)),
                                        )
                                    }}
                                >
                                    {selected.size === books.length ? 'Clear all' : 'Select all'}
                                </button>
                            </div>
                            <div className="mail-files">
                                {books.map((b) => (
                                    <label key={b.id}>
                                        <input
                                            type="checkbox"
                                            disabled={sending}
                                            checked={selected.has(b.id)}
                                            onChange={(e) => {
                                                const next = new Set(selected)
                                                if (e.target.checked) next.add(b.id)
                                                else next.delete(b.id)
                                                setSelected(next)
                                                setStatus('')
                                            }}
                                        />
                                        <span>
                                            {b.title}
                                            <small>
                                                {b.format.toUpperCase()} · {sizeLabel(b.bytes)}
                                            </small>
                                        </span>
                                    </label>
                                ))}
                            </div>
                        </>
                    ) : (
                        <div className="mail-book">
                            <Cover book={chosen[0]} />
                            <div>
                                <strong>{chosen[0].title}</strong>
                                <small>
                                    {chosen[0].format.toUpperCase()} · {sizeLabel(chosen[0].bytes)}
                                </small>
                                {books.length > 1 && (
                                    <button disabled={sending} onClick={() => edit(true)}>
                                        Choose more in this series
                                    </button>
                                )}
                            </div>
                        </div>
                    )}
                    {editing && (
                        <p className="mail-totals">
                            {chosen.length} {chosen.length === 1 ? 'file' : 'files'} · {sizeLabel(total)}
                        </p>
                    )}
                    {data?.sizeLimit && !message && !invalid ? (
                        <p className="mail-limit">Email limit · under {sizeLabel(data.sizeLimit)}</p>
                    ) : null}
                    {(invalid || (status && !sending)) && (
                        <p role="alert" className="mail-note">
                            {invalid || errors[status]}
                        </p>
                    )}
                    <div className="send-actions">
                        <button className="secondary" onClick={close}>
                            {sending || status === 'unknown' ? 'Close' : 'Cancel'}
                        </button>
                        <button className="primary" disabled={blocked} onClick={() => void confirm()}>
                            {sending ? (
                                <LoaderCircle className="rotate" size={17} />
                            ) : (
                                <Send size={17} />
                            )}
                            {sending ? 'Sending…' : 'Send now'}
                        </button>
                    </div>
                </>
            )}
        </Dialog>
    )
}
