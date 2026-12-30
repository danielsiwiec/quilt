import { cp, readFile, writeFile, readdir } from 'node:fs/promises'
import { createHash } from 'node:crypto'
import { gzipSync } from 'node:zlib'
import sharp from 'sharp'
import { build } from 'vite'

const manifest = JSON.parse(await readFile('dist/manifest.webmanifest', 'utf8'))
const touchIcons = [120, 152, 167, 180].map((width) => ({
    src: '/quilt-' + width + '.png',
    sizes: width + 'x' + width,
}))
const icons = [...touchIcons, ...manifest.icons]
for (const { src, sizes, purpose } of icons) {
    const width = parseInt(sizes, 10)
    // Allow circular launchers to crop the corners without clipping the book.
    const scale = purpose === 'maskable' ? 0.62 : 0.8
    const art = await sharp('public/quilt.svg', { density: 512 })
        .resize(Math.round(width * scale))
        .png()
        .toBuffer()
    await sharp({ create: { width, height: width, channels: 3, background: '#fff4dc' } })
        .composite([{ input: art }])
        .removeAlpha()
        .png()
        .toFile('dist' + src)
}
// Support Apple's conventional discovery paths and older installed web clips
// that might request the pre-rename URLs again.
for (const { src, sizes } of touchIcons) {
    await cp('dist' + src, 'dist/apple-touch-icon-' + sizes + '.png')
}
for (const name of ['apple-touch-icon.png', 'apple-touch-icon-precomposed.png', 'icon-180.png']) {
    await cp('dist/quilt-180.png', 'dist/' + name)
}
await cp('dist/quilt-192.png', 'dist/icon-192.png')
await cp('dist/quilt-maskable.png', 'dist/icon-512.png')
await cp('dist/quilt.svg', 'dist/mark.svg')

// /install uses fresh HTML and a distinct manifest request even when an older
// worker still serves its cached / and /manifest.webmanifest. Keep id and
// start_url unchanged, so a new Home Screen icon launches the same app.
const html = await readFile('dist/index.html', 'utf8')
await writeFile(
    'dist/install.html',
    html.replace('href="/manifest.webmanifest"', 'href="/manifest.webmanifest?install=quilt"'),
)
for (const folder of ['cmaps', 'standard_fonts', 'wasm', 'iccs']) {
    await cp('node_modules/pdfjs-dist/' + folder, 'dist/pdfjs/' + folder, { recursive: true })
}
// Precache even the lazy reader chunks. An offline launch can then open a book
// that was saved on the shelf without first opening its reader.
const shell = ['/', '/manifest.webmanifest', '/quilt.svg', ...icons.map(({ src }) => src)]
for (const folder of ['assets', 'pdfjs/standard_fonts', 'pdfjs/wasm', 'pdfjs/iccs']) {
    for (const file of await readdir('dist/' + folder)) {
        if (!/LICENSE|\.map$/.test(file)) shell.push('/' + folder + '/' + file)
    }
}
// Bundle the same cache policy into the page and the classic service worker.
const worker = await build({
    configFile: false,
    logLevel: 'error',
    build: {
        target: ['es2022', 'safari17'],
        lib: { entry: 'sw.js', name: 'QuiltWorker', formats: ['iife'] },
        write: false,
    },
})
const sw = (Array.isArray(worker) ? worker[0] : worker).output[0].code
const digest = createHash('sha256').update(sw).update(JSON.stringify(shell))
for (const path of shell) {
    const file = 'dist' + (path === '/' ? '/index.html' : path)
    const bytes = await readFile(file)
    digest.update(bytes)
    if (/\.(m?js|css|wasm)$/.test(file)) {
        await writeFile(file + '.gz', gzipSync(bytes, { level: 9 }))
    }
}
const version = digest.digest('hex').slice(0, 12)
await writeFile(
    'dist/sw.js',
    'const SHELL = ' + JSON.stringify(shell) + ';\nconst VERSION = "shell-' + version + '";\n' + sw,
)
