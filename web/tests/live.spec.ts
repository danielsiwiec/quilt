import { expect, test } from '@playwright/test'

test('an open shelf catches up when a book arrives during subscription', async ({ page }) => {
  let version = 1
  let snapshots = 0
  let scans = 0
  await page.route('**/api/scan', async (route) => {
    scans++
    await route.abort()
  })
  await page.route('**/api/library', async (route) => {
    snapshots++
    await route.fulfill({
      headers: { ETag: 'W/"' + version + '"' },
      json: {
        items:
          version === 1
            ? []
            : [
                {
                  id: 'new-book',
                  kind: 'book',
                  title: 'Winter Windows',
                  author: 'A. Reader',
                  format: 'epub',
                  bytes: 1024,
                  pages: 12,
                  added: 123456,
                  genres: [],
                  state: { wanted: false, progress: { fraction: 0, page: 0, updated: 0 } },
                },
              ],
        notes: [],
        genres: [],
      },
    })
  })
  await page.route('**/api/library/events', async (route) => {
    version = 2
    await route.fulfill({
      contentType: 'text/event-stream',
      body: 'data: W/"2"\n\n',
    })
  })
  await page.goto('/#settings/library')
  await expect(page.locator('.setting-stats b').first()).toHaveText('1')
  await expect(page.getByText('Quilt watches your folders', { exact: false })).toBeVisible()
  expect(scans).toBe(0)
  expect(snapshots).toBe(2)
})
