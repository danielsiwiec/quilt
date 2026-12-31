import { test, expect, type Page } from '@playwright/test'
import type { Item } from '../src/types'
import { matchBooks, profileNumber } from '../src/settings/shelves'

test.use({ serviceWorkers: 'block' })
const button = (p: Page, name: string) => p.getByRole('button', { name, exact: true })
const choice = (p: Page, group: string, name: string) =>
  p.getByRole('group', { name: group }).getByRole('button', { name, exact: true })

test('Quilt has deep settings routes, compact shelves and independent library and reader themes', async ({
  page,
  request,
}) => {
  const manifest = await (await request.get('/manifest.webmanifest')).json()
  expect([manifest.name, manifest.short_name, manifest.id]).toEqual(['Quilt', 'Quilt', '/'])
  await page.setViewportSize({ width: 375, height: 812 })
  await page.goto('/')
  await expect(page.locator('.top .brand')).toHaveText('Quilt')
  await button(page, 'Settings').click()
  const menu = page.getByRole('navigation', { name: 'Settings' })
  await expect(menu.getByRole('button')).toHaveCount(10)
  await menu.getByRole('button', { name: /^Appearance/ }).click()
  await expect(page).toHaveURL(/#settings\/appearance$/)
  await expect(page).toHaveTitle('Appearance · Quilt')
  await button(page, 'Dark').click()
  await choice(page, 'Cover size', 'Small').click()
  await page.getByRole('switch', { name: 'Show ratings on shelves' }).click()
  await page.reload()
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'night')
  await expect(page.locator('html')).toHaveAttribute('data-density', 'compact')
  await expect(page.locator('html')).toHaveAttribute('data-ratings', 'off')
  await page.locator('.back-settings').click()
  await expect(menu).toBeVisible()
  await menu.getByRole('button', { name: /^Reader/ }).click()
  await page.locator('.theme-options .kr-paper').click()
  await choice(page, 'Typeface', 'Sans').click()
  await choice(page, 'Line spacing', 'Loose').click()
  await choice(page, 'PDF and comic size', 'Fit width').click()
  await page.reload()
  await expect(page.locator('.type-preview')).toHaveCSS('background-color', 'rgb(252, 252, 250)')
  await expect(page.locator('.type-preview')).toHaveCSS('font-family', /system-ui/)
  await expect(choice(page, 'Line spacing', 'Loose')).toHaveAttribute('aria-pressed', 'true')
  await expect(choice(page, 'PDF and comic size', 'Fit width')).toHaveAttribute('aria-pressed', 'true')
  await page.setViewportSize({ width: 820, height: 1180 })
  await expect(menu).toBeVisible()
  await menu.getByRole('button', { name: /^OPDS/ }).click()
  await expect(page.locator('.setting-body>h2')).toHaveText('OPDS & KOReader')
  await page.setViewportSize({ width: 1280, height: 820 })
  await menu.getByRole('button', { name: 'API keys' }).click()
  await expect(page.getByRole('heading', { name: 'Personal access keys' })).toBeVisible()
  await page.goBack()
  await expect(page.locator('.setting-body>h2')).toHaveText('OPDS & KOReader')
})

const b = (id: string, title: string, other: Partial<Item> = {}): Item => ({
  id,
  title,
  author: 'A. Writer',
  kind: 'book',
  format: 'epub',
  pages: 12,
  genres: ['Fantasy'],
  bytes: 1,
  added: 1,
  modified: 1,
  state: { wanted: false, progress: { page: 0, fraction: 0, updated: 0 } },
  ...other,
})
const matched = [
  b('first', 'First', {
    goodreads: 111,
    hardcover: 'first',
    stars: 4,
    goodreadsStars: 4.21,
    rating: 80,
    goodreadsIsbn: '9781234567890',
  }),
  b('second', 'Second', { goodreads: 222, isbn: '9781112345678' }),
  b('third', 'Third', { state: { wanted: false, progress: { page: 4, fraction: 0.5, updated: 1 } } }),
  b('a', 'Ambiguous'),
  b('b', 'Ambiguous'),
]
test('shelf matching requires unambiguous identifiers or title and author', () => {
  const copy = { author: 'A. Writer', shelf: 'read' }
  const result = matchBooks(matched, [
    { ...copy, id: 111, title: 'First', isbn13: '9781112345678' },
    { ...copy, title: 'Ambiguous' },
    { ...copy, title: 'Third' },
    { ...copy, title: 'Missing author', author: '' },
    { ...copy, title: 'First (A book series, #4)' },
    { ...copy, title: 'Second' },
    { ...copy, title: 'Second', shelf: 'to-read' },
  ])
  expect(result.changes.map((c) => c.book.id)).toEqual(['first'])
  expect(result.unchanged).toBe(1)
  expect(result.skipped).toBe(5)
  expect(profileNumber('www.goodreads.com/user/show/12345-reader')).toBe(12345)
  expect(profileNumber('https://www.goodreads.com/review/list/456?shelf=read')).toBe(456)
  expect(profileNumber('https://unknown.example/user/show/123')).toBe(0)
  expect(profileNumber('123.not-a-number')).toBe(0)
})

const fields = (hc: boolean) => ({
  descriptions: true,
  ratings: true,
  reviews: true,
  ...(hc ? { genres: true, series: true } : {}),
})

test('Goodreads CSV preview never uploads the file and selection imports only the checked book', async ({
  page,
}) => {
  await page.setViewportSize({ width: 375, height: 812 })
  const posts: unknown[] = []
  let items = matched
  await page.route('**/api/**', async (r) => {
    const path = new URL(r.request().url()).pathname
    if (path.startsWith('/api/settings/metadata/'))
      return r.fulfill({ json: fields(path.endsWith('/hardcover')) })
    if (path === '/api/library') return r.fulfill({ json: { items, notes: [], genres: [] } })
    if (r.request().method() === 'POST') posts.push(r.request().postDataJSON())
    if (path === '/api/settings/goodreads/import') {
      items = matched.map((book) =>
        book.id === 'first' ? { ...book, state: { ...book.state, wanted: true } } : book,
      )
      return r.fulfill({ json: { applied: 1 } })
    }
    return r.abort()
  })
  await page.goto('/#settings/goodreads')
  const file = page.getByLabel('Goodreads CSV')
  const upload = (text: string) =>
    file.setInputFiles({ name: 'export.csv', mimeType: 'text/csv', buffer: Buffer.from(text) })
  await upload('Title,My Review\nFirst,private')
  await expect(page.getByRole('alert')).toContainText('Exclusive Shelf')
  await upload(
    [
      'Book Id,Title,Author,ISBN13,Exclusive Shelf,My Review',
      '111,"First, original edition",Writer,,to-read,private',
      ',Other edition,A. Writer,"=""9781112345678""",read,private',
      ',Third,A. Writer,,read,private',
      ',Ambiguous,A. Writer,,read,private',
      ',Another,A. Writer,,read,private',
    ].join('\n'),
  )
  await expect(page.getByText('2 available to import')).toBeVisible()
  await expect(page.locator('.import-preview')).toContainText('1 already on your shelves · 2 unmatched')
  await expect(page.getByRole('checkbox')).toHaveCount(2)
  await page.getByRole('checkbox', { name: /Second/ }).uncheck()
  expect(posts).toHaveLength(0)
  await button(page, 'Import 1 book').click()
  await expect(page.getByText('Imported 1 book.')).toBeVisible()
  expect(posts).toEqual([{ changes: [{ id: 'first', shelf: 'to-read' }] }])
  const download = page.waitForEvent('download')
  await page.getByRole('button', { name: /Download CSV/ }).click()
  const fileDownload = await download
  expect(fileDownload.suggestedFilename()).toBe('quilt-shelves.csv')
  const exported = await (await fileDownload.createReadStream()).toArray()
  const csv = Buffer.concat(exported).toString()
  expect(csv).toContain('Exclusive Shelf')
  expect(csv).toContain('First')
  expect(csv).not.toContain('private')
  await page.goto('/#book?item=first')
  await expect(page.getByRole('link', { name: 'View on Goodreads' })).toHaveAttribute(
    'href',
    'https://www.goodreads.com/book/show/111',
  )
  await expect(page.getByRole('link', { name: 'View on Hardcover' })).toHaveAttribute(
    'href',
    'https://hardcover.app/books/first',
  )
  await page.goto('/#settings/appearance')
  await page.getByLabel('Preferred rating').selectOption('goodreads')
  await page.goto('/#book?item=first')
  await expect(page.locator('.facts .rating')).toContainText('4.21')
  await page.goto('/#settings/goodreads')
  await page.getByRole('switch', { name: 'Show Goodreads links' }).click()
  await page.goto('/#book?item=first')
  await expect(page.locator('.details h1')).toHaveText('First')
  await expect(page.getByRole('link', { name: 'View on Goodreads' })).toHaveCount(0)
  await expect(page.locator('.details .tags')).toHaveText('Fantasy')
})

test('the public profile workflow requires a preview, flags partial shelves, and has no automatic writes', async ({
  page,
}) => {
  const posts: unknown[] = []
  await page.route('**/api/**', (r) => {
    const path = new URL(r.request().url()).pathname
    if (path.startsWith('/api/settings/metadata/'))
      return r.fulfill({ json: fields(path.endsWith('/hardcover')) })
    if (path === '/api/library') return r.fulfill({ json: { items: matched, notes: [], genres: [] } })
    if (r.request().method() === 'POST') posts.push(r.request().postDataJSON())
    if (path === '/api/settings/goodreads/preview')
      return r.fulfill({
        json: {
          books: [{ id: 222, title: 'Second', shelf: 'read', author: 'A. Writer' }],
          incomplete: ['read'],
        },
      })
    return r.abort()
  })
  await page.goto('/#settings/goodreads')
  await button(page, 'Public profile').click()
  const profile = page.getByLabel('Goodreads profile URL or ID')
  await profile.fill('wrong')
  await expect(button(page, 'Preview shelves')).toBeDisabled()
  await profile.fill('https://www.goodreads.com/user/show/123456-reader')
  await button(page, 'Preview shelves').click()
  await expect(page.getByText('1 available to import')).toBeVisible()
  await expect(page.locator('.warning')).toContainText('Partial results for Finished')
  await button(page, 'Cancel').click()
  await page.reload()
  await button(page, 'Public profile').click()
  await expect(profile).toHaveValue('123456')
  expect(posts).toEqual([{ profile: 123456 }])
})

test('Hardcover shows read-only metadata and requires explicit consent for each export', async ({
  page,
}) => {
  let status = {
    source: 'none',
    auto: true,
    running: false,
    lastChecked: 0,
    failed: false,
    progress: false,
    highlights: false,
    canExport: false,
    managed: false,
    exporting: false,
    exportFailed: false,
  }
  const writes: unknown[] = []
  await page.route('**/api/**', (r) => {
    const path = new URL(r.request().url()).pathname
    if (path.startsWith('/api/settings/metadata/'))
      return r.fulfill({ json: fields(path.endsWith('/hardcover')) })
    if (path === '/api/library') return r.fulfill({ json: { items: matched, notes: [], genres: [] } })
    if (path === '/api/settings/hardcover') {
      if (r.request().method() === 'PUT') {
        const { token, ...patch } = r.request().postDataJSON()
        writes.push(token ? 'connect' : patch)
        status = token ? { ...status, source: 'quilt', canExport: true } : { ...status, ...patch }
      }
      return r.fulfill({ json: status })
    }
    return r.abort()
  })
  await page.setViewportSize({ width: 390, height: 852 })
  await page.goto('/#settings/hardcover')
  const progress = page.getByRole('switch', { name: 'Reading progress' })
  const highlights = page.getByRole('switch', { name: 'Private highlights' })
  await expect(page.getByText(/as soon as Quilt saves your position/)).toBeVisible()
  await expect(page.getByText(/private journal as you save them/)).toBeVisible()
  await expect(progress).toBeDisabled()
  await button(page, 'Add personal key').click()
  await page.getByLabel('Hardcover API key').fill('fixture')
  await button(page, 'Verify & save').click()
  await expect(progress).toBeEnabled()
  await expect(progress).not.toBeChecked()
  await expect(highlights).toBeDisabled()
  await progress.click()
  await button(page, 'Cancel').click()
  expect(writes).toEqual(['connect'])
  await progress.click()
  await button(page, 'Enable sharing').click()
  await expect(progress).toBeChecked()
  await highlights.click()
  await button(page, 'Enable sharing').click()
  await expect(highlights).toBeChecked()
  await progress.click()
  await expect(highlights).not.toBeChecked()
  expect(writes).toEqual([
    'connect',
    { progress: true },
    { highlights: true },
    { progress: false, highlights: false },
  ])
})

test.describe('disposable server', () => {
  test.beforeEach(async ({ baseURL }) => {
    test.skip(
      process.env.DISPOSABLE_DB !== '1' ||
        !baseURL ||
        !['127.0.0.1', 'localhost'].includes(new URL(baseURL).hostname),
      'Requires an isolated local settings database',
    )
  })
  test('create a restricted key, use it, revoke it and drop the plaintext', async ({
    page,
    request,
  }) => {
    await page.setViewportSize({ width: 360, height: 790 })
    await page.goto('/#settings/api-keys')
    const name = 'Fixture ' + Date.now()
    await button(page, 'New key').click()
    await page.getByLabel('Key name').fill(name)
    await page.getByRole('switch', { name: 'Update progress' }).click()
    await button(page, 'Create key').click()
    const value = page.getByLabel('New API key')
    await expect(value).toBeVisible()
    const token = await value.inputValue()
    expect(token.startsWith('quilt_')).toBeTruthy()
    const headers = { Authorization: 'Bearer ' + token }
    const saved = await (await request.get('/api/settings/keys')).json()
    const row = saved.find((k: { name: string }) => k.name === name)
    expect(row.progress).toBe(true)
    expect(row.download).toBe(false)
    expect(JSON.stringify(saved).includes(token)).toBeFalsy()
    try {
      await button(page, 'Done').click()
      await expect(value).toHaveCount(0)
      const catalog = await (await request.get('/api/v1/library', { headers })).json()
      expect(catalog.items.length).toBeGreaterThan(0)
      expect(catalog.notes).toBeUndefined()
      const url = '/api/v1/items/' + catalog.items[0].id
      expect((await request.get(url + '/file', { headers })).status()).toBe(403)
      await page.reload()
      await button(page, 'Revoke ' + name).click()
      await button(page, 'Revoke key').click()
      await expect(page.getByText(name, { exact: true })).toHaveCount(0)
      expect((await request.get(url, { headers })).status()).toBe(401)
    } finally {
      await request.delete('/api/settings/keys/' + row.id)
    }
  })

  test('local email recipients are masked and editable and imported recipients can be restored', async ({
    page,
    request,
  }) => {
    const targets = async () => await (await request.get('/api/email/devices')).json()
    const original = (await targets()).devices.find((d: { editable?: boolean }) => !d.editable)
    test.skip(!original, 'Needs a synthetic server recipient')
    await page.setViewportSize({ width: 375, height: 812 })
    await page.goto('/#settings/recipients')
    const name = 'Fixture' + Date.now()
    const address = name.toLowerCase() + '@example.org'
    const edited = name + '-edited'
    const initialHistory = (await targets()).history
    try {
      await button(page, 'Hide ' + original.name).click()
      await expect(button(page, 'Restore ' + original.name)).toBeVisible()
      await button(page, 'Restore ' + original.name).click()
      await expect(button(page, 'Hide ' + original.name)).toBeVisible()
      await button(page, 'Add recipient').click()
      await page.getByLabel('Name', { exact: true }).fill(name)
      await page.getByLabel('Email address').fill(address)
      await page.getByRole('combobox', { name: 'Device', exact: true }).selectOption('PocketBook')
      await button(page, 'Save recipient').click()
      await expect(button(page, 'Edit ' + name)).toBeVisible()
      const added = await targets()
      expect(JSON.stringify(added).includes(address)).toBe(false)
      const saved = added.devices.find((d: { name: string }) => d.name === name)
      await page.getByLabel('Default device').selectOption(saved.id)
      await button(page, 'Edit ' + name).click()
      await page.getByLabel('Name', { exact: true }).fill(edited)
      await button(page, 'Save recipient').click()
      await expect(button(page, 'Edit ' + edited)).toBeVisible()
      await page.reload()
      await expect(page.locator('.destination strong')).toHaveText(edited)
      await button(page, 'Remove ' + edited).click()
      await button(page, 'Remove recipient').click()
      await expect(button(page, 'Edit ' + edited)).toHaveCount(0)
      expect((await targets()).history).toEqual(initialHistory)
    } finally {
      for (const d of (await targets()).devices)
        if (d.name === name || d.name === edited)
          await request.delete('/api/settings/recipients/' + d.id)
      await request.put('/api/settings/recipients/' + original.id + '/visibility', {
        data: { visible: true },
      })
    }
  })
})

test('the reader gateway keeps imported credentials private and issues a single short address for both plugins', async ({
  page,
}) => {
  await page.setViewportSize({ width: 375, height: 812 })
  const readers = [{ id: 'kavita-test', name: 'Kavita KOReader', created: 1700000000, imported: true }]
  const publicOrigin = 'https://devices.example.org:8443'
  const code = '0123456789abcdef'.repeat(2)
  let removed = false
  await page.route('**/api/readers**', (r) => {
    if (r.request().method() === 'POST')
      return r.fulfill({
        json: {
          reader: { id: 'paired', name: 'Kindle', created: 1700000000 },
          path: '/api/opds/' + code,
          publicOrigin,
        },
      })
    if (r.request().method() === 'DELETE') {
      expect(r.request().url()).toMatch(/\/api\/readers\/kavita-test$/)
      removed = true
      return r.fulfill({ status: 204 })
    }
    return r.fulfill({ json: { readers, publicOrigin, enabled: true } })
  })
  await page.goto('/#settings/opds')
  await button(page, 'Manage reader keys').click()
  await expect(page).toHaveURL(/#settings\/api-keys$/)
  await expect(page.getByText('Kavita KOReader', { exact: true })).toBeVisible()
  await expect(page.getByText('devices.example.org:8443')).toBeVisible()
  await button(page, 'Connect reader').click()
  await page.getByRole('textbox', { name: 'Reader name' }).fill('Kindle')
  await button(page, 'Create link').click()
  await button(page, 'Show address').click()
  await expect(page.getByRole('textbox', { name: 'Reader address' })).toHaveValue(
    publicOrigin + '/' + code,
  )
  await button(page, 'Done').click()
  await expect(page.getByRole('textbox', { name: 'Reader address' })).toHaveCount(0)
  await button(page, 'Disconnect Kavita KOReader').click()
  await button(page, 'Disconnect').click()
  await expect(page.getByText('Kavita KOReader', { exact: true })).toHaveCount(0)
  await expect(button(page, 'Disconnect Kindle')).toBeVisible()
  await expect(page.getByText('devices.example.org:8443')).toBeVisible()
  expect(removed).toBe(true)
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(375)
})

test('only API keys lists and manages imported readers, with OPDS as a setup guide', async ({
  page,
}) => {
  await page.setViewportSize({ width: 375, height: 812 })
  let loads = 0
  let readers = [
    { id: 'old-catalog', name: 'Kavita OPDS', created: 1700000000, imported: true },
    { id: 'old-sync', name: 'Kavita KOReader', created: 1700000001, imported: true },
  ]
  await page.route('**/api/settings/keys', (r) => r.fulfill({ json: [] }))
  await page.route('**/api/readers**', (r) => {
    if (r.request().method() === 'DELETE') {
      expect(new URL(r.request().url()).pathname).toBe('/api/readers/old-sync')
      readers = readers.filter((x) => x.id !== 'old-sync')
      return r.fulfill({ status: 204 })
    }
    loads++
    return r.fulfill({ json: { enabled: true, readers } })
  })
  await page.goto('/#settings/opds')
  await expect(page.getByRole('heading', { name: 'Browse with OPDS' })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Sync progress with KOReader' })).toBeVisible()
  await expect(page.getByText('Kavita KOReader', { exact: true })).toHaveCount(0)
  expect(loads).toBe(0)
  await button(page, 'Manage reader keys').click()
  await expect(page).toHaveURL(/#settings\/api-keys$/)
  const listed = page.getByRole('region', { name: 'Reader keys' })
  await expect(listed.getByText('Kavita OPDS', { exact: true })).toBeVisible()
  await expect(listed.getByText('Kavita KOReader', { exact: true })).toBeVisible()
  await expect(listed.getByText('Active', { exact: true })).toHaveCount(2)
  await expect(listed.getByText(/^Imported /)).toHaveCount(2)
  await expect(page.getByText('No personal access keys yet')).toBeVisible()
  await expect(listed.getByRole('textbox')).toHaveCount(0)
  await button(page, 'Disconnect Kavita KOReader').click()
  await expect(listed.getByText(/Saved progress will stay in your library/)).toBeVisible()
  await button(page, 'Cancel').click()
  await expect(listed.getByText('Active', { exact: true })).toHaveCount(2)
  await button(page, 'Disconnect Kavita KOReader').click()
  await button(page, 'Disconnect').click()
  await expect(button(page, 'Disconnect Kavita KOReader')).toHaveCount(0)
  await button(page, 'Setup guide').click()
  await expect(page).toHaveURL(/#settings\/opds$/)
  await expect(button(page, 'Manage reader keys')).toBeVisible()
  await expect(page.getByText('Kavita OPDS', { exact: true })).toHaveCount(0)
  await expect(listed).toHaveCount(0)
  expect(loads).toBe(1)
  await page.goBack()
  await expect(listed.getByText('Kavita OPDS', { exact: true })).toBeVisible()
  await expect(listed.getByText('Kavita KOReader', { exact: true })).toHaveCount(0)
  await expect(listed.getByText('Active', { exact: true })).toHaveCount(1)
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(375)
})

test('refresh after a lost disconnect response restores the current reader list without resending the change', async ({
  page,
}) => {
  let deletes = 0
  await page.route('**/api/settings/keys', (r) => r.fulfill({ json: [] }))
  await page.route('**/api/readers**', (r) => {
    if (r.request().method() === 'DELETE') {
      deletes++
      return r.fulfill({ status: 502 })
    }
    const readers = [{ id: 'tablet', name: 'Tablet', created: 1700000000 }]
    if (!deletes) readers.push({ id: 'phone', name: 'Phone', created: 1700000001 })
    return r.fulfill({ json: { enabled: true, readers } })
  })
  await page.goto('/#settings/api-keys')
  await button(page, 'Disconnect Phone').click()
  await button(page, 'Disconnect').click()
  const listed = page.getByRole('region', { name: 'Reader keys' })
  await expect(listed.getByRole('alert')).toContainText('Could not confirm')
  await button(page, 'Refresh readers').click()
  await expect(button(page, 'Disconnect Tablet')).toBeEnabled()
  await expect(button(page, 'Disconnect Phone')).toHaveCount(0)
  await expect(button(page, 'Connect reader')).toBeEnabled()
  expect(deletes).toBe(1)
})

test('reader lookup errors do not hide app keys or falsely mark readers as absent', async ({ page }) => {
  let attempts = 0
  await page.route('**/api/settings/keys', (r) =>
    r.fulfill({
      json: [
        {
          id: 'app123',
          name: 'Local integration',
          created: 1700000000,
          progress: true,
          download: false,
        },
      ],
    }),
  )
  await page.route('**/api/readers', (r) =>
    ++attempts === 1
      ? r.fulfill({ status: 503 })
      : r.fulfill({
          json: {
            enabled: true,
            readers: [{ name: 'Kavita OPDS', id: 'old', created: 1700000000, imported: true }],
          },
        }),
  )
  await page.goto('/#settings/api-keys')
  const listed = page.getByRole('region', { name: 'Reader keys' })
  await expect(listed.getByRole('alert')).toContainText('Could not load')
  await expect(page.getByText('Local integration')).toBeVisible()
  await listed.getByRole('button', { name: 'Try again' }).click()
  await expect(listed.getByText('Kavita OPDS')).toBeVisible()
  await expect(page.getByText('Local integration')).toBeVisible()
})

test('library-wide metadata choices stay independent of local links and progress export', async ({
  page,
}) => {
  const sources = { hardcover: fields(true), goodreads: fields(false) }
  const patches: unknown[] = []
  await page.route('**/api/**', async (r) => {
    const path = new URL(r.request().url()).pathname
    if (path === '/api/library') return r.fulfill({ json: { items: matched, genres: [], notes: [] } })
    if (path === '/api/settings/hardcover')
      return r.fulfill({
        json: { source: 'quilt', auto: true, canExport: true, progress: false, highlights: false },
      })
    if (path.startsWith('/api/settings/metadata/')) {
      const k = path.endsWith('/goodreads') ? 'goodreads' : 'hardcover'
      if (r.request().method() === 'PUT') {
        const patch = r.request().postDataJSON()
        patches.push([k, patch])
        sources[k] = { ...sources[k], ...patch }
      }
      return r.fulfill({ json: sources[k] })
    }
    return r.abort()
  })
  await page.setViewportSize({ width: 375, height: 812 })
  await page.goto('/#settings/hardcover')
  const group = page.getByRole('region', { name: 'Import from Hardcover' })
  await expect(group.getByRole('switch')).toHaveCount(5)
  await expect(page.getByText(/Via Kavita/)).toHaveCount(0)
  const genres = group.getByRole('switch', { name: 'Genres' })
  await genres.click()
  await expect(genres).not.toBeChecked()
  await page.reload()
  await expect(group).toBeVisible()
  await expect(genres).not.toBeChecked()
  await expect(page.getByRole('switch', { name: 'Reading progress' })).not.toBeChecked()
  await page.goto('/#settings/goodreads')
  const gr = page.getByRole('region', { name: 'Import from Goodreads' })
  await expect(gr.getByRole('switch')).toHaveCount(3)
  await expect(gr.getByText('Genres')).toHaveCount(0)
  const reviews = gr.getByRole('switch', { name: 'Community reviews' })
  await reviews.click()
  await expect(reviews).not.toBeChecked()
  await expect(page.getByRole('switch', { name: 'Show Goodreads links' })).toBeChecked()
  await page.goto('/#settings/hardcover')
  await expect(group.getByRole('switch', { name: 'Community reviews' })).toBeChecked()
  expect(patches).toEqual([
    ['hardcover', { genres: false }],
    ['goodreads', { reviews: false }],
  ])
})
test('public review excerpts are plain text, attributed and isolated from the reader', async ({
  page,
}) => {
  await page.route('**/api/**', async (r) => {
    const path = new URL(r.request().url()).pathname
    if (path === '/api/library') return r.fulfill({ json: { items: matched, genres: [], notes: [] } })
    if (path === '/api/items/first/community')
      return r.fulfill({
        json: {
          sources: [
            {
              source: 'hardcover',
              count: 8,
              reviews: [{ author: 'River', stars: 4, text: '<i>Fabulous</i>' }],
            },
            {
              source: 'goodreads',
              count: 42,
              reviews: [{ author: 'Fox', text: 'A fine closing chapter.' }],
            },
          ],
        },
      })
    return r.abort()
  })
  await page.setViewportSize({ width: 320, height: 740 })
  await page.goto('/#home?item=first')
  const dialog = page.locator('dialog.details')
  await dialog.getByText('Community reviews').click()
  const review = dialog.locator('.community-review')
  await expect(review).toContainText('River')
  await expect(review).toContainText('<i>Fabulous</i>')
  await expect(review.locator('i')).toHaveCount(0)
  await dialog.getByRole('button', { name: /Goodreads 42/ }).click()
  await expect(review).toContainText('Fox')
  await expect(review).not.toContainText('River')
  await expect(review.locator('header span')).toHaveCount(0)
  expect(await dialog.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
})
test('installed Quilt preserves its origin, app identity and home-screen icons', async ({
  page,
  request,
}) => {
  await page.goto('/')
  const manifest = await (await request.get('/manifest.webmanifest')).json()
  expect(manifest).toMatchObject({
    id: '/',
    scope: '/',
    start_url: '/',
    display: 'standalone',
    name: 'Quilt',
    short_name: 'Quilt',
  })
  await expect(page.locator('meta[name=apple-mobile-web-app-title]')).toHaveAttribute('content', 'Quilt')
  const touchIcons = [120, 152, 167, 180].map((size) => ({
    src: '/quilt-' + size + '.png',
    sizes: size + 'x' + size,
  }))
  for (const url of ['/', '/install']) {
    await page.goto(url)
    await expect(page.locator('link[rel=apple-touch-icon]')).toHaveCount(touchIcons.length)
    for (const icon of touchIcons) {
      await expect(
        page.locator('link[rel=apple-touch-icon][sizes="' + icon.sizes + '"]'),
      ).toHaveAttribute('href', icon.src)
    }
    const uri = await page.locator('link[rel=manifest]').getAttribute('href')
    if (url === '/install') expect(uri).not.toBe('/manifest.webmanifest')
    const result = await request.get(uri!)
    expect(result.headers()['content-type']).toContain('application/manifest+json')
    expect(await result.json()).toEqual(manifest)
  }
  const icons = [...manifest.icons, ...touchIcons]
  expect(icons).toHaveLength(7)
  for (const icon of icons) {
    expect(icon.src).toContain('/quilt-')
    const dimensions = await page.evaluate(async (src: string) => {
      const image = new Image()
      image.src = src
      await image.decode()
      return image.naturalWidth + 'x' + image.naturalHeight
    }, icon.src)
    expect(dimensions).toBe(icon.sizes)
  }
})

test('iPad icon discovery and older Home Screen URLs return Quilt artwork', async ({ request }) => {
  const expected = await (await request.get('/quilt-180.png')).body()
  for (const name of ['apple-touch-icon.png', 'apple-touch-icon-precomposed.png', 'icon-180.png']) {
    const icon = await request.get('/' + name)
    expect(icon.headers()['content-type']).toContain('image/png')
    expect((await icon.body()).equals(expected)).toBe(true)
  }
  for (const size of [152, 167]) {
    const icon = await request.get('/apple-touch-icon-' + size + 'x' + size + '.png')
    const file = await request.get('/quilt-' + size + '.png')
    expect(icon.ok()).toBe(true)
    expect((await icon.body()).equals(await file.body())).toBe(true)
  }
})
