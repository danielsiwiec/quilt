import { test, expect, type Page } from '@playwright/test'
import { mkdtemp, rm } from 'node:fs/promises'
import { createServer, request, type ServerResponse } from 'node:http'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import type { Item } from '../src/types'

test.beforeEach(({ baseURL }) => {
  test.skip(
    process.env.DISPOSABLE_DB !== '1' ||
      !baseURL ||
      !['localhost', '127.0.0.1'].includes(new URL(baseURL).hostname),
    'Requires a disposable loopback library',
  )
})

async function start(page: Page, path = '/') {
  await page.goto(path)
  await expect
    .poll(() => page.evaluate(() => navigator.serviceWorker?.controller?.state), { timeout: 15000 })
    .toBe('activated')
}

test('cold start without Wi-Fi opens both automatic and saved copies, and keeps the full library on reconnect', async ({
  browser,
  baseURL,
  request,
}) => {
  const items: Item[] = (await (await request.get('/api/library')).json()).items
  const epub = items.find((b) => b.format === 'epub' && b.bytes < 10_000_000)
  const pdf = items.find((b) => b.format === 'pdf' && b.bytes < 10_000_000)
  const other = items.find((b) => b.format === 'cbz' && b.pages > 0)
  test.skip(!epub || !pdf || !other, 'Requires an EPUB, PDF and comic')
  if (!epub || !pdf || !other) return
  // Restart the browser process, not just a tab. Do not carry a Playwright
  // storage-state snapshot across the restart. Everything must come from disk.
  const profile = await mkdtemp(join(tmpdir(), 'quilt-offline-'))
  const launch = (offline: boolean) =>
    browser.browserType().launchPersistentContext(profile, {
      baseURL,
      offline,
      hasTouch: true,
      isMobile: true,
      viewport: { width: 390, height: 844 },
    })
  let device = await launch(false)
  try {
    let page = device.pages()[0] || (await device.newPage())
    await start(page, '/#home?item=' + pdf.id)
    const detail = () => page.locator('dialog.details')
    const reader = () => page.locator('dialog.kr')
    await detail().getByRole('button', { name: 'Save offline' }).click()
    await expect(detail().getByRole('button', { name: 'Remove offline copy' })).toBeVisible()
    await detail().locator('.close').click()
    await page.goto('/#home?read=' + epub.id)
    await expect(reader().getByRole('button', { name: 'Go to section' })).toContainText('Page ', {
      timeout: 12000,
    })
    await reader().getByRole('button', { name: 'Close reader' }).click()
    await page.goto('/#offline')
    await expect(page.locator('.grid .tile-body')).toHaveCount(2)
    await page.close()
    await device.close()
    device = await launch(true)
    page = device.pages()[0] || (await device.newPage())
    await page.goto('/', { waitUntil: 'domcontentloaded' })
    await expect(page.locator('.offline [role=status]')).toHaveText('Offline')
    await expect(page.locator('main h1')).toContainText('Saved offline')
    await expect(page.locator('.grid .tile-body')).toHaveCount(2)
    await expect(page.locator('.grid time')).toHaveCount(1)
    await page
      .locator('.grid .tile-body')
      .filter({ has: page.locator('time') })
      .click()
    await expect(detail().getByText(/Offline until/)).toBeVisible()
    await detail().locator('.primary').click()
    await expect(reader().locator('.kr-title [role=status]')).toHaveText('Offline')
    await expect(reader().getByRole('button', { name: 'Go to section' })).toContainText('Page ', {
      timeout: 12000,
    })
    await reader().getByRole('button', { name: 'Close reader' }).click()
    await detail().locator('.close').click()
    await page.locator('.bottom').getByRole('button', { name: 'Library', exact: true }).click()
    await expect(page.locator('main h1')).toContainText('Library')
    await expect(page.locator('.grid .tile-body').first()).toBeVisible()
    await page.locator('.offline').getByRole('button', { name: 'On this device' }).click()
    await expect(page.locator('.grid .tile-body')).toHaveCount(2)
    await page.goto('/#all?item=' + other.id)
    await expect(detail().getByText(/Reconnect to read/)).toBeVisible()
    await expect(detail().locator('.primary')).toBeDisabled()
    await expect(detail().getByRole('button', { name: 'Save offline' })).toBeDisabled()
    await page.goto('/#home?read=' + pdf.id)
    await expect(reader().locator('canvas').first()).toBeVisible({ timeout: 12000 })
    await expect(reader().locator('.kr-title [role=status]')).toHaveText('Offline')
    const counter = reader().getByRole('button', { name: 'Go to page' })
    const position = await counter.innerText()
    await device.setOffline(false)
    await expect(page.locator('.offline')).toHaveCount(0)
    await expect(reader().locator('.kr-title [role=status]')).toHaveCount(0)
    await expect(counter).toHaveText(position, { useInnerText: true })
    await reader().getByRole('button', { name: 'Close reader' }).click()
    await expect(page.locator('.shelf').first()).toBeVisible()
    await page.goto('/#all?item=' + other.id)
    await expect(detail().locator('.primary')).toBeEnabled()
    await detail().locator('.primary').click()
    await expect(reader().locator('[data-kr-page] img').first()).toBeVisible({ timeout: 12000 })
  } finally {
    await device.close()
    await rm(profile, { recursive: true, force: true })
  }
})

test('server outage with working Wi-Fi shows a readable label and Retry restores the catalog', async ({
  page,
  baseURL,
}) => {
  // Drop a real stream on a disposable origin. WebKit's service worker can
  // bypass Playwright route interception, even for network-only requests.
  let unavailable = false
  let stream: ServerResponse | undefined
  const proxy = createServer((req, res) => {
    if (unavailable) return res.writeHead(503, { 'Cache-Control': 'no-store' }).end()
    const upstream = request(
      baseURL! + req.url,
      { headers: req.headers, method: req.method },
      (response) => {
        if (req.url === '/api/library/events') stream = res
        res.writeHead(response.statusCode!, response.headers)
        response.pipe(res)
      },
    )
    upstream.on('error', () => res.destroy())
    res.on('close', () => upstream.destroy())
    req.pipe(upstream)
  })
  await new Promise<void>((resolve) => proxy.listen(0, '127.0.0.1', resolve))
  try {
    const address = proxy.address()
    if (!address || typeof address === 'string') throw Error('Missing test address')
    await start(page, 'http://127.0.0.1:' + address.port + '/')
    await expect(page.locator('.shelf').first()).toBeVisible()
    await expect.poll(() => !!stream).toBe(true)
    unavailable = true
    stream!.destroy()
    expect(await page.evaluate(() => navigator.onLine)).toBe(true)
    const bar = page.locator('.offline')
    await expect(bar).toBeVisible({ timeout: 8000 })
    await page.reload({ waitUntil: 'domcontentloaded' })
    await expect(bar).toBeVisible()
    await expect(page.locator('main h1')).toContainText('Saved offline')
    await expect(page.getByText('No titles on this device')).toBeVisible()
    for (const width of [320, 390, 768, 1024, 1440]) {
      await page.setViewportSize({ width, height: 810 })
      await expect(bar.getByText('Offline', { exact: true })).toBeInViewport()
      await expect(bar.getByRole('button', { name: 'Try to reconnect' })).toBeInViewport()
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width)
    }
    unavailable = false
    await bar.getByRole('button', { name: 'Try to reconnect' }).click()
    await expect(bar).toHaveCount(0)
    await expect(page.locator('.shelf').first()).toBeVisible()
  } finally {
    proxy.close()
    proxy.closeAllConnections()
  }
})
