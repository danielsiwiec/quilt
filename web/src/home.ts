import { useMemo, useState } from 'react'
import { names } from './books'
import { preference, remember } from './preferences'
import type { Item } from './types'

const standard = [
  ['reading', 'Continue reading'],
  ['wanted', names.wanted],
  ['magazine', 'Latest magazines'],
  ['book', 'Book series'],
  ['recent', names.recent],
  ['best', names.best],
  ['comic', names.comic],
] as const

export type HomeShelf = {
  id: string
  view: (typeof standard)[number][0] | 'genre'
  label: string
  empty: boolean
}

function storedOrder(): string[] {
  try {
    const ids = JSON.parse(preference('homeOrder') || '[]')
    return Array.isArray(ids) ? ids.filter((id) => typeof id === 'string') : []
  } catch {
    return []
  }
}

function defaultShelves(shelves: Record<string, Item[]>, popular: string[]) {
  const defaults: HomeShelf[] = standard.map(([view, label]) => ({
    id: view,
    view,
    label,
    empty:
      view === 'book' || view === 'magazine' || view === 'comic'
        ? !shelves[view].some((item) => item.series)
        : !shelves[view].length,
  }))
  for (const label of popular.slice(0, 4)) {
    defaults.push({ id: 'genre:' + label, view: 'genre', label, empty: false })
  }
  return defaults
}

export function useHomeShelves(shelves: Record<string, Item[]>, popular: string[]) {
  const [order, setOrder] = useState(storedOrder)
  const [temporary, setTemporary] = useState(false)
  const defaults = useMemo(() => defaultShelves(shelves, popular), [shelves, popular])

  // A genre can fall out of the top four and later return. Match by name,
  // skip unavailable IDs and append new shelves in their original order.
  const byId = new Map(defaults.map((shelf) => [shelf.id, shelf]))
  const rows: HomeShelf[] = []
  for (const id of new Set([...order, ...byId.keys()])) {
    const shelf = byId.get(id)
    if (shelf) rows.push(shelf)
  }
  function save(next: HomeShelf[]) {
    const custom = next.some((shelf, i) => shelf.id !== defaults[i].id)
    const ids = custom ? next.map((shelf) => shelf.id) : []
    setTemporary(!remember('homeOrder', JSON.stringify(ids)))
    setOrder(ids)
  }
  return { rows, custom: order.length > 0, temporary, save }
}

export type HomeLayout = ReturnType<typeof useHomeShelves>
