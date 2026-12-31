import { useEffect, useState } from 'react'
import { clamp, type Appearance } from './reader/view'

export function preference(key: string) {
  try {
    return localStorage.getItem('reader.' + key)
  } catch {
    return null
  }
}

export function remember(key: string, value: string) {
  try {
    localStorage.setItem('reader.' + key, value)
    return true
  } catch {
    // Preferences are optional when storage is restricted.
    return false
  }
}

// The settings preview and in-book typography controls share device-local values.
export const fonts = {
  serif: "Charter, 'Iowan Old Style', Georgia, serif",
  sans: 'system-ui, -apple-system, sans-serif',
  original: '',
}
export const fontOptions = [
  ['serif', 'Serif'],
  ['sans', 'Sans'],
  ['original', 'Publisher'],
] as const
export const spaceOptions = [
  ['tight', 'Tight'],
  ['comfortable', 'Standard'],
  ['loose', 'Loose'],
] as const
export const fitOptions = [
  ['page', 'Whole page'],
  ['width', 'Fit width'],
] as const
export type Fit = (typeof fitOptions)[number][0]
export type Font = keyof typeof fonts
export const lineSpacing = { tight: 1.4, comfortable: 1.6, loose: 1.85 }
export type Spacing = keyof typeof lineSpacing

export function useAppearance() {
  const [fit, setFit] = useState<Fit>(() => (preference('fit') === 'width' ? 'width' : 'page'))
  const [font, setFont] = useState<Font>(() => {
    const x = preference('font')
    return x === 'sans' || x === 'original' ? x : 'serif'
  })
  const [spacing, setSpacing] = useState<Spacing>(() => {
    const x = preference('spacing')
    return x === 'tight' || x === 'loose' ? x : 'comfortable'
  })
  const [fontSize, setFontSize] = useState(() => clamp(Number(preference('size')) || 19, 13, 34))
  const [theme, setTheme] = useState<Appearance>(() => {
    const saved = preference('theme')
    return saved === 'night' || saved === 'sepia' ? saved : 'paper'
  })
  useEffect(() => {
    remember('size', String(fontSize))
    remember('theme', theme)
    remember('fit', fit)
    remember('font', font)
    remember('spacing', spacing)
  }, [theme, fontSize, font, spacing, fit])
  return { fontSize, setFontSize, theme, setTheme, font, setFont, spacing, setSpacing, fit, setFit }
}
