import type { Item } from './types'

export const pct = (b: Item) =>
  Math.min(finished(b) ? 100 : 99, Math.round(b.state.progress.fraction * 100))
export const finished = (b: Item) => b.state.progress.fraction >= 1
export const reading = (b: Item) =>
  (b.state.progress.page > 0 || b.state.progress.fraction > 0) && !finished(b)
export const title = (b: Item) => (b.kind === 'magazine' && b.series ? b.series : b.title.split(': ')[0])
export const byline = (b: Item) => {
  if (b.kind === 'magazine') {
    const issue = b.title.startsWith(b.series || '')
      ? b.title.slice((b.series || '').length).replace(/^\s*-\s*/, '')
      : b.title
    if (/^\d{4}-\d{2}-\d{2}$/.test(issue))
      return new Date(issue + 'T12:00:00').toLocaleDateString('en-US', {
        month: 'short',
        day: 'numeric',
        year: 'numeric',
      })
    return issue || 'Magazine'
  }
  return b.author || (b.kind === 'comic' ? 'Comic' : b.format.toUpperCase())
}
export const normalize = (s: string) =>
  s
    .toLowerCase()
    .normalize('NFD')
    .replace(/\p{Diacritic}/gu, '')
    .replace(/ł/g, 'l')
const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' })
export const compareTitles = collator.compare
export const byTitle = (a: Item, b: Item) => compareTitles(a.title, b.title)
function published(b: Item) {
  const date = /\b((?:19|20)\d\d)-(\d\d)(?:-(\d\d))?\b/.exec(b.title)
  if (date) return +date[1] * 10000 + +date[2] * 100 + +(date[3] || 1)
  // A special edition headed "The World Ahead 2027" does not necessarily
  // have a 2027 publication date. Use the import date for undated magazines.
  if (b.kind === 'magazine' && b.added > 0) {
    const added = new Date(b.added * 1000)
    return added.getUTCFullYear() * 10000 + (added.getUTCMonth() + 1) * 100 + added.getUTCDate()
  }
  const year = b.year || Number(/\b(?:19|20)\d\d\b/.exec(b.title)?.[0])
  return year ? year * 10000 : 0
}

// Use publication chronology before import time. A backfilled comic can have
// a higher issue number than a newer run of the same title.
export function issueOrder(a: Item, b: Item) {
  return (
    published(b) - published(a) ||
    (b.number || 0) - (a.number || 0) ||
    b.added - a.added ||
    byTitle(b, a)
  )
}

export const orders = {
  'Recently added': (a: Item, b: Item) => b.added - a.added || byTitle(a, b),
  'Last read': (a: Item, b: Item) =>
    b.state.progress.updated - a.state.progress.updated || byTitle(a, b),
  Title: byTitle,
  Author: (a: Item, b: Item) => a.author.localeCompare(b.author) || byTitle(a, b),
  'Best rated': (a: Item, b: Item) =>
    (b.stars ?? (b.rating || 0) / 20) - (a.stars ?? (a.rating || 0) / 20) || byTitle(a, b),
  'Newest issue': issueOrder,
  'Series order': (a: Item, b: Item) =>
    (a.series || '').localeCompare(b.series || '') || (a.number || 0) - (b.number || 0) || byTitle(a, b),
}
export type Order = keyof typeof orders
export const names: Record<string, string> = {
  home: 'Home',
  settings: 'Settings',
  reading: 'Currently reading',
  wanted: 'Want to read',
  finished: 'Finished',
  notes: 'Highlights',
  offline: 'Saved offline',
  book: 'Books',
  series: 'Series',
  magazine: 'Magazines',
  comic: 'Comics',
  recent: 'Recently added',
  best: 'Best rated',
  all: 'Library',
  genres: 'Genres',
}
export function match(b: Item, words: string[]) {
  const text = normalize([b.title, b.author, b.series, b.isbn, b.format, ...b.genres].join(' '))
  return words.every((word) => text.includes(word))
}
export function defaultOrder(view: string): Order {
  if (view === 'reading' || view === 'finished') return 'Last read'
  if (view === 'series' || view === 'comic') return 'Title'
  if (view === 'best' || view === 'genre' || view === 'wanted') return 'Best rated'
  if (view === 'book' || view === 'all' || view === 'author') return 'Title'
  return 'Recently added'
}
