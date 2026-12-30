import { cachedResponse, rememberFile } from './src/reader/cache.ts'

self.addEventListener('install', (event) => {
    event.waitUntil(caches.open(VERSION).then((cache) => cache.addAll(SHELL)))
})
self.addEventListener('activate', (event) => {
    event.waitUntil(
        (async () => {
            for (const key of await caches.keys()) {
                if (key.startsWith('shell-') && key !== VERSION) await caches.delete(key)
            }
            await self.clients.claim()
        })(),
    )
})

async function savedFile(request, url) {
    const path = url.pathname + url.search
    const range = request.headers.get('Range')
    const openingPDF = !range && request.headers.get('X-Quilt-Reader') === 'pdf'
    const response = await cachedResponse(path, openingPDF, range)
    if (response) {
        if (!range || response.status !== 200) return { response }
        const blob = await response.blob()
        const match = /^bytes=(\d*)-(\d*)$/.exec(range)
        if (!match) return { response: await fetch(request) }
        const start = match[1] ? +match[1] : Math.max(0, blob.size - Number(match[2]))
        const end = match[1] && match[2] ? Math.min(Number(match[2]), blob.size - 1) : blob.size - 1
        if (start > end)
            return {
                response: new Response(null, {
                    status: 416,
                    headers: { 'Content-Range': 'bytes */' + blob.size },
                }),
            }
        return {
            response: new Response(blob.slice(start, end + 1), {
                status: 206,
                headers: {
                    'Content-Range': 'bytes ' + start + '-' + end + '/' + blob.size,
                    'Content-Type': blob.type,
                    'Content-Length': String(end - start + 1),
                    'Accept-Ranges': 'bytes',
                },
            }),
        }
    }
    const network = await fetch(request)
    // PDF.js may request ranges in parallel with the full stream. Never
    // promote a fragment, response to a download link or mismatched version.
    const version = /^\?v=\d+-(\d+)$/.exec(url.search)
    if (
        openingPDF &&
        version &&
        network.status === 200 &&
        network.body &&
        network.headers.get('Content-Type') === 'application/pdf' &&
        !network.headers.has('Content-Range') &&
        Number(network.headers.get('Content-Length')) === Number(version[1]) &&
        typeof TransformStream !== 'undefined'
    ) {
        return {
            response: network,
            stored: rememberFile(path, network.clone().body, Number(version[1]), 'application/pdf'),
        }
    }
    return { response: network }
}

async function cached(key, request) {
    const cache = await caches.open(key)
    const hit = await cache.match(request)
    if (hit) return hit
    const response = await fetch(request)
    if (response.ok && response.status === 200) {
        await cache.put(request, response.clone()).catch(() => {})
    }
    return response
}
self.addEventListener('fetch', (event) => {
    const req = event.request
    const url = new URL(req.url)
    if (req.method !== 'GET' || url.origin !== self.location.origin) return
    if (url.pathname === '/install') {
        event.respondWith(fetch(req).catch(() => cached(VERSION, '/')))
    } else if (url.pathname === '/') event.respondWith(cached(VERSION, '/'))
    else if (
        url.pathname.startsWith('/assets/') ||
        url.pathname.startsWith('/pdfjs/') ||
        SHELL.includes(url.pathname)
    )
        event.respondWith(cached(VERSION, req))
    else if (/^\/api\/items\/[^/]+\/cover$/.test(url.pathname))
        event.respondWith(cached('kavita-covers-v1', req))
    else if (/^\/api\/items\/[^/]+\/(file|pages)(\/\d+)?$/.test(url.pathname)) {
        const file = savedFile(req, url)
        event.respondWith(file.then(({ response }) => response))
        event.waitUntil(file.then(({ stored }) => stored).catch(() => {}))
    }
})

// Keep the current version while reading. An explicit reload accepts the update.
self.addEventListener('message', (event) => {
    if (event.data === 'activate-update') event.waitUntil(self.skipWaiting())
})
