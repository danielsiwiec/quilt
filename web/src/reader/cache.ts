// Shared by the reader and its service worker. Only opening a title extends
// its lifetime. A range request, download or visit to the shelf does not.
import { openDB, type DBSchema, type IDBPDatabase } from 'idb'
import { fileURL, type Item } from '../types'

export const pinned = 'kavita-files-v1'
const automatic = 'kavita-auto-v1'
export const week = 7 * 24 * 60 * 60 * 1000
export const cacheEvent = 'quilt-reader-cache'

export interface Copy {
  bytes: number
  used: number
  pages?: number
  loaded?: number
  blocks?: { size: number; type: string; writing?: boolean; kept?: boolean }
}
interface MediaDB extends DBSchema {
  access: { key: string; value: Copy; indexes: { used: number } }
  files: { key: string; value: ArrayBuffer | { data: ArrayBuffer; type: string } }
}

// Retain the index and last-open times from existing installations.
function connect() {
  return openDB<MediaDB>(automatic, 1, {
    upgrade(db) {
      db.createObjectStore('files')
      db.createObjectStore('access').createIndex('used', 'used')
    },
  })
}

function changed() {
  if (typeof BroadcastChannel === 'undefined') return
  const channel = new BroadcastChannel(cacheEvent)
  channel.postMessage('changed')
  channel.close()
}

const complete = (entry: Copy) =>
  !entry.blocks?.writing && (!entry.pages || entry.loaded === entry.pages)
const fresh = (entry: Copy) => entry.bytes > 0 && (entry.blocks?.kept || entry.used > Date.now() - week)
const pageKeys = (version: string) => IDBKeyRange.bound(version + '#', version + '#\uffff')

// Some browsers refuse a single large Cache Storage entry. Keep the reader
// stream independent, writing fixed-size blocks with bounded working memory.
const blockSize = 4 * 1024 * 1024
export const usesBlocks = (bytes: number) => bytes >= 4 * blockSize

// A simultaneous second reader or Save offline action must not replace a
// complete copy with a partial one. Publish the pin in the same index entry.
async function writeBlocks(
  db: IDBPDatabase<MediaDB>,
  version: string,
  bytes: number,
  type: string,
  body: ArrayBuffer | ReadableStream<Uint8Array>,
  keep = false,
) {
  const store = async () => {
    const current = await db.get('access', version)
    if (current?.blocks && fresh(current) && complete(current) && current.bytes === bytes) {
      if (!(body instanceof ArrayBuffer)) void body.cancel().catch(() => {})
      await db.put(
        'access',
        {
          ...current,
          used: Date.now(),
          blocks: { ...current.blocks, kept: keep || current.blocks.kept },
        },
        version,
      )
      return
    }
    await storeBlocks(db, version, body, bytes, type, keep)
  }
  if (navigator.locks) await navigator.locks.request('quilt:' + version, store)
  else await store()
}

export async function keepLargeFile(version: string, response: Response, bytes: number) {
  if (!response.body) throw Error('Empty file')
  const db = await connect()
  try {
    await writeBlocks(
      db,
      version,
      bytes,
      response.headers.get('Content-Type') || 'application/octet-stream',
      response.body,
      true,
    )
    changed()
  } finally {
    db.close()
  }
}

async function storeBlocks(
  db: IDBPDatabase<MediaDB>,
  version: string,
  body: ArrayBuffer | ReadableStream<Uint8Array>,
  bytes: number,
  type: string,
  keep: boolean,
) {
  const entry = { bytes, used: Date.now(), blocks: { size: blockSize, type } }
  const reader = body instanceof ArrayBuffer ? undefined : body.getReader()
  await db.put('access', { ...entry, blocks: { ...entry.blocks, writing: true } }, version)
  try {
    let offset = 0
    let buffered: Uint8Array = new Uint8Array(0)
    for (let index = 0; offset < bytes; index++) {
      const length = Math.min(blockSize, bytes - offset)
      let data: ArrayBuffer
      if (body instanceof ArrayBuffer) {
        data = body.slice(offset, offset + length)
      } else {
        const block = new Uint8Array(length)
        let filled = 0
        while (filled < length) {
          if (!buffered.length) {
            const chunk = await reader!.read()
            if (chunk.done) throw Error('Incomplete file')
            buffered = chunk.value
          }
          const take = Math.min(length - filled, buffered.length)
          block.set(buffered.subarray(0, take), filled)
          buffered = buffered.subarray(take)
          filled += take
        }
        data = block.buffer
      }
      await db.put('files', data, version + '#' + index)
      offset += length
    }
    if (buffered.length || (reader && !(await reader.read()).done)) throw Error('Unexpected extra bytes')
    await db.put(
      'access',
      { ...entry, blocks: { ...entry.blocks, kept: keep }, used: Date.now() },
      version,
    )
  } catch (error) {
    void reader?.cancel().catch(() => {})
    const tx = db.transaction(['access', 'files'], 'readwrite')
    await Promise.all([
      tx.objectStore('files').delete(pageKeys(version)),
      tx.objectStore('access').delete(version),
      tx.done,
    ])
    throw error
  }
}

// Stream from disk on reopen. Seeking in a cached PDF reads only the blocks
// covering the requested range instead of rebuilding a full in-memory file.
function blockResponse(version: string, entry: Copy, range?: string | null) {
  const { size, type } = entry.blocks!
  const match = range && /^bytes=(\d*)-(\d*)$/.exec(range)
  if (range && !match) return
  let start = 0,
    end = entry.bytes - 1
  if (match) {
    start = match[1] ? Number(match[1]) : Math.max(0, entry.bytes - Number(match[2]))
    if (match[1] && match[2]) end = Math.min(Number(match[2]), end)
  }
  if (start > end)
    return new Response(null, { status: 416, headers: { 'Content-Range': 'bytes */' + entry.bytes } })
  const headers = new Headers({
    'Content-Type': type,
    'Content-Length': String(end - start + 1),
    'Accept-Ranges': 'bytes',
  })
  if (range) headers.set('Content-Range', 'bytes ' + start + '-' + end + '/' + entry.bytes)
  let position = start
  const stream = new ReadableStream<Uint8Array>({
    async pull(controller) {
      const index = Math.floor(position / size)
      const db = await connect()
      try {
        const block = await db.get('files', version + '#' + index)
        if (
          !(block instanceof ArrayBuffer) ||
          block.byteLength !== Math.min(size, entry.bytes - index * size)
        )
          throw Error('Missing file block')
        const from = position % size
        const take = Math.min(end - position + 1, block.byteLength - from)
        controller.enqueue(new Uint8Array(block, from, take))
        position += take
        if (position > end) controller.close()
      } finally {
        db.close()
      }
    },
  })
  return new Response(stream, { status: range ? 206 : 200, headers })
}

// Always check freshness at the point of use. iOS can suspend expiration
// timers, and an installed app can remain open for days.
export async function cachedResponse(
  path: string,
  opening = false,
  range?: string | null,
): Promise<Response | undefined> {
  try {
    if (globalThis.caches) {
      const saved = await caches.match(path, { cacheName: pinned })
      if (saved?.status === 200) return saved
    }
    const comic = /\/pages(?:\/(\d+))?\?/.exec(path)
    const version = comic ? path.replace(comic[0], '/file?') : path
    const db = await connect()
    try {
      const entry = await db.get('access', version)
      if (!entry || !fresh(entry)) return
      let response: Response | undefined
      if (comic && entry.pages) {
        if (comic[1]) {
          const page = await db.get('files', version + '#' + comic[1])
          if (page && 'data' in page && page.data.byteLength) {
            response = new Response(page.data, { headers: { 'Content-Type': page.type } })
          }
        } else if (complete(entry)) {
          response = Response.json({ pages: entry.pages })
        }
      } else if (!comic && !entry.pages) {
        if (!version.endsWith('-' + entry.bytes)) return
        if (entry.blocks) {
          if (!complete(entry)) return
          response = blockResponse(version, entry, range)
          if (range) return response
        } else if (globalThis.caches) {
          response = await caches.match(path, { cacheName: automatic })
        } else {
          const data = await db.get('files', version)
          if (data instanceof ArrayBuffer && data.byteLength === entry.bytes)
            response = new Response(data)
        }
      }
      if (response?.status !== 200) return
      if (opening && !entry.blocks?.kept) {
        try {
          const tx = db.transaction('access', 'readwrite')
          const current = await tx.store.get(version)
          if (current && fresh(current)) await tx.store.put({ ...current, used: Date.now() }, version)
          await tx.done
          changed()
        } catch {
          // A full disk must not prevent reading an existing copy.
        }
      }
      return response
    } finally {
      db.close()
    }
  } catch {
    // If storage is unavailable the reader can still use the network.
  }
}

// Cache Storage atomically publishes a response after consuming its stream.
// Keep the byte check on the cache branch so a failed save cannot interrupt PDF.js.
export async function rememberFile(
  version: string,
  body: ArrayBuffer | ReadableStream<Uint8Array>,
  bytes: number,
  type: string,
) {
  if (!Number.isSafeInteger(bytes) || bytes <= 0) return
  if (body instanceof ArrayBuffer && body.byteLength !== bytes) return
  try {
    const db = await connect()
    try {
      if (usesBlocks(bytes)) {
        await writeBlocks(db, version, bytes, type, body)
      } else if (globalThis.caches) {
        const cache = await caches.open(automatic)
        if (!(body instanceof ArrayBuffer)) {
          let total = 0
          body = body.pipeThrough(
            new TransformStream<Uint8Array, Uint8Array>({
              transform(chunk, controller) {
                total += chunk.byteLength
                if (total > bytes) throw Error('File exceeds catalog size')
                controller.enqueue(chunk)
              },
              flush() {
                if (total !== bytes) throw Error('Incomplete file')
              },
            }),
          )
        }
        await cache.put(
          version,
          new Response(body, {
            headers: { 'Content-Type': type, 'Content-Length': String(bytes) },
          }),
        )
        try {
          await db.put('access', { bytes, used: Date.now() }, version)
        } catch (error) {
          await cache.delete(version)
          throw error
        }
      } else if (body instanceof ArrayBuffer) {
        const tx = db.transaction(['access', 'files'], 'readwrite')
        await Promise.all([
          tx.objectStore('files').put(body, version),
          tx.objectStore('access').put({ bytes, used: Date.now() }, version),
          tx.done,
        ])
      } else return
      changed()
    } finally {
      db.close()
    }
  } catch {
    // Exhausted quota or private browsing must never break an open reader.
  }
}

// Comic archives arrive as individual decoded pages. Keep the page and its
// count in one transaction so concurrent renders cannot publish a partial book.
export async function rememberPage(item: Item, pages: number, page: number, blob: Blob) {
  if (!blob.size || page < 1 || page > pages) return
  const version = fileURL(item)
  const key = version + '#' + page
  try {
    // WebKit can reject Blob writes to IndexedDB. Convert just this page
    // before starting the transaction so it cannot close during conversion.
    const image = { data: await blob.arrayBuffer(), type: blob.type }
    const db = await connect()
    try {
      const tx = db.transaction(['access', 'files'], 'readwrite')
      const files = tx.objectStore('files')
      const access = tx.objectStore('access')
      let entry = await access.get(version)
      if (!entry || !fresh(entry) || entry.pages !== pages) {
        if (entry) await files.delete(pageKeys(version))
        entry = { bytes: 0, used: Date.now(), pages, loaded: 0 }
      }
      if (await files.getKey(key)) return
      const next = {
        ...entry,
        used: Date.now(),
        bytes: entry.bytes + blob.size,
        loaded: (entry.loaded || 0) + 1,
      }
      await Promise.all([files.put(image, key), access.put(next, version), tx.done])
      if (complete(next)) changed()
    } finally {
      db.close()
    }
  } catch {
    // Keep rendering even if the device cannot store more pages.
  }
}

// Drop expired copies, including any incomplete pages or interrupted writes.
export async function recentCopies(remove?: string) {
  const copies = new Map<string, Copy>()
  let nextExpiry = Infinity
  try {
    const db = await connect()
    try {
      const tx = db.transaction(['access', 'files'], 'readwrite')
      const files = tx.objectStore('files')
      const removed: string[] = []
      let cursor = await tx.objectStore('access').openCursor()
      while (cursor) {
        const { key, value } = cursor
        if (key === remove || !fresh(value) || (!value.pages && !key.endsWith('-' + value.bytes))) {
          await files.delete(value.pages || value.blocks ? pageKeys(key) : key)
          await cursor.delete()
          if (!value.pages && !value.blocks) removed.push(key)
        } else {
          if (complete(value)) copies.set(key, value)
          if (!value.blocks?.kept) nextExpiry = Math.min(nextExpiry, value.used + week)
        }
        cursor = await cursor.continue()
      }
      await tx.done
      const small = [...copies].filter(([, value]) => !value.pages && !value.blocks)
      if (globalThis.caches && (removed.length || small.length)) {
        const cache = await caches.open(automatic)
        await Promise.allSettled(removed.map((key) => cache.delete(key)))
        // A browser can evict Cache Storage independently of the IDB index.
        const keys = new Set((await cache.keys()).map((request) => request.url))
        for (const [key] of small) if (!keys.has(new URL(key, location.origin).href)) copies.delete(key)
      }
      if (remove) changed()
    } finally {
      db.close()
    }
  } catch {
    // Reader storage is optional.
  }
  return { copies, nextExpiry }
}
