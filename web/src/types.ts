export interface Progress {
  page: number
  fraction: number
  xpath?: string
  location?: string
  updated: number
}
export interface Note {
  id: string
  itemId: string
  page: number
  location?: string
  text: string
  comment: string
  updated: number
}
export interface Item {
  id: string
  kind: 'book' | 'magazine' | 'comic'
  title: string
  author: string
  series?: string
  number?: number
  format: 'epub' | 'pdf' | 'cbz' | 'cbr'
  pages: number
  bytes: number
  added: number
  modified: number
  coverVersion?: string
  year?: number
  genres: string[]
  rating?: number
  stars?: number
  summary?: string
  hardcover?: string
  hardcoverStars?: number
  displayedSource?: 'Hardcover' | 'Goodreads' | 'Library'
  goodreads?: number
  goodreadsStars?: number
  goodreadsIsbn?: string
  isbn?: string
  state: { wanted: boolean; progress: Progress }
}
export const fileURL = (item: Item) =>
  `/api/items/${item.id}/file?v=${item.modified || item.added}-${item.bytes}`
export const comicURL = (item: Item, page?: number) =>
  `/api/items/${item.id}/pages${page ? '/' + page : ''}?v=${item.modified || item.added}-${item.bytes}`
