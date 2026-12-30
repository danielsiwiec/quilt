import { openDB, type DBSchema } from 'idb'
import { useEffect, useRef, useState } from 'react'
import {
  cacheEvent,
  cachedResponse,
  keepLargeFile,
  pinned,
  recentCopies,
  usesBlocks,
  week,
  type Copy,
} from './reader/cache'
import { comicURL, fileURL, type Item, type Note, type Progress } from './types'

export interface Catalog {
  unreadableEPUBs?: string[] | null
  items: Item[]
  notes: Note[]
  genres: string[]
}
export type Change =
  | { type: 'progress'; id: string; body: Progress }
  | { type: 'wanted'; id: string; body: { wanted: boolean } }
  | { type: 'notes'; id: string; body?: Note }
interface ReaderDB extends DBSchema {
  snapshot: { key: string; value: Catalog }
  outbox: { key: string; value: Change }
  pinned: { key: string; value: { version: string; urls: string[] } }
}
const db = openDB<ReaderDB>('kavita', 1, {
  upgrade(d) {
    d.createObjectStore('snapshot')
    d.createObjectStore('outbox')
    d.createObjectStore('pinned')
  },
})
export const coverURL = (b: Item) =>
  '/api/items/' + b.id + '/cover?v=' + (b.coverVersion || b.modified || b.added)

function apply(data: Catalog, change: Change): Catalog {
  if (change.type === 'notes') {
    const notes = data.notes.filter((n) => n.id !== change.id)
    if (change.body) notes.push(change.body)
    return { ...data, notes }
  }
  return {
    ...data,
    items: data.items.map((b) =>
      b.id === change.id
        ? {
            ...b,
            state: {
              ...b.state,
              ...(change.type === 'progress' ? { progress: change.body } : change.body),
            },
          }
        : b,
    ),
  }
}

async function send(change: Change) {
  const path =
    change.type === 'notes'
      ? '/api/notes/' + encodeURIComponent(change.id)
      : '/api/items/' + change.id + '/' + change.type
  return fetch(path, {
    method: change.body ? 'PUT' : 'DELETE',
    body: JSON.stringify(change.body),
    headers: { 'Content-Type': 'application/json' },
    keepalive: change.type !== 'notes',
    signal: AbortSignal.timeout(15000),
  })
}

// Serialize writes per tab, coalescing moves within one book. Keep unsent
// changes beside the last server snapshot so offline restarts replay them too.
export function useLibrary() {
  const [data, set] = useState<Catalog>()
  const [status, setStatus] = useState<'loading' | 'ready' | 'offline'>('loading')
  const [notice, notify] = useState<{ text: string; itemId?: string }>()
  const [busy, setBusy] = useState(false)
  const [saved, setSaved] = useState<string[]>([])
  const [recent, setRecent] = useState(new Map<string, Copy>())
  const [saving, setSaving] = useState<Record<string, string>>({})
  const downloads = useRef(new Map<string, AbortController>())
  const running = useRef<Promise<void> | undefined>(undefined)
  const refreshPending = useRef(false)
  const libraryTag = useRef<string | null>(null)
  const revision = useRef(0)
  const pending = useRef(new Map<string, Change>())
  const noticeTimer = useRef<number>(0)

  // Check on launch and on return from an iOS suspension. While the app is
  // active, one timer is enough for the next title due to expire.
  useEffect(() => {
    let timer: number | undefined
    let revision = 0
    async function refresh() {
      const version = ++revision
      const { copies, nextExpiry } = await recentCopies()
      if (version !== revision) return
      setRecent(copies)
      clearTimeout(timer)
      if (Number.isFinite(nextExpiry))
        timer = window.setTimeout(refresh, Math.min(week, Math.max(1, nextExpiry - Date.now())))
    }
    const channel = typeof BroadcastChannel !== 'undefined' && new BroadcastChannel(cacheEvent)
    if (channel) channel.onmessage = refresh
    void refresh()
    const wake = () => {
      if (!document.hidden) void refresh()
    }
    window.addEventListener('pageshow', wake)
    document.addEventListener('visibilitychange', wake)
    return () => {
      revision++
      clearTimeout(timer)
      if (channel) channel.close()
      window.removeEventListener('pageshow', wake)
      document.removeEventListener('visibilitychange', wake)
    }
  }, [])

  function cachedUntil(item: Item) {
    const version = fileURL(item)
    const copy = recent.get(version)
    if (!copy || copy.blocks?.kept || saved.includes(version)) return
    const expiry = copy.used + week
    return expiry > Date.now() ? expiry : undefined
  }

  function isSaved(item: Item) {
    const version = fileURL(item)
    return saved.includes(version) || !!recent.get(version)?.blocks?.kept
  }

  function onDevice(item: Item) {
    return isSaved(item) || !!cachedUntil(item)
  }

  function message(text: string, itemId?: string) {
    clearTimeout(noticeTimer.current)
    notify({ text, itemId })
    noticeTimer.current = window.setTimeout(() => notify(undefined), 3500)
  }

  // IndexedDB makes a cold start fast, but a reader may have moved since the
  // last snapshot. Resolve just this book before opening it, including when
  // the library tab stayed open during a KOReader sync. No write is sent.
  async function resume(item: Item, signal: AbortSignal): Promise<Progress> {
    const queued = () => {
      const change = pending.current.get('progress/' + item.id)
      if (change?.type === 'progress') return change.body
    }
    const local = queued() ?? item.state.progress
    if (!navigator.onLine || (status === 'offline' && onDevice(item))) return local
    try {
      const timeout = AbortSignal.timeout(1800)
      const response = await fetch('/api/items/' + item.id + '/progress', {
        cache: 'no-store',
        signal: AbortSignal.any?.([signal, timeout]) ?? timeout,
      })
      if (!response.ok) return local
      const remote: Progress = await response.json()
      const fallback = queued() ?? local
      if (
        signal.aborted ||
        remote.updated < fallback.updated ||
        (remote.updated === fallback.updated && queued())
      )
        return fallback
      if (JSON.stringify(remote) !== JSON.stringify(item.state.progress)) {
        const change: Change = { type: 'progress', id: item.id, body: remote }
        const reconcile = (snapshot: Catalog) => {
          const previous = snapshot.items.find((b) => b.id === item.id)
          if (!previous || previous.state.progress.updated > remote.updated) return snapshot
          return apply(snapshot, change)
        }
        set((snapshot) => snapshot && reconcile(snapshot))
        void db
          .then(async (storage) => {
            const tx = storage.transaction('snapshot', 'readwrite')
            const snapshot = await tx.store.get('latest')
            if (snapshot) await tx.store.put(reconcile(snapshot), 'latest')
            await tx.done
          })
          .catch(() => {})
      }
      return remote
    } catch {
      return local
    }
  }

  // Import, rescan and reconnect each require a fresh snapshot. A request
  // arriving during a write or earlier fetch must wait for its own refresh.
  function sync(refresh = true): Promise<void> {
    refreshPending.current ||= refresh
    return (running.current ??= drain().finally(() => {
      running.current = undefined
    }))
  }

  async function drain() {
    try {
      do {
        let refresh = refreshPending.current
        refreshPending.current = false
        while (pending.current.size) {
          const [key, change] = pending.current.entries().next().value!
          const response = await send(change)
          if (response.status === 409 || response.status === 404) {
            message(
              response.status === 409
                ? 'Kept a newer reading position from another device.'
                : 'This title is no longer in your library.',
            )
            refresh = true
          } else if (!response.ok) throw Error('Could not save')
          if (pending.current.get(key) !== change) continue
          pending.current.delete(key)
          try {
            const storage = await db
            const tx = storage.transaction(['snapshot', 'outbox'], 'readwrite')
            const queue = tx.objectStore('outbox')
            const stored = await queue.get(key)
            if (JSON.stringify(stored) === JSON.stringify(change)) {
              const cache = tx.objectStore('snapshot')
              const previous = await cache.get('latest')
              if (previous && response.ok) await cache.put(apply(previous, change), 'latest')
              await queue.delete(key)
            }
            await tx.done
          } catch {
            /* Online-only browsing when storage is disabled. */
          }
        }
        if (refresh) {
          const stamp = revision.current
          const response = await fetch('/api/library', { signal: AbortSignal.timeout(15000) })
          if (!response.ok) throw Error('Cannot load library')
          const snapshot: Catalog = await response.json()
          snapshot.items ??= []
          snapshot.genres ??= []
          if (stamp === revision.current) {
            libraryTag.current = response.headers.get('ETag')
            set(snapshot)
            await db.then((storage) => storage.put('snapshot', snapshot, 'latest')).catch(() => {})
          } else {
            refreshPending.current = true
          }
        }
      } while (pending.current.size || refreshPending.current)
      setStatus('ready')
    } catch {
      setStatus('offline')
    }
  }

  async function update(change: Change) {
    const key = change.type + '/' + change.id
    // The OS may suspend a backgrounded PWA before IndexedDB commits the
    // reader's final scroll event. Keep that position until the commit lands.
    const backup = 'kavita.position.' + change.id
    const closing = document.hidden && change.type === 'progress'
    if (closing) {
      try {
        localStorage.setItem(backup, JSON.stringify(change))
      } catch {
        /* IndexedDB is still available on many restricted devices. */
      }
    }
    try {
      const tx = (await db).transaction('outbox', 'readwrite', { durability: 'strict' })
      await tx.store.put(change, key)
      await tx.done
      if (closing) {
        try {
          if (localStorage.getItem(backup) === JSON.stringify(change)) localStorage.removeItem(backup)
        } catch {
          /* Best-effort fallback only. */
        }
      }
    } catch {
      if (!navigator.onLine) message('Device storage is unavailable. Reconnect before closing.')
    }
    // Confirm an offline edit in the UI only once it survives a reload.
    revision.current++
    pending.current.set(key, change)
    set((previous) => previous && apply(previous, change))
    void sync(false)
  }

  useEffect(() => {
    async function init() {
      try {
        const storage = await db
        try {
          for (const key of Object.keys(localStorage).filter((k) => k.startsWith('kavita.position.'))) {
            const change = JSON.parse(localStorage.getItem(key) || 'null') as Change
            if (change?.type !== 'progress') continue
            const id = 'progress/' + change.id
            const queued = await storage.get('outbox', id)
            if (queued?.type !== 'progress' || change.body.updated > queued.body.updated) {
              await storage.put('outbox', change, id)
            }
            localStorage.removeItem(key)
          }
        } catch {
          /* Normal operation only needs IndexedDB. */
        }
        const entries = await storage.getAll('outbox')
        const previous = await storage.get('snapshot', 'latest')
        for (const change of entries) pending.current.set(change.type + '/' + change.id, change)
        if (previous) {
          set(entries.reduce(apply, previous))
          // A fresh Home Screen launch has no preceding offline event.
          // Still try the server below. A reachable local network wins.
          if (!navigator.onLine) setStatus('offline')
        }
        if (window.caches) {
          const files = await caches.open(pinned)
          const keys = new Set((await files.keys()).map((k) => k.url))
          const list = await storage.getAll('pinned')
          setSaved(
            list
              .filter((b) => b.urls.every((url) => keys.has(new URL(url, location.origin).href)))
              .map((b) => b.version),
          )
        }
      } catch {
        /* First visit or storage restricted. */
      }
      void sync()
    }
    void init()
    const online = () => void sync()
    const offline = () => setStatus('offline')
    const wake = () => {
      if (!document.hidden) online()
    }
    const retry = setInterval(() => {
      if (!document.hidden && pending.current.size) void sync()
    }, 30000)
    window.addEventListener('online', online)
    window.addEventListener('offline', offline)
    document.addEventListener('visibilitychange', wake)
    return () => {
      clearInterval(retry)
      window.removeEventListener('online', online)
      window.removeEventListener('offline', offline)
      document.removeEventListener('visibilitychange', wake)
    }
  }, [])

  // The first event on connect contains the current tag, catching additions
  // made between loading the snapshot and subscribing, or while iOS slept.
  useEffect(() => {
    if (status === 'loading') return
    let stream: EventSource | undefined
    const close = () => {
      stream?.close()
      stream = undefined
    }
    const connect = () => {
      if (document.hidden) return close()
      if (status !== 'ready' || !libraryTag.current || !window.EventSource) return
      if (stream && stream.readyState !== EventSource.CLOSED) return
      stream = new EventSource('/api/library/events')
      // Wi-Fi may still be up when the route to the library disappears.
      // Confirm a lost stream against the actual server before switching UI.
      const connection = stream
      stream.onerror = () => {
        if (document.hidden || !navigator.onLine) return
        void fetch('/api/health', { cache: 'no-store', signal: AbortSignal.timeout(3500) })
          .then((response) => {
            if (!response.ok) throw Error('Library unavailable')
          })
          .catch(() => {
            if (stream === connection && connection.readyState !== EventSource.OPEN) setStatus('offline')
          })
      }
      stream.onmessage = (event) => {
        if (event.data !== libraryTag.current) void sync()
      }
    }
    connect()
    const recover = setInterval(() => {
      if (document.hidden || !navigator.onLine) return
      if (status === 'offline' || stream?.readyState !== 1) {
        void sync()
        connect()
      }
    }, 15000)
    document.addEventListener('visibilitychange', connect)
    window.addEventListener('pagehide', close)
    window.addEventListener('pageshow', connect)
    return () => {
      close()
      clearInterval(recover)
      document.removeEventListener('visibilitychange', connect)
      window.removeEventListener('pagehide', close)
      window.removeEventListener('pageshow', connect)
    }
  }, [status])

  async function rescan() {
    setBusy(true)
    try {
      const response = await fetch('/api/scan', { method: 'POST' })
      if (!response.ok) throw Error()
      await sync()
      message('Library refreshed')
    } catch {
      message('Could not scan. Check the server and try again.')
    } finally {
      setBusy(false)
    }
  }

  async function pin(item: Item) {
    const report = (text: string) => message(text, item.id)
    if (!window.caches || !navigator.serviceWorker)
      return report('Use the HTTPS address to save books offline.')
    const active = downloads.current.get(item.id)
    if (active) {
      active.abort()
      return
    }
    const controller = new AbortController()
    const { signal } = controller
    downloads.current.set(item.id, controller)
    const version = fileURL(item)
    let lastUpdate = 0
    const progress = (label: string) => {
      if (lastUpdate && performance.now() - lastUpdate < 120) return
      lastUpdate = performance.now()
      setSaving((prev) => ({ ...prev, [item.id]: label }))
    }
    progress('Saving…')
    const urls: string[] = []
    try {
      const storage = await db
      const cache = await caches.open(pinned)
      const prior = await storage.get('pinned', item.id)
      const filePrefix = version.split('?')[0] + '?'
      const priorBlocks = [...recent].find(
        ([url, entry]) => url.startsWith(filePrefix) && entry.blocks?.kept,
      )?.[0]
      if (priorBlocks === version) {
        setRecent((await recentCopies(version)).copies)
        return report('Removed offline copy')
      }
      if (prior?.version === version && saved.includes(version)) {
        await recentCopies(version)
        await Promise.all(prior.urls.map((url) => cache.delete(url)))
        await storage.delete('pinned', item.id)
        setSaved((prev) => prev.filter((s) => s !== prior.version))
        return report('Removed offline copy')
      }
      void navigator.storage?.persist?.().catch(() => {})
      let last = 0
      async function save(url: string, total = 0) {
        const r = (await cachedResponse(url)) ?? (await fetch(url, { signal }))
        if (r.status !== 200) throw Error()
        let response = r
        if (total && r.body && typeof TransformStream !== 'undefined') {
          let read = 0
          const stream = r.body.pipeThrough(
            new TransformStream<Uint8Array, Uint8Array>({
              transform(chunk, sink) {
                sink.enqueue(chunk)
                read += chunk.byteLength
                const percent = Math.min(99, Math.floor((100 * read) / total))
                if (percent > last) {
                  progress('Saving ' + percent + '%')
                  last = percent
                }
              },
            }),
          )
          response = new Response(stream, { headers: r.headers })
        }
        if (usesBlocks(total)) {
          await keepLargeFile(url, response, total)
          return
        }
        await cache.put(url, response)
        urls.push(url)
        signal.throwIfAborted()
      }
      if (item.format === 'cbz' || item.format === 'cbr') {
        const base = comicURL(item)
        await save(base)
        const { pages } = await (await cache.match(base))!.json()
        if (!Number.isSafeInteger(pages) || pages < 1 || pages > 100000) throw Error()
        // Bound decompression work on the server. Wait for every in-flight
        // write before removing a cancelled or failed download from the cache.
        let next = 1,
          done = 0
        async function worker() {
          while (next <= pages && !signal.aborted) {
            await save(comicURL(item, next++))
            progress('Saving ' + ++done + '/' + pages)
          }
        }
        const workers = Array.from({ length: Math.min(3, pages) }, worker)
        try {
          await Promise.all(workers)
        } catch (e) {
          const cancelled = signal.aborted
          controller.abort()
          await Promise.allSettled(workers)
          if (!cancelled) throw new Error('Page unavailable')
          throw e
        }
      } else await save(version, item.bytes)
      if (urls.length) {
        signal.throwIfAborted()
        await storage.put('pinned', { version, urls }, item.id)
        setSaved((prev) => [...prev.filter((v) => v !== prior?.version), version])
        await recentCopies(version)
      } else {
        // A block-backed copy is pinned in place, including when offline.
        if (prior) await storage.delete('pinned', item.id)
        setSaved((prev) => prev.filter((v) => v !== prior?.version))
        setRecent((await recentCopies()).copies)
      }
      // Keep the previous copy until the replacement is completely stored.
      if (priorBlocks) await recentCopies(priorBlocks)
      if (prior && prior.version !== version) {
        await Promise.allSettled(prior.urls.map((url) => cache.delete(url)))
      }
      report('Available offline on this device')
    } catch (error) {
      const cache = await caches.open(pinned).catch(() => null)
      await Promise.allSettled(urls.map((url) => cache?.delete(url)))
      report(
        error instanceof DOMException && error.name === 'AbortError'
          ? 'Download cancelled'
          : 'Could not save offline. Check connection and storage.',
      )
    } finally {
      downloads.current.delete(item.id)
      setSaving((prev) => {
        const current = { ...prev }
        delete current[item.id]
        return current
      })
    }
  }

  return {
    data,
    status,
    notice: notice?.text,
    noticeItem: notice?.itemId,
    busy,
    update,
    resume,
    rescan,
    sync,
    pin,
    message,
    saving,
    cachedUntil,
    isSaved,
    onDevice,
  }
}
