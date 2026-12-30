import { compareTitles, issueOrder, orders, type Order } from './books'
import type { Item } from './types'

// Grouping is a browsing choice. Progress, saved files and all reader actions
// always belong to an individual title, even in a one-issue publication.
export interface Series {
  key: string
  name: string
  kind: Item['kind']
  members: Item[]
}

export const seriesKey = (b: Item) => b.kind + ':' + b.series

export const memberOrder = (kind: Item['kind']) =>
  kind === 'book' ? orders['Series order'] : issueOrder

export function indexSeries(items: Item[]) {
  const index = new Map<string, Series>()
  for (const b of items) {
    if (!b.series) continue
    const key = seriesKey(b)
    const group = index.get(key) || { key, name: b.series, kind: b.kind, members: [] as Item[] }
    group.members.push(b)
    index.set(key, group)
  }
  for (const group of index.values()) group.members.sort(memberOrder(group.kind))
  return index
}

// Input is sorted and filtered at the title level. Any matching issue includes
// the group, whose cover and number of volumes are stable across filters.
export function grouped(items: Item[], index: Map<string, Series>, order: Order) {
  const result: (Series | Item)[] = []
  const seen = new Set<string>()
  for (const b of items) {
    const group = b.series && index.get(seriesKey(b))
    if (!group) result.push(b)
    else if (!seen.has(group.key)) {
      seen.add(group.key)
      result.push(group)
    }
  }
  const label = (entry: Item | Series) => ('members' in entry ? entry.name : entry.title)
  if (order === 'Title' || order === 'Series order')
    result.sort((a, b) => compareTitles(label(a), label(b)))
  return result
}

export function seriesCount(s: Series) {
  const noun = s.kind === 'book' ? 'book' : 'issue'
  return s.members.length + ' ' + noun + (s.members.length === 1 ? '' : 's')
}
