import { test, expect, type Page } from '@playwright/test'
import type { Item } from '../src/types'

test.use({ serviceWorkers: 'block' })

const title = (id: string, name: string, options: Partial<Item> = {}): Item => ({
  id,
  title: name,
  kind: 'book',
  format: 'epub',
  author: 'Author',
  pages: 100,
  bytes: 1024 * 1024,
  modified: 1,
  added: 1,
  genres: ['Fiction', 'Fantasy', 'Humor'],
  state: { wanted: false, progress: { page: 0, fraction: 0, updated: 0 } },
  ...options,
})
const books = [
  title('single', 'By itself'),
  title('last', 'Volume Three', { series: 'The Fleet', number: 3 }),
  title('first', 'Volume One', { series: 'The Fleet', number: 1 }),
  title('second', 'Volume Two', { series: 'The Fleet', number: 2, format: 'pdf' }),
  title('old', 'Gazette - 2023-12-03', {
    kind: 'magazine',
    series: 'Gazette',
    format: 'pdf',
    added: 22,
  }),
  title('current', 'Gazette - 2026-01-01', {
    kind: 'magazine',
    series: 'Gazette',
    format: 'pdf',
    added: 11,
  }),
  title('comic7', 'The Fleet #7', {
    kind: 'comic',
    series: 'The Fleet',
    format: 'cbz',
    number: 7,
    added: 21,
  }),
  title('comic8', 'The Fleet #8', {
    kind: 'comic',
    series: 'The Fleet',
    format: 'cbz',
    number: 8,
    added: 12,
  }),
  title('annual', 'Annual #1', { kind: 'comic', series: 'Annual', format: 'cbr', number: 1 }),
]
const targets = {
  configured: true,
  sizeLimit: 3 * 1024 * 1024,
  history: [],
  devices: [
    { id: 'a'.repeat(32), name: 'Tablet', platform: 'Kindle', addressHint: 'a•••@example.org' },
    { id: 'b'.repeat(32), name: 'Other reader', platform: 'Custom', addressHint: 'b•••@example.com' },
  ],
}

// No API request reaches the live app, even if BASE_URL points at a real library.
async function setup(page: Page, reply = 'accepted') {
  const sent: { deviceId: string; itemIds: string[]; requestId: string }[] = []
  await page.route('**/api/**', async (r) => {
    const path = new URL(r.request().url()).pathname
    if (path === '/api/library') return r.fulfill({ json: { items: books, notes: [], genres: [] } })
    if (path === '/api/readers') return r.fulfill({ json: { enabled: true, readers: [] } })
    if (path === '/api/email/devices') return r.fulfill({ json: targets })
    if (path === '/api/email/send') {
      sent.push(r.request().postDataJSON())
      return r.fulfill({ status: reply === 'accepted' ? 200 : 502, json: { status: reply } })
    }
    if (path.endsWith('/cover'))
      return r.fulfill({
        contentType: 'image/svg+xml',
        body: '<svg viewBox="0 0 2 3" xmlns="http://www.w3.org/2000/svg"><path d="M0 0h2v3H0z"/></svg>',
      })
    return r.abort()
  })
  return sent
}

const homeTitles = [
  'Continue reading',
  'Want to read',
  'Latest magazines',
  'Book series',
  'Recently added',
  'Best rated',
  'Comics',
  'Fiction',
  'Fantasy',
  'Humor',
  'History',
]

async function homeLibrary(page: Page) {
  await setup(page)
  const catalog = {
    items: [
      ...books,
      title('reading', 'In progress', {
        genres: ['History', 'Mystery'],
        rating: 84,
        state: { wanted: true, progress: { page: 5, fraction: 0.3, updated: 5 } },
      }),
    ],
    genres: ['Fiction', 'Fantasy', 'Humor', 'History', 'Mystery'],
    notes: [],
  }
  await page.route('**/api/library', (route) => route.fulfill({ json: catalog }))
  return catalog
}

test('Home shelves move by arrow or keyboard, survive reload and reset on a phone', async ({ page }) => {
  await homeLibrary(page)
  await page.setViewportSize({ width: 375, height: 812 })
  await page.goto('/')
  const headings = page.locator('.shelf h2')
  const order = page.locator('.home-order strong')
  const button = (name: string) => page.getByRole('button', { name, exact: true })
  await expect(headings).toHaveText(homeTitles)
  await button('Settings').click()
  const open = page.locator('.setting-nav').getByRole('button', { name: /^Home shelves/ })
  await open.click()
  await expect(page).toHaveURL(/#settings\/home$/)
  await expect(page).toHaveTitle('Home shelves · Quilt')
  await expect(order).toHaveText(homeTitles)
  await expect(button('Move Continue reading up')).toBeDisabled()
  await expect(button('Move History down')).toBeDisabled()
  await expect(button('Reset order')).toBeDisabled()
  await button('Move Continue reading down').click()
  await expect(button('Move Continue reading down')).toBeFocused()
  await page.keyboard.press('Enter')
  const moved = [homeTitles[1], homeTitles[2], homeTitles[0], ...homeTitles.slice(3)]
  await expect(order).toHaveText(moved)
  await expect(page.getByRole('status')).toContainText('Continue reading moved to position 3 of 11')
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth)).toBe(375)
  await button('Quilt home').click()
  await expect(headings).toHaveText(moved)
  await page.reload()
  await expect(headings).toHaveText(moved)
  await button('View all Latest magazines').click()
  await expect(page).toHaveURL(/#magazine$/)
  await page.goto('/#settings/home')
  await expect(order).toHaveText(moved)
  await button('Reset order').click()
  await expect(order).toHaveText(homeTitles)
  await button('Quilt home').click()
  await page.reload()
  await expect(headings).toHaveText(homeTitles)
})

test('dragging a genre moves only that shelf and follows its name through catalog changes', async ({
  page,
}) => {
  const catalog = await homeLibrary(page)
  await page.setViewportSize({ width: 820, height: 1180 })
  await page.goto('/#settings/home')
  const grips = page.locator('.shelf-grip')
  const labels = page.locator('.home-order strong')
  await expect(labels).toHaveText(homeTitles)
  await grips.nth(8).hover()
  await page.mouse.down()
  await grips.first().hover()
  await page.keyboard.press('Escape')
  await page.mouse.up()
  await expect(labels).toHaveText(homeTitles)
  await grips.nth(8).dragTo(grips.first())
  const moved = ['Fantasy', ...homeTitles.filter((name) => name !== 'Fantasy')]
  await expect(labels).toHaveText(moved)
  await page.getByRole('button', { name: 'Quilt home' }).click()
  const headings = page.locator('.shelf h2')
  await expect(headings).toHaveText(moved)
  await page.getByRole('button', { name: 'View all Fantasy' }).click()
  await expect(page).toHaveURL(/#genre\?filter=Fantasy$/)
  await expect(page.locator('main h1')).toContainText('Fantasy')
  catalog.genres = ['Mystery', 'Fantasy', 'History', 'Fiction', 'Humor']
  await page.goto('/#home')
  await page.reload()
  await expect(headings).toHaveText([...moved.filter((name) => name !== 'Humor'), 'Mystery'])
  catalog.genres = ['Mystery', 'Fantasy', 'Humor', 'Fiction', 'History']
  await page.reload()
  await expect(headings).toHaveText([...moved.slice(0, -1), 'Mystery'])
})

test('Home ignores invalid preferences and keeps slots for empty shelves', async ({ page }) => {
  const catalog = await homeLibrary(page)
  const reading = catalog.items.pop()!
  await page.goto('/#settings/home')
  const headings = page.locator('.shelf h2')
  const labels = page.locator('.home-order strong')
  await expect(labels).toHaveCount(10)
  await expect(page.locator('.home-order li').first()).toContainText('Empty')
  await page.getByRole('button', { name: 'Move Continue reading down' }).click()
  await page.getByRole('button', { name: 'Quilt home' }).click()
  await expect(headings).toHaveText([
    'Latest magazines',
    'Book series',
    'Recently added',
    'Comics',
    'Fiction',
    'Fantasy',
    'Humor',
  ])
  catalog.items.push(reading)
  await page.reload()
  await expect(headings).toHaveText([homeTitles[1], homeTitles[0], ...homeTitles.slice(2)])
  await page.evaluate(() =>
    localStorage.setItem('reader.homeOrder', '["comic","comic",null,42,"removed","genre:Old"]'),
  )
  await page.reload()
  await expect(headings).toHaveText(['Comics', ...homeTitles.filter((name) => name !== 'Comics')])
  await page.evaluate(() => localStorage.setItem('reader.homeOrder', 'invalid'))
  await page.reload()
  await expect(headings).toHaveText(homeTitles)
})

test('a blocked storage write keeps the current layout and warns that it is temporary', async ({
  page,
}) => {
  await homeLibrary(page)
  await page.addInitScript(() => {
    const original = Storage.prototype.setItem
    Storage.prototype.setItem = function (key, value) {
      if (key === 'reader.homeOrder') throw new DOMException('Storage full', 'QuotaExceededError')
      original.call(this, key, value)
    }
  })
  await page.goto('/#settings/home')
  await page.getByRole('button', { name: 'Move Want to read up' }).click()
  await expect(page.getByRole('alert')).toContainText('This order lasts until you reload')
  await page.getByRole('button', { name: 'Quilt home' }).click()
  await expect(page.locator('.shelf h2').first()).toHaveText('Want to read')
  await page.reload()
  await expect(page.locator('.shelf h2')).toHaveText(homeTitles)
})

test('back navigation restores the horizontal position to the correct shelf after reordering', async ({
  page,
}) => {
  await homeLibrary(page)
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/')
  const fiction = page.locator('.strip[data-shelf="genre:Fiction"]')
  const fantasy = page.locator('.strip[data-shelf="genre:Fantasy"]')
  await fiction.evaluate((row) => (row.scrollLeft = row.scrollWidth))
  const left = () => fiction.evaluate((row) => row.scrollLeft)
  await expect.poll(left).toBeGreaterThan(100)
  await page.getByRole('button', { name: 'Settings', exact: true }).click()
  await page
    .locator('.setting-nav')
    .getByRole('button', { name: /^Home shelves/ })
    .click()
  await page.getByRole('button', { name: 'Move Fantasy up' }).click()
  await page.goBack()
  await page.goBack()
  await expect(page.locator('.shelf h2').nth(7)).toHaveText('Fantasy')
  await expect.poll(left).toBeGreaterThan(100)
  await expect.poll(() => fantasy.evaluate((row) => row.scrollLeft)).toBe(0)
})

test('series group by kind, use actual covers in order, and keep search and single books independent', async ({
  page,
}) => {
  await setup(page)
  await page.setViewportSize({ width: 393, height: 852 })
  await page.goto('/#all')
  await page.locator('.tags').getByRole('button', { name: 'Books', exact: true }).click()
  const grid = page.locator('.grid')
  await expect(grid.locator('.tile')).toHaveCount(2)
  const stack = grid.locator('.stack')
  await expect(stack.locator('img')).toHaveCount(3)
  await expect(stack.locator('img').last()).toHaveAttribute('src', /first\/cover/)
  await grid.getByRole('button', { name: /^By itself/ }).click()
  await expect(page.locator('.details .detail-info .series-link')).toHaveCount(0)
  await page.getByRole('button', { name: 'Close', exact: true }).click()
  await grid.getByRole('button', { name: /^The Fleet 3 books/ }).click()
  await expect(grid.locator('.tile-body')).toHaveCount(3)
  await expect(grid.locator('.tile-body > strong').first()).toContainText('Volume One')
  await page.locator('.series-actions').getByRole('button', { name: 'Books' }).click()
  await page.getByRole('button', { name: 'Browse book series' }).click()
  await page.getByRole('navigation', { name: 'Series type' }).getByText('All', { exact: true }).click()
  await expect(grid.locator('.tile')).toHaveCount(4)
  await page.getByRole('navigation', { name: 'Series type' }).getByText('Comics').click()
  await expect(grid.locator('.tile')).toHaveCount(2)
  await expect(grid.locator('.stack')).toHaveCount(0)
  const comic = grid.getByRole('button', { name: /^The Fleet 2 issues/ })
  await expect(comic.locator('img')).toHaveAttribute('src', /comic8\/cover/)
  await comic.click()
  await expect(grid.locator('.tile-body')).toHaveCount(2)
  await expect(grid.locator('.tile-body > strong').first()).toHaveText('The Fleet #8')
  await page.goto('/#magazine')
  const mag = grid.getByRole('button', { name: /^Gazette 2 issues/ })
  await expect(mag.locator('img')).toHaveAttribute('src', /current\/cover/)
  await mag.click()
  await expect(grid.locator('.tile-body > strong').first()).toHaveText('Jan 1, 2026')
  await page.getByRole('searchbox').fill('Volume two')
  await expect(grid.locator('.tile')).toHaveCount(1)
  await grid.getByRole('button', { name: /^Volume Two/ }).click()
  await expect(page.locator('.details h1')).toHaveText('Volume Two')
  await expect(page.locator('.details .tags button')).toHaveText(['Fiction', 'Fantasy', 'Humor'])
})

test('settings persist on the device, email requires confirmation, and double taps send once', async ({
  page,
}) => {
  const sent = await setup(page)
  await page.setViewportSize({ width: 375, height: 812 })
  await page.goto('/')
  await page.locator('.bottom').getByText('More').click()
  await page.locator('.menu').getByText('Settings').click()
  await page
    .locator('.setting-nav')
    .getByRole('button', { name: /^Reader/ })
    .click()
  await page.locator('.theme-options .kr-night').click()
  await page.getByRole('button', { name: 'Larger text' }).click()
  await page.getByRole('switch').click()
  await page.locator('.back-settings').click()
  await page.locator('.setting-nav').getByRole('button', { name: 'Recipients' }).click()
  await page.getByLabel('Default device').selectOption(targets.devices[1].id)
  await page.goto('/#settings/reader')
  await page.reload()
  await expect(page.locator('.theme-options .kr-night')).toHaveAttribute('aria-pressed', 'true')
  await expect(page.getByRole('switch')).toBeChecked()
  await expect(page.getByLabel(/reset text size/)).toHaveText('20 px')
  await page.goto('/#book?item=first')
  await page.getByRole('button', { name: 'Send to device' }).click()
  const dialog = page.getByRole('dialog', { name: 'Send to device' })
  await expect(dialog).toContainText('b•••@example.com')
  await expect(dialog).toContainText('Volume One')
  await expect(dialog).toContainText('EPUB · 1 MiB')
  await dialog.getByRole('button', { name: 'Cancel' }).click()
  await expect(dialog).toHaveCount(0)
  expect(sent).toEqual([])
  await page.getByRole('button', { name: 'Send to device' }).click()
  await dialog.getByText('Choose more in this series').click()
  await dialog.getByLabel('Volume Two').check()
  await dialog.getByLabel('Volume Three').check()
  const confirm = dialog.getByRole('button', { name: 'Send now' })
  await expect(confirm).toBeDisabled()
  await expect(dialog.getByRole('alert')).toContainText('less than 3 MiB')
  await dialog.getByLabel('Volume Three').uncheck()
  await expect(confirm).toBeEnabled()
  await confirm.evaluate((el: HTMLButtonElement) => {
    el.click()
    el.click()
  })
  await expect(dialog.getByRole('status')).toContainText('Email accepted')
  expect(sent).toEqual([
    {
      deviceId: targets.devices[1].id,
      itemIds: ['first', 'second'],
      requestId: expect.stringMatching(/^[a-f0-9]{32}$/),
    },
  ])
  await dialog.getByRole('button', { name: 'Done' }).click()
  await expect(page.locator('dialog.details:not(.send-dialog) h1')).toHaveText('Volume One')
})

test('preview protects Kindle, supports full series, shows errors and never queues offline', async ({
  page,
}) => {
  const sent = await setup(page, 'unknown')
  await page.goto('/#series?kind=comic&filter=The+Fleet')
  await page.getByRole('button', { name: 'Send to device' }).click()
  const dialog = page.getByRole('dialog', { name: 'Send to device' })
  await expect(dialog.getByRole('checkbox')).toHaveCount(2)
  await expect(dialog.getByRole('alert')).toContainText('EPUB and PDF')
  const confirm = dialog.getByRole('button', { name: 'Send now' })
  await expect(confirm).toBeDisabled()
  await dialog.getByLabel('Send to', { exact: true }).selectOption(targets.devices[1].id)
  await expect(confirm).toBeEnabled()
  await page.evaluate(() => window.dispatchEvent(new Event('offline')))
  await expect(confirm).toBeDisabled()
  await expect(dialog).toContainText('Nothing will be queued')
  await page.evaluate(() => window.dispatchEvent(new Event('online')))
  await expect(confirm).toBeEnabled()
  expect(sent).toEqual([])
  await confirm.click()
  await expect(dialog.getByRole('alert')).toContainText('Delivery was not confirmed')
  await expect(confirm).toBeDisabled()
  expect(sent).toHaveLength(1)
})

test('returning from a series restores the filters, pagination and scroll offset', async ({ page }) => {
  await setup(page)
  const items = Array.from({ length: 75 }, (_, i) => title('a' + i, 'Before ' + i)).concat(books)
  await page.route('**/api/library', (r) =>
    r.fulfill({ json: { items, notes: [], genres: [], unreadableEPUBs: ['Damaged title'] } }),
  )
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/#book')
  await page.getByLabel('Filter by format').selectOption('epub')
  await page.getByLabel('Sort by').selectOption('Title')
  await page
    .getByRole('button', { name: 'Show more' })
    .scrollIntoViewIfNeeded()
    .catch(() => {})
  const tile = page.getByRole('button', { name: /^The Fleet 3 books/ })
  await tile.scrollIntoViewIfNeeded()
  const before = await page.evaluate(() => window.scrollY)
  expect(before).toBeGreaterThan(2000)
  await tile.click()
  await page.locator('.series-actions').getByRole('button', { name: 'Books' }).click()
  await expect(page.getByLabel('Filter by format')).toHaveValue('epub')
  await expect(tile).toBeInViewport()
  await expect.poll(() => page.evaluate(() => window.scrollY)).toBe(before)
  await page.goto('/#settings/library')
  await page.getByText('1 unreadable EPUB skipped').click()
  await expect(page.locator('.setting-body')).toContainText('Damaged title')
})

test('cancelling an offline copy does not leave it marked as saved', async ({ page }) => {
  await setup(page)
  let release: () => void
  const waiting = new Promise<void>((resolve) => {
    release = resolve
  })
  await page.route('**/api/items/single/file*', async (route) => {
    await waiting
    await route
      .fulfill({ body: Buffer.alloc(1024), contentType: 'application/epub+zip' })
      .catch(() => {})
  })
  await page.goto('/#book?item=single')
  const detail = page.locator('.details')
  const save = detail.getByRole('button', { name: 'Save offline', exact: true })
  const request = page.waitForRequest((r) => r.url().includes('/single/file'))
  await save.click()
  await request
  await detail.getByRole('button', { name: /Cancel download/ }).click()
  release!()
  await expect(save).toBeVisible()
  await expect(detail.getByRole('status')).toContainText('cancelled')
  await expect
    .poll(() => page.evaluate(async () => (await (await caches.open('kavita-files-v1')).keys()).length))
    .toBe(0)
})
