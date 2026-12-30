import sharp from 'sharp'
import { expect, test, type Page } from '@playwright/test'
import type { Item, Note, Progress } from '../src/types'

test.use({ serviceWorkers: 'block' })

// Use the real parsing/rendering paths and actual media. Stub the catalog and
// writes so the tests can never move a reader's position or add annotations.
async function reader(page: Page, match: (item: Item) => boolean) {
  const response = await page.request.get('/api/library')
  expect(response.ok()).toBeTruthy()
  const { items } = (await response.json()) as { items: Item[] }
  const book = items.find(match)
  test.skip(!book, 'No matching media fixture in this library')
  if (!book) throw new Error('No media fixture')
  if (book.format !== 'epub') book.state.progress = { page: 3, fraction: 3 / book.pages, updated: 1 }
  const writes: Progress[] = []
  const notes: Note[] = []
  await page.route('**/api/library', (route) =>
    route.fulfill({ json: { items: [book], genres: [], notes: [] } }),
  )
  await page.route('**/api/items/*/progress', (route) => {
    if (route.request().method() === 'GET') return route.fulfill({ json: book.state.progress })
    writes.push(route.request().postDataJSON())
    return route.fulfill({ status: 204 })
  })
  await page.route('**/api/notes/*', (route) => {
    notes.push(route.request().postDataJSON())
    return route.fulfill({ status: 204 })
  })
  await page.goto('/#home?read=' + book.id)
  const dialog = page.getByRole('dialog', { name: book.title, exact: true })
  const button = (name: string) => dialog.getByRole('button', { name, exact: true })
  await expect(dialog).toBeVisible()
  return { book, dialog, button, writes, notes }
}

test('EPUB restores a legacy XPath, saves CFI and XPath, highlights and searches', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 810 })
  const { book, dialog, button, writes, notes } = await reader(
    page,
    (b) =>
      b.format === 'epub' &&
      b.state.progress.fraction < 1 &&
      !!b.state.progress.location?.startsWith('//body/'),
  )
  const counter = button('Go to section')
  await expect(counter).toContainText('§ ' + book.state.progress.page + ' / ')
  await expect(counter).toContainText('Page ')
  await button('Next page').click()
  await expect.poll(() => writes.length).toBeGreaterThan(0)
  expect(writes[0].location).toMatch(/^epubcfi\(/)
  expect(writes[0].xpath).toMatch(/^\/\/body\//)
  const label = await counter.innerText()
  await button('Immersive mode').click()
  await button('Exit immersive mode').click()
  await expect(dialog.locator('.kr-book')).toHaveAttribute('aria-busy', 'false')
  await expect(counter).toHaveText(label, { useInnerText: true })
  const word = await dialog
    .frameLocator('iframe')
    .locator('body')
    .evaluate((body) => {
      const walker = document.createTreeWalker(body, NodeFilter.SHOW_TEXT)
      for (let node = walker.nextNode(); node; node = walker.nextNode()) {
        const match = /[a-zA-Z]{6,}/.exec(node.textContent ?? '')
        if (!match) continue
        const range = document.createRange()
        range.setStart(node, match.index)
        range.setEnd(node, match.index + match[0].length)
        const selection = document.getSelection()!
        selection.removeAllRanges()
        selection.addRange(range)
        return match[0]
      }
      throw new Error('Need a section containing prose')
    })
  await button('Highlight').click()
  await expect.poll(() => notes.length).toBe(1)
  expect(notes[0].text).toBe(word)
  expect(notes[0].itemId).toBe(book.id)
  await button('Close panel').click()
  await button('Find in book').click()
  await dialog.getByRole('searchbox').fill(word)
  await expect(dialog.locator('mark').first()).toBeVisible()
  await dialog.locator('mark').first().click()
  await expect(dialog.getByRole('searchbox')).toHaveCount(0)
  await button('Close reader').click()
  await expect(dialog).toHaveCount(0)
})

for (const format of ['pdf', 'cbz', 'cbr'] as const) {
  test(format + ' page turns, full-width immersive view and exact jumps', async ({ page }) => {
    await page.setViewportSize({ width: 820, height: 1060 })
    const { button, dialog, writes } = await reader(page, (b) => b.format === format && b.pages > 15)
    const counter = button('Go to page')
    const media = format === 'pdf' ? 'canvas' : 'img'
    await expect(dialog.locator('[data-kr-page="3"] ' + media)).toBeVisible({ timeout: 15_000 })
    await button('Next page').click()
    await expect(counter).toContainText('4 / ')
    await expect.poll(() => writes.at(-1)?.page).toBe(4)
    await button('Immersive mode').click()
    await expect
      .poll(() => dialog.locator('[data-kr-page="4"]').evaluate((el) => el.clientWidth))
      .toBe(820)
    await button('Exit immersive mode').click()
    await expect(counter).toContainText('4 / ')
    await counter.click()
    await dialog.getByRole('spinbutton').fill('12')
    await button('Go').click()
    await expect(counter).toContainText('12 / ')
    await expect.poll(() => writes.at(-1)?.page).toBe(12)
    await expect(dialog.locator('[data-kr-page="12"] ' + media)).toBeVisible({ timeout: 15_000 })
    await button('Close reader').click()
    await expect(dialog).toHaveCount(0)
  })
}

test('EPUB night paints the whole page dark and keeps the reading position', async ({ page }) => {
  await page.setViewportSize({ width: 393, height: 852 })
  const { dialog, button, writes } = await reader(
    page,
    (b) =>
      b.format === 'epub' &&
      !!b.state.progress.location?.startsWith('//body/') &&
      b.state.progress.fraction < 1,
  )
  const counter = button('Go to section')
  await expect(counter).toContainText('Page ')
  const before = await counter.innerText()
  await button('Reading appearance').click()
  await dialog.locator('button.kr-night').click()
  await button('Close panel').click()
  const frame = dialog.frameLocator('iframe').first()
  await expect(frame.locator('html')).toHaveCSS('background-color', 'rgb(18, 18, 18)')
  await expect(frame.locator('body')).toHaveCSS('color', 'rgb(230, 230, 230)')
  const screen = await dialog.locator('.kr-stage').screenshot()
  const pixels = await sharp(screen).removeAlpha().raw().toBuffer()
  let dark = 0,
    light = 0
  for (let i = 0; i < pixels.length; i += 3) {
    if (pixels[i] < 36 && pixels[i + 1] < 36 && pixels[i + 2] < 36) dark++
    if (pixels[i] > 185 && pixels[i + 1] > 185 && pixels[i + 2] > 185) light++
  }
  expect(dark).toBeGreaterThan((pixels.length / 3) * 0.75)
  expect(light).toBeGreaterThan(100)
  await expect(counter).toHaveText(before, { useInnerText: true })
  expect(writes).toEqual([])
  await button('Next page').click()
  await expect(frame.locator('html')).toHaveCSS('background-color', 'rgb(18, 18, 18)')
  await button('Reading appearance').click()
  await dialog.locator('button.kr-paper').click()
  await expect(frame.locator('html')).toHaveCSS('background-color', 'rgb(252, 252, 250)')
})

test('EPUB orientation and toolbar changes coalesce without position drift', async ({ page }) => {
  await page.setViewportSize({ width: 393, height: 852 })
  await page.addInitScript(() => localStorage.setItem('reader.theme', 'night'))
  const { dialog, button, writes } = await reader(
    page,
    (b) =>
      b.format === 'epub' &&
      b.state.progress.fraction < 1 &&
      !!b.state.progress.location?.startsWith('//body/'),
  )
  const counter = button('Go to section')
  await expect(counter).toContainText('Page ')
  const initial = await counter.innerText()
  for (const [width, height] of [
    [852, 393],
    [820, 1110],
    [1110, 820],
    [393, 852],
  ]) {
    await page.setViewportSize({ width, height })
    await button('Immersive mode').click()
    await button('Exit immersive mode').click()
    await expect
      .poll(() =>
        dialog.locator('.kr-book').evaluate((host) => {
          const stage = host.querySelector('.epub-container')
          const doc = host.querySelector('iframe')?.contentDocument
          return (
            host.getAttribute('aria-busy') === 'false' &&
            !!stage &&
            !!doc?.body &&
            stage.clientWidth === host.clientWidth &&
            stage.clientHeight === host.clientHeight &&
            getComputedStyle(doc.documentElement).backgroundColor === 'rgb(18, 18, 18)'
          )
        }),
      )
      .toBe(true)
  }
  await expect(counter).toHaveText(initial, { useInnerText: true })
  expect(writes).toEqual([])
})
test('EPUB typography changes reflow in place and carry over to Reader settings', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  const { dialog, button, writes } = await reader(
    page,
    (b) =>
      b.format === 'epub' &&
      !!b.state.progress.location?.startsWith('//body/') &&
      b.state.progress.fraction < 1,
  )
  await expect(button('Go to section')).toContainText('Page ')
  await button('Reading appearance').click()
  await button('Sans').click()
  await button('Loose').click()
  const frame = dialog.frameLocator('iframe').first()
  await expect(frame.locator('body')).toHaveCSS('font-family', /system-ui/)
  await expect
    .poll(() => frame.locator('body').evaluate((el) => parseFloat(getComputedStyle(el).lineHeight)))
    .toBeCloseTo(35.15, 2)
  await button('Close panel').click()
  await expect(button('Go to section')).toContainText('Page ')
  expect(writes).toEqual([])
  await button('Close reader').click()
  await page.goto('/#settings/reader')
  for (const label of ['Sans', 'Loose'])
    await expect(page.getByRole('button', { name: label, exact: true })).toHaveAttribute(
      'aria-pressed',
      'true',
    )
})

test('PDF fit settings persist, keep the current page and leave EPUB text size intact', async ({
  page,
}) => {
  await page.setViewportSize({ width: 935, height: 660 })
  await page.addInitScript(() => localStorage.setItem('reader.size', '22'))
  const { dialog, button } = await reader(page, (b) => b.format === 'pdf' && b.pages >= 16)
  const pg = dialog.locator('[data-kr-page="3"]')
  await expect(pg.locator('canvas')).toBeVisible({ timeout: 15000 })
  await button('Zoom').click()
  await button('Fit width').click()
  await expect.poll(() => pg.evaluate((el) => el.clientWidth)).toBe(935)
  await button('Increase').click()
  await expect.poll(() => pg.evaluate((el) => el.clientWidth)).toBeGreaterThan(935)
  await button('110%').click()
  await expect.poll(() => pg.evaluate((el) => el.clientWidth)).toBe(935)
  await button('Close panel').click()
  await expect(button('Go to page')).toContainText('3 /')
  await button('Close reader').click()
  await page.goto('/#settings/reader')
  await expect(page.getByRole('button', { name: 'Fit width', exact: true })).toHaveAttribute(
    'aria-pressed',
    'true',
  )
  await expect(page.getByLabel(/reset text size/)).toHaveText('22 px')
})
