import { expect, test } from '@playwright/test'
import { createHash } from 'node:crypto'
import type { Item } from '../src/types'

// KOReader's Binary document matching samples eleven blocks from the actual
// acquisition. Checking this independently catches broken downloads and IDs.
function documentID(data: Buffer) {
  const checksum = createHash('md5')
  for (const start of [0, ...Array.from({ length: 10 }, (_, i) => 1024 * 4 ** i)]) {
    if (start >= data.length) break
    checksum.update(data.subarray(start, start + 1024))
  }
  return checksum.digest('hex')
}

test('paired OPDS download and two-way KOReader progress survive a browser restart and revocation', async ({
  page,
  request,
}) => {
  test.skip(process.env.DISPOSABLE_DB !== '1', 'Creates a device and edits a test book position')
  const books = (await (await request.get('/api/library')).json()).items as Item[]
  const book = books.find((b) => b.format === 'epub' && b.pages >= 5)
  test.skip(
    !book || !(await (await request.get('/api/readers')).json()).enabled,
    'Requires a disposable EPUB and device access',
  )
  if (!book) return
  await page.setViewportSize({ width: 375, height: 812 })
  await page.goto('/#settings/opds')
  const button = (name: string) => page.getByRole('button', { name, exact: true })
  await button('Manage reader keys').click()
  await button('Connect reader').click()
  const name = 'Test reader ' + Date.now()
  await page.getByRole('textbox', { name: 'Reader name' }).fill(name)
  await button('Create link').click()
  await button('Show address').click()
  const url = await page.getByRole('textbox', { name: 'Reader address' }).inputValue()
  expect(url.startsWith(new URL(page.url()).origin + '/api/opds/')).toBe(true)
  expect(await page.evaluate(() => document.body.scrollWidth)).toBe(375)
  await button('Done').click()
  await expect(page.getByRole('textbox', { name: 'Reader address' })).toHaveCount(0)
  const devices = await (await request.get('/api/readers')).json()
  expect(JSON.stringify(devices).includes(url.split('/').at(-1)!)).toBe(false)
  const link = devices.readers.find((l: { name: string }) => l.name === name)
  try {
    const root = await request.get(url)
    expect(root.headers()['content-type']).toContain('opds-catalog')
    expect(await root.text()).toContain('Currently reading')
    expect((await request.get(url + '/users/auth')).ok()).toBe(true)
    const response = await request.get(url + '/series', { params: { query: book.title } })
    const path = await page.evaluate(
      ({ xml, id }) => {
        const doc = new DOMParser().parseFromString(xml, 'application/xml')
        return Array.from(doc.querySelectorAll('entry'))
          .find((e) => e.querySelector('id')?.textContent?.endsWith(id))
          ?.querySelector('link[rel*="acquisition"]')
          ?.getAttribute('href')
      },
      { xml: await response.text(), id: book.id },
    )
    expect(!!path).toBe(true)
    const download = await request.get(path!)
    expect(download.headers()['content-type']).toBe('application/epub+zip')
    const bytes = await download.body()
    expect(bytes.byteLength).toBe(book.bytes)
    const docID = documentID(bytes)
    const endpoint = url + '/syncs/progress'
    const progress = '/body/DocFragment[3]/body/p[2]/text().4'
    expect(
      (await request.put(endpoint, { data: { document: docID, progress, percentage: 0.1389 } })).ok(),
    ).toBe(true)
    const native = '/api/items/' + book.id + '/progress'
    expect(await (await request.get(native)).json()).toMatchObject({
      page: 3,
      fraction: 0.1389,
      xpath: '//body/p[2]/text().4',
    })
    await page.goto('/#home?read=' + book.id)
    await page.reload()
    await expect(button('Go to section')).toContainText('§ 3 /')
    await expect(page.locator('.kr-book')).toHaveAttribute('aria-busy', 'false')
    await button('Next page').click()
    const synced = async () => (await request.get(endpoint + '/' + docID)).json()
    await expect.poll(async () => (await synced()).progress).not.toBe(progress)
    const now = await (await request.get(native)).json()
    expect(now.location).toMatch(/^epubcfi\(/)
    expect((await synced()).percentage).toBe(now.fraction)
    expect((await synced()).progress).toContain('/body/DocFragment[' + now.page + ']')
    await button('Close reader').click()
    await page.goto('/#settings/api-keys')
    await button('Disconnect ' + name).click()
    // The first click replaces the named button with a confirmation form.
    // Wait for the row itself to disappear after the server confirms deletion.
    await button('Disconnect').click()
    await expect(page.getByText(name, { exact: true })).toHaveCount(0)
    expect((await request.get(url)).status()).toBe(404)
    expect((await request.get(endpoint + '/' + docID)).status()).toBe(404)
    expect(
      (
        await request.put(endpoint, { data: { document: docID, progress, percentage: 0.1389 } })
      ).status(),
    ).toBe(404)
    expect(await (await request.get(native)).json()).toEqual(now)
  } finally {
    await request.delete('/api/readers/' + link.id)
  }
})
