import type { Font, Spacing, Fit } from '../preferences'
import type { Item, Note, Progress } from '../types'

export type Position = { page: number; location?: string }
export type Selection = Position & { text: string }
export type Chapter = { label: string; position: Position; depth: number }
export type Appearance = 'paper' | 'sepia' | 'night'

export type Search = (
  query: string,
  signal: AbortSignal,
  add: (hits: Chapter[]) => void,
) => Promise<void>
export const excerpt = (text: string, index: number, length: number) =>
  (index > 42 ? '…' : '') +
  text.slice(Math.max(index - 42, 0), index + length + 65).trim() +
  (index + length + 65 < text.length ? '…' : '')

export interface Navigation {
  search?: Search
  total: number
  go: (target: Position) => void
  turn: (by: -1 | 1) => void
  chapters: Chapter[]
}
export interface ViewProps {
  item: Item
  start: Position
  notes: Note[]
  fontSize: number
  fit: Fit
  font: Font
  spacing: Spacing
  theme: Appearance
  zoom: number
  immersive: boolean
  onZoom: (zoom: number) => void
  onReady: (nav: Navigation) => void
  onPosition: (progress: Progress, detail?: string, persist?: boolean) => void
  onError: (message: string) => void
  onSelection: (selection?: Selection) => void
  onToggle: () => void
  onEscape: () => void
}

export const clamp = (value: number, min: number, max: number) => Math.max(min, Math.min(value, max))

export const now = () => Math.floor(Date.now() / 1000)
