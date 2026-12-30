import Papa from 'papaparse'
import type { Item } from '../types'

export const labels = {
  'to-read': 'Want to read',
  'currently-reading': 'Reading',
  read: 'Finished',
} as const
type Shelf = keyof typeof labels
export type Entry = {
  id?: number
  title: string
  author: string
  shelf: string
  isbn?: string
  isbn13?: string
}
export type Preview = { books: Entry[]; incomplete: Shelf[] }
export type Match = { book: Item; shelf: Shelf }

export function profileNumber(value: string) {
  if (/^\d{1,10}$/.test(value.trim())) return Number(value.trim())
  const path = value
    .trim()
    .match(
      /^(?:https?:\/\/)?(?:www\.)?goodreads\.com\/(?:user\/show|review\/list)\/(\d{1,10})(?=[-/?#]|$)/i,
    )
  return path ? Number(path[1]) : 0
}

export async function csvImport(file: File): Promise<Preview> {
  if (file.size > 20 * 1024 * 1024) throw Error('Choose a Goodreads CSV file smaller than 20 MB.')
  const data = Papa.parse<Record<string, string>>(await file.text(), {
    skipEmptyLines: 'greedy',
    header: true,
    transformHeader: (h) => h.trim().toLowerCase(),
  })
  if (
    !data.meta.fields?.includes('exclusive shelf') ||
    !data.meta.fields.includes('title') ||
    data.errors.length ||
    !data.data.length
  )
    throw Error('Choose a Goodreads library export with Title and Exclusive Shelf columns.')
  return {
    books: data.data.map((r) => ({
      id: Number(r['book id']) || undefined,
      title: r.title,
      author: r.author || '',
      shelf: r['exclusive shelf'].trim().toLowerCase(),
      isbn: r.isbn,
      isbn13: r.isbn13,
    })),
    incomplete: [],
  }
}

// Goodreads exports spreadsheet formulas for ISBNs. Read only the digits and X.
function clean(value?: string) {
  const v = value?.toUpperCase().replace(/[=\s"'-]/g, '') || ''
  return /^(\d{9}[\dX]|\d{13})$/.test(v) ? v : ''
}
function isbnKey(value?: string) {
  const isbn = clean(value)
  if (!isbn) return ''
  return isbn.length === 10 ? '978' + isbn.slice(0, 9) : isbn.slice(0, 12)
}
function byline(title: string, author: string) {
  const fold = (s: string) =>
    s
      .toLowerCase()
      .normalize('NFD')
      .replace(/[^\p{L}\p{N}]+/gu, '')
  const name = fold(author)
  const work = fold(title.replace(/\s*\([^)]*#\d.*\)\s*$/, ''))
  return name && work ? work + '|' + name : ''
}

export function matchBooks(items: Item[], entries: Entry[]) {
  const keys = new Map<string, Item | null>()
  // Ambiguous editions never get picked based on ordering.
  function index(key: string, b: Item) {
    if (key) keys.set(key, !keys.has(key) || keys.get(key) === b ? b : null)
  }
  for (const b of items) {
    if (b.kind !== 'book') continue
    if (b.goodreads) index('gr' + b.goodreads, b)
    index(isbnKey(b.isbn), b)
    index(isbnKey(b.goodreadsIsbn), b)
    index(byline(b.title, b.author), b)
  }
  const matched = new Map<string, Match | null>()
  let unchanged = 0
  for (const e of entries) {
    if (!Object.hasOwn(labels, e.shelf)) continue
    const candidates = [e.id ? 'gr' + e.id : '', isbnKey(e.isbn13), isbnKey(e.isbn)].filter((k) =>
      keys.has(k),
    )
    if (!candidates.length) candidates.push(byline(e.title, e.author))
    const b = keys.get(candidates[0])
    if (!b || candidates.some((k) => keys.get(k) !== b)) continue
    if (
      b.state.progress.page > 0 ||
      b.state.progress.fraction > 0 ||
      (e.shelf === 'to-read' && b.state.wanted)
    ) {
      unchanged++
      continue
    }
    if (matched.has(b.id)) {
      if (matched.get(b.id)?.shelf !== e.shelf) matched.set(b.id, null)
      continue
    }
    matched.set(b.id, { book: b, shelf: e.shelf as Shelf })
  }
  const changes = [...matched.values()].filter((v): v is Match => !!v)
  return { changes, unchanged, skipped: entries.length - unchanged - changes.length }
}

function date(stamp: number) {
  if (!stamp) return ''
  const d = new Date(stamp * 1000)
  return [
    d.getFullYear(),
    String(d.getMonth() + 1).padStart(2, '0'),
    String(d.getDate()).padStart(2, '0'),
  ].join('/')
}

export function exportRows(items: Item[]) {
  const rows = []
  let skipped = 0
  for (const b of items) {
    if (b.kind !== 'book') continue
    const p = b.state.progress
    const shelf =
      p.fraction >= 1
        ? 'read'
        : p.page > 0 || p.fraction > 0
          ? 'currently-reading'
          : b.state.wanted
            ? 'to-read'
            : ''
    if (!shelf) continue
    const isbn = clean(b.goodreadsIsbn) || clean(b.isbn)
    if (!isbn) {
      skipped++
      continue
    }
    rows.push({
      'Book Id': b.goodreads || '',
      Title: b.title,
      Author: b.author,
      ISBN: isbn.length === 10 ? isbn : '',
      ISBN13: isbn.length === 13 ? isbn : '',
      'Date Read': shelf === 'read' ? date(p.updated) : '',
      'Date Added': date(b.added),
      Bookshelves: shelf === 'read' ? '' : shelf,
      'Exclusive Shelf': shelf,
    })
  }
  return { rows, skipped }
}

export function saveCSV(rows: ReturnType<typeof exportRows>['rows']) {
  const file = new Blob([Papa.unparse(rows, { escapeFormulae: true })], {
    type: 'text/csv;charset=utf-8;',
  })
  const a = document.createElement('a')
  a.href = URL.createObjectURL(file)
  a.download = 'quilt-shelves.csv'
  document.body.appendChild(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(a.href), 30000)
}
