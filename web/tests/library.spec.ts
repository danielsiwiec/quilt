import { expect, test } from '@playwright/test'
import type { Item } from '../src/types'

test('library views, single-book actions, genre filters and mobile navigation', async ({ page }) => {
  const { items } = (await (await page.request.get('/api/library')).json()) as { items: Item[] }
  const book = items.find(
    (b) => b.kind === 'book' && !b.series && b.genres.length && b.title.length < 40,
  )
  test.skip(!book, 'Needs a standalone book with genres')
  if (!book) return
  await page.goto('/')
  const search = page.getByRole('searchbox')
  await search.fill(book.title)
  await page
    .locator('.grid .tile-body')
    .getByText(book.title.split(': ')[0], { exact: true })
    .first()
    .click()
  const detail = page.locator('dialog.details')
  await expect(detail.locator('h1')).toHaveText(book.title)
  await expect(detail.locator('.detail-buttons .primary')).toBeVisible()
  await expect(detail.locator('.detail-info .series-link')).toHaveCount(0)
  await detail.locator('.tags button').first().click()
  await expect(page.locator('main h1')).toContainText(book.genres[0])
  for (const width of [375, 820, 1440]) {
    await page.setViewportSize({ width, height: 860 })
    await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth)).toBe(width)
    await page
      .locator(width === 1440 ? '.primary-nav' : '.bottom')
      .getByRole('button', { name: 'Home', exact: true })
      .click()
    await expect(page.locator('.shelf').first()).toBeVisible()
    if (width < 1440) await page.locator('.bottom').getByRole('button', { name: 'More' }).click()
    else await page.getByRole('button', { name: 'Library shortcuts' }).click()
    await page.locator('.menu .side-nav').getByRole('button', { name: 'Books' }).click()
    await expect(page.locator('.grid')).toBeVisible()
    await page.getByLabel('Filter by format').selectOption(book.format)
    await page.getByLabel('Sort by').selectOption('Author')
    await expect(page.locator('.grid .tile').first()).toBeVisible()
  }
})

test('install shell, pin an EPUB, open it after an offline reload, and remove the copy', async ({
  page,
  context,
}) => {
  const { items } = (await (await page.request.get('/api/library')).json()) as { items: Item[] }
  const book = items.find((b) => b.format === 'epub' && b.state.progress.location?.startsWith('//body/'))
  test.skip(!book, 'Needs a resumable EPUB and a production build')
  if (!book) return
  await page.goto('/#home?item=' + book.id)
  await expect
    .poll(() => page.evaluate(() => navigator.serviceWorker?.controller?.state), { timeout: 15000 })
    .toBe('activated')
  const detail = page.locator('dialog.details')
  await detail.getByRole('button', { name: 'Save offline' }).click()
  await expect(detail.getByRole('button', { name: 'Remove offline copy' })).toBeVisible({
    timeout: 15000,
  })
  await page.locator('.details .close').click()
  await expect(detail).toHaveCount(0)
  await context.setOffline(true)
  await page.reload({ waitUntil: 'domcontentloaded' })
  // An immediate shortcut while a cached shell is still starting must win.
  await page.goto('/#offline')
  await expect(page.locator('main h1')).toContainText('Saved offline')
  await page.locator('.grid .tile-body').first().click()
  await detail.locator('.primary').click()
  const reader = page.locator('dialog.kr')
  await expect(reader.getByRole('button', { name: 'Go to section' })).toContainText('Page ', {
    timeout: 12000,
  })
  await reader.getByRole('button', { name: 'Close reader' }).click()
  await detail.getByRole('button', { name: 'Remove offline copy' }).click()
  await expect(detail.getByRole('button', { name: 'Save offline' })).toBeVisible()
})

test('PDF reopens offline with its text layer and worker', async ({ page, context }) => {
  const { items } = (await (await page.request.get('/api/library')).json()) as { items: Item[] }
  const book = items.find(
    (b) =>
      b.format === 'pdf' &&
      b.bytes < 10_000_000 &&
      b.state.progress.page > 10 &&
      b.state.progress.fraction < 1,
  )
  test.skip(!book, 'Needs an in-progress PDF under 10 MB')
  if (!book) return
  await page.goto('/#home?item=' + book.id)
  await expect
    .poll(() => page.evaluate(() => navigator.serviceWorker?.controller?.state), { timeout: 15000 })
    .toBe('activated')
  const detail = page.locator('dialog.details')
  await detail.getByRole('button', { name: 'Save offline' }).click()
  await expect(detail.getByRole('button', { name: 'Remove offline copy' })).toBeVisible({
    timeout: 20000,
  })
  await context.setOffline(true)
  await page.reload({ waitUntil: 'domcontentloaded' })
  await detail.locator('.primary').click()
  const reader = page.locator('dialog.kr')
  await expect(reader.locator('[data-kr-page="' + book.state.progress.page + '"] canvas')).toBeVisible({
    timeout: 12000,
  })
  await reader.getByRole('button', { name: 'Next page' }).click()
  await expect(
    reader.locator('[data-kr-page="' + (book.state.progress.page + 1) + '"] canvas'),
  ).toBeVisible()
  await page.waitForTimeout(650)
  await expect
    .poll(() =>
      page.evaluate(async () => {
        const db = await new Promise<IDBDatabase>((resolve) => {
          const r = indexedDB.open('kavita')
          r.onsuccess = () => resolve(r.result)
        })
        const r = db.transaction('outbox').objectStore('outbox').count()
        return await new Promise<number>((resolve) => {
          r.onsuccess = () => resolve(r.result)
        })
      }),
    )
    .toBeGreaterThan(0)
})

test('replays a saved shelf change after an offline restart', async ({ page, context }) => {
  test.skip(process.env.DISPOSABLE_DB !== '1', 'Requires a disposable writable server')
  const list = async () => (await (await page.request.get('/api/library')).json()).items as Item[]
  const book = (await list()).find((b) => b.kind === 'book' && !b.state.wanted)!
  await page.goto('/#home?item=' + book.id)
  await expect
    .poll(() => page.evaluate(() => navigator.serviceWorker?.controller?.state))
    .toBe('activated')
  const toggle = page.locator('.details button[aria-pressed]')
  await expect(toggle).toHaveAttribute('aria-pressed', 'false')
  await context.setOffline(true)
  await toggle.click()
  await expect(toggle).toHaveAttribute('aria-pressed', 'true')
  await expect(page.locator('.offline')).toBeVisible()
  await page.reload({ waitUntil: 'domcontentloaded' })
  await expect(toggle).toHaveAttribute('aria-pressed', 'true')
  await context.setOffline(false)
  await expect.poll(async () => (await list()).find((i) => i.id === book.id)?.state.wanted).toBe(true)
  await toggle.click()
  await expect.poll(async () => (await list()).find((i) => i.id === book.id)?.state.wanted).toBe(false)
})

test('pinned comics turn pages without a connection', async ({ page, context }) => {
  const { items } = (await (await page.request.get('/api/library')).json()) as { items: Item[] }
  const book = items.find((b) => b.format === 'cbz' && b.pages >= 3 && b.bytes < 11_000_000)
  test.skip(!book, 'Needs a CBZ with at least 3 pages under 11 MB')
  if (!book) return
  await page.goto('/#home?item=' + book.id)
  await expect
    .poll(() => page.evaluate(() => navigator.serviceWorker?.controller?.state), { timeout: 15000 })
    .toBe('activated')
  const detail = page.locator('dialog.details')
  await detail.getByRole('button', { name: 'Save offline' }).click()
  await expect(detail.getByRole('button', { name: 'Remove offline copy' })).toBeVisible({
    timeout: 30000,
  })
  await context.setOffline(true)
  await page.reload({ waitUntil: 'domcontentloaded' })
  await detail.locator('.primary').click()
  const reader = page.locator('dialog.kr')
  await expect(reader.locator('[data-kr-page="1"] img')).toBeVisible()
  await reader.getByRole('button', { name: 'Next page' }).click()
  await expect(reader.locator('[data-kr-page="2"] img')).toBeVisible()
})
