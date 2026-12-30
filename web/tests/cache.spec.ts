import { test, expect, type Page } from '@playwright/test'
import { fileURL, type Item } from '../src/types'

const day = 86400_000

// Age only disposable copies. The service worker and the page have separate
// clocks, so changing a document's clock alone would not exercise both paths.
async function record(page: Page, item: Item, age = 0) {
  return page.evaluate(
    async ({ url, age }) => {
      const db = await new Promise<IDBDatabase>((resolve, reject) => {
        const req = indexedDB.open('kavita-auto-v1')
        req.onsuccess = () => resolve(req.result)
        req.onerror = () => reject(req.error)
      })
      try {
        if (!db.objectStoreNames.contains('access')) return null
        const tx = db.transaction('access', age ? 'readwrite' : 'readonly')
        const store = tx.objectStore('access')
        const req = store.get(url)
        req.onsuccess = () => {
          if (age && req.result) store.put({ ...req.result, used: Date.now() - age }, url)
        }
        await new Promise<void>((resolve, reject) => {
          tx.oncomplete = () => resolve()
          tx.onabort = () => reject(tx.error)
        })
        return req.result ?? null
      } finally {
        db.close()
      }
    },
    { url: fileURL(item), age },
  )
}

test.beforeEach(async ({ page, baseURL }) => {
  test.skip(
    process.env.DISPOSABLE_DB !== '1' ||
      !baseURL ||
      !['127.0.0.1', 'localhost'].includes(new URL(baseURL).hostname),
    'Requires a disposable local library',
  )
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/')
  await expect
    .poll(() => page.evaluate(() => navigator.serviceWorker?.controller?.state), { timeout: 15000 })
    .toBe('activated')
})

async function fixture(page: Page, format: Item['format'], long = false) {
  const items: Item[] = (await (await page.request.get('/api/library')).json()).items
  const book = items.find(
    (b) =>
      b.format === format &&
      b.bytes < 15_000_000 &&
      b.pages > 0 &&
      (format === 'epub' || format === 'pdf' || (long ? b.pages > 12 : b.pages === 3)),
  )
  test.skip(!book, 'Requires a small ' + format + ' fixture' + (long ? ' with more than 12 pages' : ''))
  return book!
}

async function open(page: Page, b: Item) {
  await page.goto('/#home?read=' + b.id)
  const dialog = page.locator('dialog.kr')
  if (b.format === 'epub')
    await expect(dialog.getByRole('button', { name: 'Go to section' })).toContainText('Page ', {
      timeout: 12000,
    })
  else
    await expect(
      dialog.locator(b.format === 'pdf' ? 'canvas' : '[data-kr-page] img').first(),
    ).toBeVisible({ timeout: 12000 })
  return dialog
}

for (const format of ['epub', 'pdf', 'cbz', 'cbr'] as const) {
  test(format + ' reopens offline for a rolling week, then expires', async ({ page, context }) => {
    const b = await fixture(page, format)
    const dialog = await open(page, b)
    if (format === 'cbz' || format === 'cbr') {
      const next = dialog.getByRole('button', { name: 'Next page' })
      for (let i = 2; i <= b.pages; i++) {
        await next.click()
        await expect(dialog.locator('[data-kr-page="' + i + '"] img')).toBeVisible()
      }
    }
    await expect
      .poll(async () => {
        const e = await record(page, b)
        return !!e && e.bytes > 0 && (!e.pages || e.loaded === b.pages)
      })
      .toBe(true)
    await dialog.getByRole('button', { name: 'Close reader' }).click()
    await page.goto('/#offline')
    await expect(page.locator('.grid .tile-body')).toHaveCount(1)
    await expect(page.locator('.grid .tile-body time')).toContainText('Offline until')
    await record(page, b, 6 * day)
    await context.setOffline(true)
    await page.reload({ waitUntil: 'domcontentloaded' })
    await expect(page.locator('.grid .tile-body')).toHaveCount(1)
    if (format === 'pdf') {
      const range = await page.evaluate(async (url) => {
        const r = await fetch(url, { headers: { Range: 'bytes=0-3' } })
        return [r.status, await r.text()]
      }, fileURL(b))
      expect(range).toEqual([206, '%PDF'])
      expect((await record(page, b)).used).toBeLessThan(Date.now() - 5 * day)
    }
    const reopened = await open(page, b)
    await expect.poll(async () => (await record(page, b))?.used || 0).toBeGreaterThan(Date.now() - day)
    await reopened.getByRole('button', { name: 'Close reader' }).click()
    await record(page, b, 7 * day + 1000)
    await page.goto('/#offline')
    await page.reload({ waitUntil: 'domcontentloaded' })
    await expect(page.locator('main h1')).toContainText('Saved offline')
    await expect.poll(() => record(page, b)).toBeNull()
    await expect(page.locator('.grid .tile-body')).toHaveCount(0)
    const key = fileURL(b)
    expect(
      await page.evaluate(
        async (url) => !!(await caches.match(url, { cacheName: 'kavita-auto-v1' })),
        key,
      ),
    ).toBe(false)
  })
}

test('only a complete comic appears offline', async ({ page }) => {
  const b = await fixture(page, 'cbz', true)
  const dialog = await open(page, b)
  await expect.poll(async () => (await record(page, b))?.loaded || 0).toBeGreaterThan(0)
  expect((await record(page, b)).loaded).toBeLessThan(b.pages)
  await dialog.getByRole('button', { name: 'Close reader' }).click()
  await page.goto('/#offline')
  await expect(page.locator('main h1')).toContainText('Saved offline')
  await expect(page.locator('.grid .tile-body')).toHaveCount(0)
})

test('PDF ranges, ordinary downloads, and wrong-size responses do not populate the reader cache', async ({
  page,
}) => {
  const b = await fixture(page, 'pdf')
  const wrong = { ...b, bytes: b.bytes + 1 }
  const requests = await page.evaluate(
    async ([url, mismatch]) => {
      const reader = { 'X-Quilt-Reader': 'pdf' }
      const read = async (path: string, headers: Record<string, string>) => {
        const response = await fetch(path, { headers, cache: 'no-store' })
        return [response.status, (await response.arrayBuffer()).byteLength]
      }
      return [
        await read(url, { ...reader, Range: 'bytes=0-3' }),
        await read(url, {}),
        await read(mismatch, reader),
      ]
    },
    [fileURL(b), fileURL(wrong)],
  )
  expect(requests).toEqual([
    [206, 4],
    [200, b.bytes],
    [200, b.bytes],
  ])
  expect(await record(page, b)).toBeNull()
  expect(await record(page, wrong)).toBeNull()
})

test('the worker refuses expired files even while the shelf is asleep', async ({ page, context }) => {
  const b = await fixture(page, 'pdf')
  const dialog = await open(page, b)
  await expect.poll(() => record(page, b)).not.toBeNull()
  await dialog.getByRole('button', { name: 'Close reader' }).click()
  await expect(page.locator('dialog.kr')).toHaveCount(0)
  await record(page, b, 7 * day + 1000)
  await context.setOffline(true)
  const served = await page.evaluate(async (url) => {
    try {
      return (await fetch(url, { cache: 'no-store', headers: { 'X-Quilt-Reader': 'pdf' } })).ok
    } catch {
      return false
    }
  }, fileURL(b))
  expect(served).toBe(false)
})

test('the shelf checks for evicted files before listing a local copy', async ({ page, context }) => {
  const b = await fixture(page, 'epub')
  const dialog = await open(page, b)
  await expect.poll(() => record(page, b)).not.toBeNull()
  await dialog.getByRole('button', { name: 'Close reader' }).click()
  await page.goto('/#offline')
  await expect(page.locator('.grid .tile-body')).toHaveCount(1)
  expect(
    await page.evaluate(async (url) => (await caches.open('kavita-auto-v1')).delete(url), fileURL(b)),
  ).toBe(true)
  await context.setOffline(true)
  await page.reload({ waitUntil: 'domcontentloaded' })
  await expect(page.locator('main h1')).toContainText('Saved offline')
  await expect(page.locator('.grid .tile-body')).toHaveCount(0)
})

test('a large PDF supports offline seeks, pinning in place, and removal', async ({ page, context }) => {
  const items: Item[] = (await (await page.request.get('/api/library')).json()).items
  const b = items.find(
    (book) => book.format === 'pdf' && book.pages > 0 && book.bytes >= 16 * 1024 * 1024,
  )
  test.skip(!b, 'Requires a large PDF')
  if (!b) return
  const dialog = await open(page, b)
  await expect.poll(async () => (await record(page, b))?.blocks?.kept, { timeout: 30000 }).toBe(false)
  await dialog.getByRole('button', { name: 'Close reader' }).click()
  await context.setOffline(true)
  await page.goto('/#home?item=' + b.id)
  await page.reload({ waitUntil: 'domcontentloaded' })
  const detail = page.locator('dialog.details')
  await expect(detail.getByText(/Offline until/)).toBeVisible()
  const seek = await page.evaluate(async (url) => {
    const r = await fetch(url, { headers: { Range: 'bytes=4194300-4194310' } })
    return [r.status, r.headers.get('Content-Range'), (await r.arrayBuffer()).byteLength]
  }, fileURL(b))
  expect(seek).toEqual([206, 'bytes 4194300-4194310/' + b.bytes, 11])
  await detail.getByRole('button', { name: 'Save offline' }).click()
  await expect(detail.getByRole('button', { name: 'Remove offline copy' })).toBeVisible()
  expect((await record(page, b, 8 * day)).blocks.kept).toBe(true)
  await page.reload({ waitUntil: 'domcontentloaded' })
  await expect(detail.getByRole('button', { name: 'Remove offline copy' })).toBeVisible()
  await detail.locator('.primary').click()
  await expect(dialog.locator('canvas').first()).toBeVisible({ timeout: 12000 })
  await dialog.getByRole('button', { name: 'Close reader' }).click()
  await detail.getByRole('button', { name: 'Remove offline copy' }).click()
  await expect(detail.getByRole('button', { name: 'Save offline' })).toBeVisible()
  expect(await record(page, b)).toBeNull()
})

test('a temporary copy can be kept while offline and is no longer subject to expiry', async ({
  page,
  context,
}) => {
  const b = await fixture(page, 'epub')
  const dialog = await open(page, b)
  await expect.poll(() => record(page, b)).not.toBeNull()
  await dialog.getByRole('button', { name: 'Close reader' }).click()
  await context.setOffline(true)
  await page.goto('/#home?item=' + b.id)
  const detail = page.locator('dialog.details')
  await expect(detail.getByText(/Offline until/)).toBeVisible()
  await detail.getByRole('button', { name: 'Save offline' }).click()
  await expect(detail.getByRole('button', { name: 'Remove offline copy' })).toBeVisible()
  await expect.poll(() => record(page, b)).toBeNull()
  await page.reload({ waitUntil: 'domcontentloaded' })
  await expect(detail.getByRole('button', { name: 'Remove offline copy' })).toBeVisible()
  await detail.locator('.primary').click()
  await expect(dialog.getByRole('button', { name: 'Go to section' })).toContainText('Page ')
  expect(await record(page, b)).toBeNull()
})
